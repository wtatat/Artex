package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type FindingCVSS struct {
	Version string   `json:"version"`
	Vector  string   `json:"vector"`
	Score   *float64 `json:"score"`
}

type RegressionTest struct {
	Verification string `json:"verification"`
	TestURL      string `json:"test_url"`
	CodeVersion  string `json:"code_version"`
}

type FindingReportDetails struct {
	AffectedVersion string `json:"affected_version"`
	Expected        string `json:"expected"`
	Observed        string `json:"observed"`
	Evidence        string `json:"evidence"`
	Impact          string `json:"impact"`
	Remediation     string `json:"remediation"`
	RegressionTest
	CVSS            *FindingCVSS    `json:"cvss,omitempty"`
	CVSSReason      string          `json:"cvss_reason"`
	Fixture         json.RawMessage `json:"fixture,omitempty"`
	EvidenceVersion *int64          `json:"evidence_version,omitempty"`
}

type FindingRegressionTemplate struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	RegressionTest
}

type FindingReportEvidence struct {
	ID         int64  `json:"id"`
	Role       string `json:"role"`
	Method     string `json:"method"`
	Status     int    `json:"status"`
	CapturedAt int64  `json:"captured_at"`
}

type FindingReportEntry struct {
	ID              int64                   `json:"id,string"`
	TaskID          *int64                  `json:"task_id,string,omitempty"`
	TaskDescription string                  `json:"task_description,omitempty"`
	Name            string                  `json:"name"`
	VulnClass       string                  `json:"vulnclass"`
	Severity        string                  `json:"severity"`
	Status          string                  `json:"status"`
	CreatedAt       time.Time               `json:"ts"`
	EvidenceVersion int64                   `json:"evidence_version"`
	Details         FindingReportDetails    `json:"report_details"`
	Traffic         []FindingReportEvidence `json:"traffic_bindings,omitempty"`
}

var ErrRegressionTemplateName = errors.New("regression template name is already in use")

func (d *DB) FindingReportDetails(ctx context.Context, id int64) (FindingReportDetails, error) {
	var raw []byte
	err := d.QueryRowContext(ctx, `SELECT report_details FROM findings WHERE id=$1`, id).Scan(&raw)
	var details FindingReportDetails
	if err == nil && len(raw) > 0 {
		err = json.Unmarshal(raw, &details)
	}
	return details, err
}

func (d *DB) SaveFindingReportDetails(ctx context.Context, id int64, details FindingReportDetails, expectedVersion *int64) (FindingReportDetails, error) {
	details.EvidenceVersion = nil
	raw, err := json.Marshal(details)
	if err != nil {
		return details, err
	}
	var version int64
	err = d.QueryRowContext(ctx, `UPDATE findings SET report_details=$2::jsonb||jsonb_build_object('evidence_version',evidence_version)
		WHERE id=$1 AND ($3::bigint IS NULL OR evidence_version=$3) RETURNING evidence_version`, id, string(raw), expectedVersion).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) && expectedVersion != nil {
		err = ErrEvidenceConflict
	}
	if err == nil {
		details.EvidenceVersion = &version
	}
	return details, err
}

func (d *DB) FindingRegressionTemplates(ctx context.Context) ([]FindingRegressionTemplate, error) {
	rows, err := d.QueryContext(ctx, `SELECT id,name,verification,test_url,code_version FROM finding_regression_templates ORDER BY lower(name),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FindingRegressionTemplate{}
	for rows.Next() {
		var row FindingRegressionTemplate
		if err := rows.Scan(&row.ID, &row.Name, &row.Verification, &row.TestURL, &row.CodeVersion); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (d *DB) SaveFindingRegressionTemplate(ctx context.Context, row FindingRegressionTemplate) (FindingRegressionTemplate, error) {
	err := d.QueryRowContext(ctx, `INSERT INTO finding_regression_templates(name,verification,test_url,code_version)
	VALUES($1,$2,$3,$4) ON CONFLICT (lower(name)) DO UPDATE SET name=finding_regression_templates.name
	WHERE (finding_regression_templates.verification,finding_regression_templates.test_url,finding_regression_templates.code_version)
		= (EXCLUDED.verification,EXCLUDED.test_url,EXCLUDED.code_version)
	RETURNING id,name`, row.Name, row.Verification, row.TestURL, row.CodeVersion).Scan(&row.ID, &row.Name)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrRegressionTemplateName
	}
	return row, err
}

type findingReportQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryFindingReport(ctx context.Context, q findingReportQueryer, where string, args ...any) ([]FindingReportEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT f.id,f.task_id,COALESCE(t.description,''),f.name,f.vulnclass,
	f.severity,f.status,f.created_at,f.evidence_version,f.report_details,
	COALESCE((SELECT jsonb_agg(jsonb_build_object(
		'id',b.id,'role',b.role,'method',s.method,'status',s.status,'captured_at',s.captured_at) ORDER BY b.position,b.id)
		FROM finding_traffic_bindings b JOIN traffic_evidence_snapshots s ON s.id=b.snapshot_id WHERE b.finding_id=f.id),'[]'::jsonb)
	FROM findings f LEFT JOIN tasks t ON t.id=f.task_id`+where+`
	ORDER BY CASE f.severity WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END DESC,
	f.created_at DESC,f.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FindingReportEntry{}
	for rows.Next() {
		var row FindingReportEntry
		var details, traffic []byte
		if err := rows.Scan(&row.ID, &row.TaskID, &row.TaskDescription, &row.Name, &row.VulnClass, &row.Severity, &row.Status, &row.CreatedAt, &row.EvidenceVersion, &details, &traffic); err != nil {
			return nil, err
		}
		if len(details) > 0 {
			if err := json.Unmarshal(details, &row.Details); err != nil {
				return nil, err
			}
		}
		if err := json.Unmarshal(traffic, &row.Traffic); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (d *DB) ListFindingsForExport(ctx context.Context, filter FindingFilter, ids []int64) ([]FindingReportEntry, error) {
	if len(ids) > 0 {
		return queryFindingReport(ctx, d, ` WHERE f.id=ANY($1::bigint[])`, ids)
	}
	scoped, err := d.applyAssetScope(filter)
	if err != nil {
		return nil, err
	}
	where, args := scoped.where()
	return queryFindingReport(ctx, d, where, args...)
}

func (d *DB) FindingReportExceptions(ctx context.Context, taskIDs []int64) ([]TaskAuditCheck, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	rows, err := d.QueryContext(ctx, `SELECT `+taskAuditCheckColumns+` FROM task_audit_checks
	WHERE task_id=ANY($1::bigint[]) AND (status IN ('blocked','not_applicable') OR gap_accepted_at IS NOT NULL)
	ORDER BY task_id,position,id`, taskIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checks := []TaskAuditCheck{}
	for rows.Next() {
		check, err := scanTaskAuditCheck(rows)
		if err != nil {
			return nil, err
		}
		checks = append(checks, check)
	}
	return checks, rows.Err()
}
