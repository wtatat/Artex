package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type TaskReportArtifact struct {
	TaskAuditArtifact
	ResultID int64 `json:"result_id"`
}

// TaskReportArtifacts lists saved sources with a result that can open their
// evidence graph. Artifact bodies stay out of listing and report queries.
func (d *DB) TaskReportArtifacts(ctx context.Context, taskID int64) ([]TaskReportArtifact, error) {
	rows, err := d.QueryContext(ctx, `SELECT a.task_id,a.sha256,a.name,a.media_type,a.size_bytes,a.created_at,ref.result_id
FROM task_audit_artifacts a
JOIN LATERAL (
    SELECT o.result_id FROM task_audit_observations o
    WHERE o.task_id=a.task_id AND o.artifact_sha256=a.sha256 ORDER BY o.result_id DESC LIMIT 1
) ref ON true
WHERE a.task_id=$1 ORDER BY lower(a.name) COLLATE "C",a.sha256`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []TaskReportArtifact{}
	for rows.Next() {
		var a TaskReportArtifact
		if err := rows.Scan(&a.TaskID, &a.SHA256, &a.Name, &a.MediaType, &a.SizeBytes, &a.CreatedAt, &a.ResultID); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// TaskAuditReportData is everything needed to render one report revision.
type TaskAuditReportData struct {
	Title          string
	Goal           string
	GeneratedAt    time.Time
	AssetCounts    map[string]int
	ReportFindings []FindingReportEntry `json:"report_findings"`
	Audit          *TaskAudit
	AuditJournal   *TaskAuditJournal
	Reconstructed  bool `json:"reconstructed,omitempty"`
}

func readAuditReportDataTx(tx *sql.Tx, row *taskAuditRow, audit *TaskAudit, withJournal bool) (TaskAuditReportData, error) {
	data := TaskAuditReportData{Audit: audit, GeneratedAt: time.Now()}
	if audit.CompletedAt != nil {
		data.GeneratedAt = *audit.CompletedAt
	}
	err := tx.QueryRow(`SELECT description,goal FROM tasks WHERE id=$1`, row.TaskID).Scan(&data.Title, &data.Goal)
	if err != nil {
		return data, err
	}
	counts, err := tx.Query(`SELECT type,count(*) FROM assets WHERE type IN ('root_domain','ip','subdomain','app','service','endpoint') GROUP BY type`)
	if err != nil {
		return data, err
	}
	data.AssetCounts, err = scanTypeCounts(counts)
	counts.Close()
	if err != nil {
		return data, err
	}
	data.ReportFindings, err = queryFindingReport(context.Background(), tx,
		` WHERE f.task_id=$1 AND f.status IN ('confirmed','fixed','resolved','risk_accepted')`, row.TaskID)
	if err != nil {
		return data, err
	}
	if withJournal {
		data.AuditJournal, err = readTaskAuditJournalTx(tx, row, TaskAuditJournalFilter{})
	}
	return data, err
}

func completeTaskAuditTx(tx *sql.Tx, audit *TaskAudit) error {
	if audit.CompletedAt != nil || audit.Phase != TaskAuditPhaseReview {
		return fmt.Errorf("%w: завершение доступно в фазе проверки выводов", ErrTaskAuditPhase)
	}
	if !audit.Completion.Ready {
		return fmt.Errorf("%w: %s", ErrTaskAuditCompletion, strings.Join(audit.Completion.Blockers, "; "))
	}
	err := tx.QueryRow(`UPDATE task_audits SET completed_at=now() WHERE task_id=$1 RETURNING completed_at,updated_at`, audit.TaskID).Scan(&audit.CompletedAt, &audit.UpdatedAt)
	if err != nil {
		return err
	}
	return recordTaskAuditEventTx(tx, audit.TaskID, nil, "audit_completed", "", nil, map[string]any{"phase": audit.Phase, "coverage": audit.Coverage})
}

// Direct database callers can finalize without a renderer. The immutable inputs
// are retained so later readers see the same audit, findings, counts and date.
func (d *DB) CompleteTaskAudit(taskID int64) (*TaskAudit, error) {
	audit, _, err := d.TaskAuditReport(taskID, true, nil)
	return audit, err
}

func (d *DB) TaskAuditReport(taskID int64, finalize bool, render func(TaskAuditReportData) string) (*TaskAudit, string, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	row, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, "", err
	}
	audit, err := readTaskAuditTx(tx, row)
	if err != nil {
		return nil, "", err
	}

	var data TaskAuditReportData
	var frozenJSON []byte
	if finalize {
		if err = completeTaskAuditTx(tx, audit); err != nil {
			return nil, "", err
		}
	} else if audit.CompletedAt != nil {
		var markdown *string
		err = tx.QueryRow(`SELECT report_markdown,report_input FROM task_audit_events WHERE task_id=$1 AND created_at=$2
            AND (report_markdown IS NOT NULL OR report_input IS NOT NULL) ORDER BY id DESC LIMIT 1`, taskID, audit.CompletedAt).Scan(&markdown, &frozenJSON)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, "", err
		}
		if markdown != nil {
			return audit, *markdown, tx.Commit()
		}
	}

	if len(frozenJSON) > 0 {
		err = json.Unmarshal(frozenJSON, &data)
	} else {
		data, err = readAuditReportDataTx(tx, row, audit, true)
	}
	if err != nil {
		return nil, "", err
	}
	var markdown *string
	if render != nil {
		text := render(data)
		markdown = &text
	}
	if audit.CompletedAt != nil && len(frozenJSON) == 0 {
		frozenJSON, err = json.Marshal(data)
		if err != nil {
			return nil, "", err
		}
	}

	if audit.CompletedAt != nil {
		result, err := tx.Exec(`UPDATE task_audit_events SET report_markdown=$3,report_input=$4 WHERE task_id=$1
            AND created_at=$2 AND action IN ('audit_completed','report_snapshot')`, taskID, audit.CompletedAt, markdown, frozenJSON)
		if err != nil {
			return nil, "", err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return nil, "", err
		}
		if n == 0 {
			// Some legacy archives contain the completion date without its event.
			_, err = tx.Exec(`INSERT INTO task_audit_events(task_id,action,report_markdown,report_input,created_at)
                VALUES($1,'report_snapshot',$2,$3,$4)`, taskID, markdown, frozenJSON, audit.CompletedAt)
			if err != nil {
				return nil, "", err
			}
		}
	}
	if markdown == nil {
		return audit, "", tx.Commit()
	}
	return audit, *markdown, tx.Commit()
}

var ErrLegacyAuditExport = errors.New("saved report does not include structured export data")

// TaskAuditExport reads the same saved inputs for Markdown and ZIP. A Markdown-
// only historical revision cannot be safely converted to an offline package.
func (d *DB) TaskAuditExport(taskID int64, revision *int64) (TaskAuditReportData, error) {
	tx, err := d.Begin()
	if err != nil {
		return TaskAuditReportData{}, err
	}
	defer tx.Rollback()
	row, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return TaskAuditReportData{}, err
	}
	var data TaskAuditReportData
	var raw []byte
	switch {
	case revision != nil:
		err = tx.QueryRow(`SELECT report_input FROM task_audit_events WHERE task_id=$1 AND id=$2
			AND (report_markdown IS NOT NULL OR report_input IS NOT NULL)`, taskID, *revision).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return data, ErrTaskAuditResultNotFound
		}
		if err != nil {
			return data, err
		}
		if len(raw) == 0 {
			return data, ErrLegacyAuditExport
		}
	case row.CompletedAt != nil:
		err = tx.QueryRow(`SELECT report_input FROM task_audit_events WHERE task_id=$1 AND created_at=$2
			AND (report_markdown IS NOT NULL OR report_input IS NOT NULL) ORDER BY id DESC LIMIT 1`, taskID, row.CompletedAt).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return data, err
		}
	}
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &data); err != nil {
			return data, err
		}
		if data.ReportFindings == nil && revision != nil {
			return data, ErrLegacyAuditExport
		}
	}
	if data.ReportFindings == nil {
		audit, err := readTaskAuditTx(tx, row)
		if err != nil {
			return data, err
		}
		data, err = readAuditReportDataTx(tx, row, audit, false)
		if err != nil {
			return data, err
		}
		if row.CompletedAt != nil {
			data.Reconstructed = true
			data.GeneratedAt = time.Now()
		}
	}
	return data, tx.Commit()
}

func (d *DB) TaskAuditReportRevision(taskID, eventID int64, render func(TaskAuditReportData) string) (string, error) {
	var markdown *string
	var raw []byte
	err := d.QueryRow(`SELECT report_markdown,report_input FROM task_audit_events WHERE task_id=$1 AND id=$2
        AND (report_markdown IS NOT NULL OR report_input IS NOT NULL)`, taskID, eventID).Scan(&markdown, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrTaskAuditResultNotFound
	}
	if err != nil {
		return "", err
	}
	if markdown != nil {
		return *markdown, nil
	}
	var data TaskAuditReportData
	if err := json.Unmarshal(raw, &data); err != nil {
		return "", err
	}
	return render(data), nil
}

func (d *DB) PublishedTaskAuditReport(taskID int64) (string, bool, error) {
	var markdown string
	err := d.QueryRow(`SELECT e.report_markdown FROM task_audits a JOIN task_audit_events e
        ON e.task_id=a.task_id AND e.created_at=a.completed_at WHERE a.task_id=$1 AND e.report_markdown IS NOT NULL ORDER BY e.id DESC LIMIT 1`, taskID).Scan(&markdown)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return markdown, err == nil, err
}
