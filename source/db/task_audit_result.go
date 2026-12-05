package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const TaskAuditOutcomeRecorded = "recorded"
const planResultSource = "artex-plan"

func saveManualResultTx(tx *sql.Tx, appVersion string, check *TaskAuditCheck) error {
	if check.Status != TaskAuditStatusCompleted || check.SelectedResultID != nil {
		return nil
	}
	entryID := "plan-" + rand.Text()
	var resultID int64
	err := tx.QueryRow(`WITH entry AS (
        INSERT INTO task_audit_attempts(task_id,check_id,source,external_result_id,import_hash,run_id,app_version,test_role,outcome,basis,created_at)
        VALUES ($1,$2,$3,$4,'',$4,$5,'','recorded','Оператор сохранил результат в плане проверок',$6) RETURNING id
    ) INSERT INTO task_audit_results(task_id,attempt_id,check_id,conclusion,check_basis,created_at,check_title,wstg_id)
      SELECT $1,id,$2,$7,'Результат записан в карточке этой проверки',$6,$8,$9 FROM entry RETURNING id`,
		check.TaskID, check.ID, planResultSource, entryID, appVersion, check.UpdatedAt, check.ActualResult, check.Title, check.WSTGID).Scan(&resultID)
	if err != nil {
		return err
	}
	for _, ref := range check.EvidenceRefs {
		raw, err := json.Marshal(ref)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO task_audit_observations(task_id,result_id,stance,observation,basis,artifact_basis,evidence_ref,created_at)
            VALUES ($1,$2,'supports',$3,'Указано оператором при сохранении результата','Оператор приложил ссылку на источник',$4,$5)`,
			check.TaskID, resultID, check.ActualResult, raw, check.UpdatedAt); err != nil {
			return err
		}
	}
	if err = tx.QueryRow(`UPDATE task_audit_checks SET selected_result_id=$3 WHERE task_id=$1 AND id=$2 RETURNING updated_at`, check.TaskID, check.ID, resultID).Scan(&check.UpdatedAt); err != nil {
		return err
	}
	check.SelectedResultID = &resultID
	return nil
}

func canSelectAuditResult(check TaskAuditCheck) bool {
	return check.SelectedResultID == nil && check.Status != TaskAuditStatusNotApplicable && check.GapAcceptedAt == nil
}

func selectAuditResultTx(tx *sql.Tx, before TaskAuditCheck, resultID int64, version string) (TaskAuditCheck, error) {
	var conclusion string
	var raw []byte
	err := tx.QueryRow(`SELECT r.conclusion, COALESCE((SELECT jsonb_agg(o.evidence_ref ORDER BY o.id)
       FROM task_audit_observations o WHERE o.result_id=r.id AND o.evidence_ref IS NOT NULL),'[]'::jsonb)
       FROM task_audit_results r JOIN task_audit_attempts a ON a.id=r.attempt_id
       WHERE r.task_id=$1 AND r.check_id=$2 AND r.id=$3 AND a.app_version=$4
       AND a.outcome IN ('no_deviation','deviation_found','recorded')`, before.TaskID, before.ID, resultID, version).Scan(&conclusion, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return before, fmt.Errorf("%w: выберите выполненный результат этой проверки для текущей версии", ErrTaskAuditInvalid)
	}
	if err != nil {
		return before, err
	}
	after, err := scanTaskAuditCheck(tx.QueryRow(`UPDATE task_audit_checks SET selected_result_id=$3, actual_result=$4,
        status='completed',status_reason='',gap_accepted_at=NULL,gap_reason='',evidence_refs=$5
        WHERE task_id=$1 AND id=$2 RETURNING `+taskAuditCheckColumns, before.TaskID, before.ID, resultID, conclusion, raw))
	if err != nil {
		return before, err
	}
	return after, recordTaskAuditEventTx(tx, before.TaskID, &before.ID, "result_selected", "", before, after)
}

func (d *DB) SelectTaskAuditResult(taskID, checkID, resultID int64) (TaskAuditCheck, error) {
	tx, err := d.Begin()
	if err != nil {
		return TaskAuditCheck{}, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	check, err := getTaskAuditCheckTx(tx, taskID, checkID, true)
	if err != nil {
		return check, err
	}
	if check.SelectedResultID != nil && *check.SelectedResultID == resultID {
		return check, tx.Commit()
	}
	if audit.CompletedAt != nil || audit.Phase == TaskAuditPhaseReview || !canSelectAuditResult(check) {
		return check, fmt.Errorf("%w: для выбора другого результата повторно откройте проверку", ErrTaskAuditPhase)
	}
	check, err = selectAuditResultTx(tx, check, resultID, audit.CurrentAppVersion)
	if err != nil {
		return check, err
	}
	return check, tx.Commit()
}

func changeAuditVersionTx(tx *sql.Tx, audit *taskAuditRow, version, reason string) error {
	if audit.CurrentAppVersion == version {
		return nil
	}
	if audit.CompletedAt != nil || audit.Phase == TaskAuditPhaseReview {
		return fmt.Errorf("%w: для смены версии откройте проверку повторно", ErrTaskAuditPhase)
	}
	before := audit.CurrentAppVersion
	if _, err := tx.Exec(`UPDATE task_audits SET current_app_version=$2 WHERE task_id=$1`, audit.TaskID, version); err != nil {
		return err
	}
	audit.CurrentAppVersion = version
	// Keep every historical result. A new version needs its own selected evidence.
	old, err := readTaskAuditTx(tx, audit)
	if err != nil {
		return err
	}
	for _, check := range old.Checks {
		if check.SelectedResultID == nil && check.GapAcceptedAt == nil {
			continue
		}
		next, err := scanTaskAuditCheck(tx.QueryRow(`UPDATE task_audit_checks SET selected_result_id=NULL,status='pending',
           actual_result='',status_reason='',evidence_refs='[]',gap_reason='',gap_accepted_at=NULL
           WHERE id=$1 AND task_id=$2 AND (gap_accepted_at IS NOT NULL OR selected_result_id IN (SELECT r.id FROM task_audit_results r
             JOIN task_audit_attempts a ON a.id=r.attempt_id WHERE r.check_id=$1 AND a.app_version<>$3))
           RETURNING `+taskAuditCheckColumns,
			check.ID, audit.TaskID, version))
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err = recordTaskAuditEventTx(tx, audit.TaskID, &check.ID, "check_reopened", "Смена версии приложения: "+version, check, next); err != nil {
			return err
		}
	}
	return recordTaskAuditEventTx(tx, audit.TaskID, nil, "current_version_changed", reason, map[string]string{"current_app_version": before}, map[string]string{"current_app_version": version})
}

// An archive made before result selection has no evidence_revision. Upgrade it under
// the same task lock as normal writes so retries cannot create a second manual entry.
func migrateTaskAuditTx(tx *sql.Tx, row *taskAuditRow) error {
	if _, err := tx.Exec(`UPDATE task_audit_results r SET check_title=c.title,wstg_id=c.wstg_id FROM task_audit_checks c
         WHERE r.task_id=$1 AND c.id=r.check_id AND r.check_title IS NULL`, row.TaskID); err != nil {
		return err
	}
	audit, err := readTaskAuditTx(tx, row)
	if err != nil {
		return err
	}
	for _, check := range audit.Checks {
		if check.Status == TaskAuditStatusCompleted && check.SelectedResultID == nil {
			// Older manual records did not capture the version under test.
			if err = saveManualResultTx(tx, "", &check); err != nil {
				return err
			}
			if row.CurrentAppVersion != "" && row.CompletedAt == nil {
				// Keep the original text and references for review without crediting them to an unknown build.
				next, err := scanTaskAuditCheck(tx.QueryRow(`UPDATE task_audit_checks SET selected_result_id=NULL,status='pending'
				 WHERE task_id=$1 AND id=$2 RETURNING `+taskAuditCheckColumns, row.TaskID, check.ID))
				if err != nil {
					return err
				}
				if err = recordTaskAuditEventTx(tx, row.TaskID, &check.ID, "check_reopened", "В прежней записи не указана версия приложения. Исходный результат сохранён в журнале", check, next); err != nil {
					return err
				}
			}
			continue
		}
		if row.CompletedAt != nil || !canSelectAuditResult(check) {
			continue
		}
		var id int64
		err = tx.QueryRow(`SELECT r.id FROM task_audit_results r JOIN task_audit_attempts a ON a.id=r.attempt_id
           WHERE r.check_id=$1 AND r.task_id=$2 AND a.app_version=$3 AND a.outcome IN ('deviation_found','no_deviation')
           AND NOT EXISTS (SELECT FROM task_audit_events e WHERE e.check_id=$1 AND e.action='check_reopened' AND e.created_at>=a.created_at)
           ORDER BY a.id DESC LIMIT 1`, check.ID, row.TaskID, row.CurrentAppVersion).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err = selectAuditResultTx(tx, check, id, row.CurrentAppVersion); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`UPDATE task_audits SET evidence_revision=1 WHERE task_id=$1`, row.TaskID)
	return err
}
