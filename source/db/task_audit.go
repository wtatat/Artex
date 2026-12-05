package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TaskAuditPhasePlanning           = "planning"
	TaskAuditPhaseEvidenceCollection = "evidence_collection"
	TaskAuditPhaseReview             = "review"

	TaskAuditStatusPending       = "pending"
	TaskAuditStatusInProgress    = "in_progress"
	TaskAuditStatusCompleted     = "completed"
	TaskAuditStatusNotApplicable = "not_applicable"
	TaskAuditStatusBlocked       = "blocked"

	MaxTaskAuditTitleRunes    = 300
	MaxTaskAuditWSTGRunes     = 64
	MaxTaskAuditResultRunes   = 20000
	MaxTaskAuditReasonRunes   = 4000
	MaxTaskAuditEvidenceRefs  = 50
	MaxTaskAuditEvidenceRunes = 2000
)

var (
	ErrTaskAuditInvalid       = errors.New("invalid task audit data")
	ErrTaskAuditNotFound      = errors.New("task audit not found")
	ErrTaskAuditCheckNotFound = errors.New("task audit check not found")
	ErrTaskAuditPhase         = errors.New("task audit phase does not allow this action")
	ErrTaskAuditCompletion    = errors.New("task audit has unresolved checks")
)

type TaskAuditEvidenceRef struct {
	Kind  string `json:"kind"`
	Ref   string `json:"ref"`
	Label string `json:"label,omitempty"`
}

type TaskAuditCheck struct {
	ID               int64                  `json:"id"`
	TaskID           int64                  `json:"task_id"`
	Title            string                 `json:"title"`
	WSTGID           string                 `json:"wstg_id"`
	ExpectedResult   string                 `json:"expected_result"`
	ActualResult     string                 `json:"actual_result"`
	Status           string                 `json:"status"`
	StatusReason     string                 `json:"status_reason"`
	EvidenceRefs     []TaskAuditEvidenceRef `json:"evidence_refs"`
	GapReason        string                 `json:"gap_reason"`
	GapAcceptedAt    *time.Time             `json:"gap_accepted_at,omitempty"`
	SelectedResultID *int64                 `json:"selected_result_id,omitempty"`
	Position         int                    `json:"position"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type TaskAuditCoverage struct {
	Total         int      `json:"total"`
	Applicable    int      `json:"applicable"`
	Completed     int      `json:"completed"`
	NotApplicable int      `json:"not_applicable"`
	Blocked       int      `json:"blocked"`
	Pct           *float64 `json:"pct"`
}

type TaskAuditCompletion struct {
	Ready    bool     `json:"ready"`
	Blockers []string `json:"blockers"`
}

type TaskAudit struct {
	TaskID            int64               `json:"task_id"`
	Phase             string              `json:"phase"`
	CompletedAt       *time.Time          `json:"completed_at,omitempty"`
	CurrentAppVersion string              `json:"current_app_version"`
	CreatedAt         time.Time           `json:"created_at"`
	UpdatedAt         time.Time           `json:"updated_at"`
	Checks            []TaskAuditCheck    `json:"checks"`
	Coverage          TaskAuditCoverage   `json:"coverage"`
	Completion        TaskAuditCompletion `json:"completion"`
}

type TaskAuditEvent struct {
	HasReport bool            `json:"has_report,omitempty"`
	ID        int64           `json:"id"`
	TaskID    int64           `json:"task_id"`
	CheckID   *int64          `json:"check_id,omitempty"`
	Action    string          `json:"action"`
	Reason    string          `json:"reason"`
	Before    json.RawMessage `json:"before,omitempty"`
	After     json.RawMessage `json:"after,omitempty"`
	Actor     string          `json:"actor"`
	CreatedAt time.Time       `json:"created_at"`
}

type TaskAuditCheckInput struct {
	Title          string                 `json:"title"`
	WSTGID         string                 `json:"wstg_id"`
	ExpectedResult string                 `json:"expected_result"`
	ActualResult   string                 `json:"actual_result"`
	Status         string                 `json:"status"`
	StatusReason   string                 `json:"status_reason"`
	EvidenceRefs   []TaskAuditEvidenceRef `json:"evidence_refs"`
}

type TaskAuditCheckPatch struct {
	Title          *string                 `json:"title"`
	WSTGID         *string                 `json:"wstg_id"`
	ExpectedResult *string                 `json:"expected_result"`
	ActualResult   *string                 `json:"actual_result"`
	Status         *string                 `json:"status"`
	StatusReason   *string                 `json:"status_reason"`
	EvidenceRefs   *[]TaskAuditEvidenceRef `json:"evidence_refs"`
}

type taskAuditRow struct {
	TaskID            int64
	Phase             string
	CompletedAt       *time.Time
	CurrentAppVersion string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func validTaskAuditStatus(status string) bool {
	switch status {
	case TaskAuditStatusPending, TaskAuditStatusInProgress, TaskAuditStatusCompleted,
		TaskAuditStatusNotApplicable, TaskAuditStatusBlocked:
		return true
	default:
		return false
	}
}

func normalizeTaskAuditEvidenceRefs(refs []TaskAuditEvidenceRef) ([]TaskAuditEvidenceRef, error) {
	if len(refs) > MaxTaskAuditEvidenceRefs {
		return nil, fmt.Errorf("%w: не более %d ссылок на доказательства", ErrTaskAuditInvalid, MaxTaskAuditEvidenceRefs)
	}
	out := make([]TaskAuditEvidenceRef, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for i, ref := range refs {
		ref.Kind = strings.ToLower(strings.TrimSpace(ref.Kind))
		ref.Ref = strings.TrimSpace(ref.Ref)
		ref.Label = strings.TrimSpace(ref.Label)
		switch ref.Kind {
		case "url", "finding", "node", "traffic", "file":
		default:
			return nil, fmt.Errorf("%w: неизвестный тип доказательства %q", ErrTaskAuditInvalid, ref.Kind)
		}
		if ref.Ref == "" {
			return nil, fmt.Errorf("%w: ссылка %d пуста", ErrTaskAuditInvalid, i+1)
		}
		if utf8.RuneCountInString(ref.Ref) > MaxTaskAuditEvidenceRunes || utf8.RuneCountInString(ref.Label) > MaxTaskAuditTitleRunes {
			return nil, fmt.Errorf("%w: слишком длинная ссылка или подпись доказательства", ErrTaskAuditInvalid)
		}
		if ref.Kind == "url" {
			parsed, err := url.Parse(ref.Ref)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return nil, fmt.Errorf("%w: доказательство %d должно быть абсолютной HTTP(S)-ссылкой", ErrTaskAuditInvalid, i+1)
			}
		}
		key := ref.Kind + "\x00" + ref.Ref + "\x00" + ref.Label
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, ref)
	}
	return out, nil
}

func normalizeTaskAuditCheck(check TaskAuditCheck) (TaskAuditCheck, error) {
	check.Title = strings.TrimSpace(check.Title)
	check.WSTGID = strings.ToUpper(strings.TrimSpace(check.WSTGID))
	check.ExpectedResult = strings.TrimSpace(check.ExpectedResult)
	check.ActualResult = strings.TrimSpace(check.ActualResult)
	check.Status = strings.TrimSpace(check.Status)
	check.StatusReason = strings.TrimSpace(check.StatusReason)
	check.GapReason = strings.TrimSpace(check.GapReason)
	if check.Status == "" {
		check.Status = TaskAuditStatusPending
	}
	if check.Title == "" {
		return check, fmt.Errorf("%w: введите название проверки", ErrTaskAuditInvalid)
	}
	if utf8.RuneCountInString(check.Title) > MaxTaskAuditTitleRunes || utf8.RuneCountInString(check.WSTGID) > MaxTaskAuditWSTGRunes {
		return check, fmt.Errorf("%w: слишком длинное название или идентификатор WSTG", ErrTaskAuditInvalid)
	}
	if utf8.RuneCountInString(check.ExpectedResult) > MaxTaskAuditResultRunes || utf8.RuneCountInString(check.ActualResult) > MaxTaskAuditResultRunes {
		return check, fmt.Errorf("%w: результат не должен превышать %d символов", ErrTaskAuditInvalid, MaxTaskAuditResultRunes)
	}
	if utf8.RuneCountInString(check.StatusReason) > MaxTaskAuditReasonRunes || utf8.RuneCountInString(check.GapReason) > MaxTaskAuditReasonRunes {
		return check, fmt.Errorf("%w: причина не должна превышать %d символов", ErrTaskAuditInvalid, MaxTaskAuditReasonRunes)
	}
	if !validTaskAuditStatus(check.Status) {
		return check, fmt.Errorf("%w: неизвестный статус %q", ErrTaskAuditInvalid, check.Status)
	}
	if check.Status == TaskAuditStatusCompleted && check.ActualResult == "" {
		return check, fmt.Errorf("%w: для завершённой проверки укажите фактический результат", ErrTaskAuditInvalid)
	}
	if (check.Status == TaskAuditStatusNotApplicable || check.Status == TaskAuditStatusBlocked) && check.StatusReason == "" {
		return check, fmt.Errorf("%w: для неприменимой или заблокированной проверки укажите причину", ErrTaskAuditInvalid)
	}
	if check.Status != TaskAuditStatusNotApplicable && check.Status != TaskAuditStatusBlocked {
		check.StatusReason = ""
	}
	refs, err := normalizeTaskAuditEvidenceRefs(check.EvidenceRefs)
	if err != nil {
		return check, err
	}
	check.EvidenceRefs = refs
	return check, nil
}

func lockTaskAuditTx(tx *sql.Tx, taskID int64) (*taskAuditRow, error) {
	if taskID <= 0 {
		return nil, ErrTaskAuditNotFound
	}
	if _, err := tx.Exec(`
INSERT INTO task_audits(task_id)
SELECT id FROM tasks WHERE id=$1 AND deleted_at IS NULL
ON CONFLICT (task_id) DO NOTHING`, taskID); err != nil {
		return nil, err
	}
	var row taskAuditRow
	var revision *int
	if err := tx.QueryRow(`
SELECT task_id, phase, completed_at, current_app_version, created_at, updated_at, evidence_revision
FROM task_audits WHERE task_id=$1 FOR UPDATE`, taskID).
		Scan(&row.TaskID, &row.Phase, &row.CompletedAt, &row.CurrentAppVersion, &row.CreatedAt, &row.UpdatedAt, &revision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTaskAuditNotFound
		}
		return nil, err
	}
	if revision == nil {
		if err := migrateTaskAuditTx(tx, &row); err != nil {
			return nil, err
		}
	}
	return &row, nil
}

func scanTaskAuditCheck(sc interface{ Scan(...any) error }) (TaskAuditCheck, error) {
	var check TaskAuditCheck
	var raw []byte
	err := sc.Scan(&check.ID, &check.TaskID, &check.Title, &check.WSTGID, &check.ExpectedResult,
		&check.ActualResult, &check.Status, &check.StatusReason, &raw, &check.GapReason,
		&check.GapAcceptedAt, &check.Position, &check.CreatedAt, &check.UpdatedAt, &check.SelectedResultID)
	if err != nil {
		return check, err
	}
	check.EvidenceRefs = []TaskAuditEvidenceRef{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &check.EvidenceRefs); err != nil {
			return check, err
		}
	}
	return check, nil
}

const taskAuditCheckColumns = `id, task_id, title, wstg_id, expected_result, actual_result, status,
status_reason, evidence_refs, gap_reason, gap_accepted_at, position, created_at, updated_at, selected_result_id`

func getTaskAuditCheckTx(tx *sql.Tx, taskID, checkID int64, forUpdate bool) (TaskAuditCheck, error) {
	query := `SELECT ` + taskAuditCheckColumns + ` FROM task_audit_checks WHERE id=$1 AND task_id=$2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	check, err := scanTaskAuditCheck(tx.QueryRow(query, checkID, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return check, ErrTaskAuditCheckNotFound
	}
	return check, err
}

func taskAuditCoverageAndCompletion(checks []TaskAuditCheck) (TaskAuditCoverage, TaskAuditCompletion) {
	coverage := TaskAuditCoverage{Total: len(checks)}
	completion := TaskAuditCompletion{Ready: true, Blockers: []string{}}
	if len(checks) == 0 {
		completion.Ready = false
		completion.Blockers = append(completion.Blockers, "Выберите хотя бы одну проверку")
	}
	for _, check := range checks {
		if check.Status == TaskAuditStatusNotApplicable {
			coverage.NotApplicable++
			continue
		}
		coverage.Applicable++
		resolved := check.Status == TaskAuditStatusCompleted && check.SelectedResultID != nil && check.ActualResult != ""
		if resolved {
			coverage.Completed++
		}
		if check.Status == TaskAuditStatusBlocked {
			coverage.Blocked++
		}
		if !resolved && check.GapAcceptedAt == nil {
			completion.Ready = false
			label := check.Title
			if check.WSTGID != "" {
				label = check.WSTGID + " · " + label
			}
			completion.Blockers = append(completion.Blockers, "Нужен результат или решение принять пробел: "+label)
		}
	}
	if coverage.Applicable > 0 {
		pct := float64(coverage.Completed) / float64(coverage.Applicable)
		coverage.Pct = &pct
	}
	return coverage, completion
}

func (d *DB) GetTaskAudit(taskID int64) (*TaskAudit, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	row, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	audit, err := readTaskAuditTx(tx, row)
	if err != nil {
		return nil, err
	}
	return audit, tx.Commit()
}

func readTaskAuditTx(tx *sql.Tx, row *taskAuditRow) (*TaskAudit, error) {
	taskID := row.TaskID
	audit := &TaskAudit{TaskID: row.TaskID, Phase: row.Phase, CompletedAt: row.CompletedAt,
		CurrentAppVersion: row.CurrentAppVersion, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Checks: []TaskAuditCheck{}}
	rows, err := tx.Query(`SELECT `+taskAuditCheckColumns+` FROM task_audit_checks
WHERE task_id=$1 ORDER BY position, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		check, err := scanTaskAuditCheck(rows)
		if err != nil {
			return nil, err
		}
		audit.Checks = append(audit.Checks, check)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	audit.Coverage, audit.Completion = taskAuditCoverageAndCompletion(audit.Checks)
	return audit, nil
}

func recordTaskAuditEventTx(tx *sql.Tx, taskID int64, checkID *int64, action, reason string, before, after any) error {
	marshal := func(value any) (any, error) {
		if value == nil {
			return nil, nil
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return raw, nil
	}
	beforeRaw, err := marshal(before)
	if err != nil {
		return err
	}
	afterRaw, err := marshal(after)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO task_audit_events(task_id, check_id, action, reason, before, after)
VALUES ($1,$2,$3,$4,$5,$6)`, taskID, checkID, action, strings.TrimSpace(reason), beforeRaw, afterRaw)
	return err
}

func (d *DB) ListTaskAuditEvents(taskID int64, checkID *int64, limit int) ([]TaskAuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	query := `SELECT id, task_id, check_id, action, reason, before, after, actor, created_at,(report_markdown IS NOT NULL OR report_input IS NOT NULL)
FROM task_audit_events WHERE task_id=$1`
	args := []any{taskID}
	if checkID != nil {
		args = append(args, *checkID)
		query += ` AND check_id=$2`
	}
	args = append(args, limit)
	query += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, len(args))
	rows, err := d.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []TaskAuditEvent{}
	for rows.Next() {
		var event TaskAuditEvent
		var before, after []byte
		if err := rows.Scan(&event.ID, &event.TaskID, &event.CheckID, &event.Action, &event.Reason,
			&before, &after, &event.Actor, &event.CreatedAt, &event.HasReport); err != nil {
			return nil, err
		}
		event.Before = before
		event.After = after
		events = append(events, event)
	}
	return events, rows.Err()
}

func (d *DB) CreateTaskAuditCheck(taskID int64, input TaskAuditCheckInput) (TaskAuditCheck, error) {
	check := TaskAuditCheck{TaskID: taskID, Title: input.Title, WSTGID: input.WSTGID,
		ExpectedResult: input.ExpectedResult, ActualResult: input.ActualResult, Status: input.Status,
		StatusReason: input.StatusReason, EvidenceRefs: input.EvidenceRefs}
	check, err := normalizeTaskAuditCheck(check)
	if err != nil {
		return check, err
	}
	tx, err := d.Begin()
	if err != nil {
		return check, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return check, err
	}
	if audit.Phase != TaskAuditPhasePlanning || audit.CompletedAt != nil {
		return check, fmt.Errorf("%w: проверки выбираются в фазе планирования", ErrTaskAuditPhase)
	}
	refs, _ := json.Marshal(check.EvidenceRefs)
	check, err = scanTaskAuditCheck(tx.QueryRow(`INSERT INTO task_audit_checks(
task_id, title, wstg_id, expected_result, actual_result, status, status_reason, evidence_refs, position)
SELECT $1,$2,$3,$4,$5,$6,$7,$8,COALESCE(max(position)+1,0) FROM task_audit_checks WHERE task_id=$1
RETURNING `+taskAuditCheckColumns, taskID, check.Title, check.WSTGID, check.ExpectedResult,
		check.ActualResult, check.Status, check.StatusReason, refs))
	if err != nil {
		return check, err
	}
	if err := saveManualResultTx(tx, audit.CurrentAppVersion, &check); err != nil {
		return check, err
	}
	if err := recordTaskAuditEventTx(tx, taskID, &check.ID, "check_created", "", nil, check); err != nil {
		return check, err
	}
	return check, tx.Commit()
}

func (d *DB) UpdateTaskAuditCheck(taskID, checkID int64, patch TaskAuditCheckPatch) (TaskAuditCheck, error) {
	tx, err := d.Begin()
	if err != nil {
		return TaskAuditCheck{}, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	current, err := getTaskAuditCheckTx(tx, taskID, checkID, true)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	definitionChanged := patch.Title != nil || patch.WSTGID != nil || patch.ExpectedResult != nil
	resultChanged := patch.ActualResult != nil || patch.Status != nil || patch.StatusReason != nil || patch.EvidenceRefs != nil
	if !definitionChanged && !resultChanged {
		return TaskAuditCheck{}, fmt.Errorf("%w: нет полей для обновления", ErrTaskAuditInvalid)
	}
	if audit.CompletedAt != nil || audit.Phase == TaskAuditPhaseReview ||
		(audit.Phase == TaskAuditPhaseEvidenceCollection && definitionChanged) ||
		(audit.Phase != TaskAuditPhasePlanning && audit.Phase != TaskAuditPhaseEvidenceCollection) {
		return TaskAuditCheck{}, fmt.Errorf("%w: в этой фазе проверку можно только повторно открыть", ErrTaskAuditPhase)
	}
	next := current
	if patch.Title != nil {
		next.Title = *patch.Title
	}
	if patch.WSTGID != nil {
		next.WSTGID = *patch.WSTGID
	}
	if patch.ExpectedResult != nil {
		next.ExpectedResult = *patch.ExpectedResult
	}
	if patch.ActualResult != nil {
		next.ActualResult = *patch.ActualResult
	}
	if patch.Status != nil {
		next.Status = *patch.Status
	}
	if patch.StatusReason != nil {
		next.StatusReason = *patch.StatusReason
	}
	if patch.EvidenceRefs != nil {
		next.EvidenceRefs = *patch.EvidenceRefs
	}
	if patch.ActualResult != nil || patch.Status != nil {
		next.GapReason = ""
		next.GapAcceptedAt = nil
	}
	next, err = normalizeTaskAuditCheck(next)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	if current.Status == TaskAuditStatusCompleted || current.Status == TaskAuditStatusNotApplicable || current.GapAcceptedAt != nil {
		return TaskAuditCheck{}, fmt.Errorf("%w: повторно откройте проверку с указанием причины", ErrTaskAuditPhase)
	}
	refs, _ := json.Marshal(next.EvidenceRefs)
	next, err = scanTaskAuditCheck(tx.QueryRow(`UPDATE task_audit_checks SET title=$3, wstg_id=$4, expected_result=$5,
actual_result=$6, status=$7, status_reason=$8, evidence_refs=$9, gap_reason='', gap_accepted_at=NULL
WHERE id=$1 AND task_id=$2 RETURNING `+taskAuditCheckColumns, checkID, taskID, next.Title, next.WSTGID, next.ExpectedResult,
		next.ActualResult, next.Status, next.StatusReason, refs))
	if err != nil {
		return TaskAuditCheck{}, err
	}
	if err := saveManualResultTx(tx, audit.CurrentAppVersion, &next); err != nil {
		return TaskAuditCheck{}, err
	}
	if err := recordTaskAuditEventTx(tx, taskID, &checkID, "check_updated", "", current, next); err != nil {
		return TaskAuditCheck{}, err
	}
	return next, tx.Commit()
}

func (d *DB) DeleteTaskAuditCheck(taskID, checkID int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return err
	}
	if audit.Phase != TaskAuditPhasePlanning || audit.CompletedAt != nil {
		return fmt.Errorf("%w: удалять проверки можно только в фазе планирования", ErrTaskAuditPhase)
	}
	check, err := getTaskAuditCheckTx(tx, taskID, checkID, true)
	if err != nil {
		return err
	}
	var hasAttempts bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT FROM task_audit_attempts WHERE task_id=$1 AND check_id=$2)`, taskID, checkID).Scan(&hasAttempts); err != nil {
		return err
	}
	if hasAttempts {
		return fmt.Errorf("%w: у проверки есть записи журнала. Её можно отметить неприменимой с указанием причины", ErrTaskAuditPhase)
	}
	if err := recordTaskAuditEventTx(tx, taskID, &checkID, "check_deleted", "", check, nil); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM task_audit_checks WHERE id=$1 AND task_id=$2`, checkID, taskID); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) TransitionTaskAudit(taskID int64, target string) (*TaskAudit, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	if audit.CompletedAt != nil {
		return nil, fmt.Errorf("%w: завершённый аудит меняется через повторное открытие проверки", ErrTaskAuditPhase)
	}
	valid := (audit.Phase == TaskAuditPhasePlanning && target == TaskAuditPhaseEvidenceCollection) ||
		(audit.Phase == TaskAuditPhaseEvidenceCollection && target == TaskAuditPhaseReview)
	if !valid {
		return nil, fmt.Errorf("%w: переход %s → %s запрещён", ErrTaskAuditPhase, audit.Phase, target)
	}
	if audit.Phase == TaskAuditPhasePlanning {
		var count int
		if err := tx.QueryRow(`SELECT count(*) FROM task_audit_checks WHERE task_id=$1`, taskID).Scan(&count); err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, fmt.Errorf("%w: выберите хотя бы одну проверку", ErrTaskAuditPhase)
		}
	}
	before := map[string]any{"phase": audit.Phase}
	if _, err := tx.Exec(`UPDATE task_audits SET phase=$2 WHERE task_id=$1`, taskID, target); err != nil {
		return nil, err
	}
	if err := recordTaskAuditEventTx(tx, taskID, nil, "phase_changed", "", before, map[string]any{"phase": target}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetTaskAudit(taskID)
}

func (d *DB) ReopenTaskAuditCheck(taskID, checkID int64, reason string) (*TaskAudit, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > MaxTaskAuditReasonRunes {
		return nil, fmt.Errorf("%w: укажите причину повторного открытия", ErrTaskAuditInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	current, err := getTaskAuditCheckTx(tx, taskID, checkID, true)
	if err != nil {
		return nil, err
	}
	if audit.Phase != TaskAuditPhaseReview && current.Status == TaskAuditStatusPending && current.ActualResult == "" && audit.CompletedAt == nil {
		return nil, fmt.Errorf("%w: проверка уже открыта", ErrTaskAuditPhase)
	}
	next := current
	next.SelectedResultID = nil
	next.Status = TaskAuditStatusPending
	next.ActualResult = ""
	next.StatusReason = ""
	next.EvidenceRefs = []TaskAuditEvidenceRef{}
	next.GapReason = ""
	next.GapAcceptedAt = nil
	if _, err := tx.Exec(`UPDATE task_audit_checks SET status='pending', selected_result_id=NULL, actual_result='', status_reason='',
evidence_refs='[]', gap_reason='', gap_accepted_at=NULL WHERE id=$1 AND task_id=$2`, checkID, taskID); err != nil {
		return nil, err
	}
	if err := recordTaskAuditEventTx(tx, taskID, &checkID, "check_reopened", reason, current, next); err != nil {
		return nil, err
	}
	if audit.Phase == TaskAuditPhaseReview || audit.CompletedAt != nil {
		if _, err := tx.Exec(`UPDATE task_audits SET phase=$2, completed_at=NULL WHERE task_id=$1`, taskID, TaskAuditPhaseEvidenceCollection); err != nil {
			return nil, err
		}
		if err := recordTaskAuditEventTx(tx, taskID, nil, "phase_changed", reason,
			map[string]any{"phase": audit.Phase, "completed_at": audit.CompletedAt},
			map[string]any{"phase": TaskAuditPhaseEvidenceCollection, "completed_at": nil}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetTaskAudit(taskID)
}

func (d *DB) AcceptTaskAuditGap(taskID, checkID int64, reason string) (TaskAuditCheck, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > MaxTaskAuditReasonRunes {
		return TaskAuditCheck{}, fmt.Errorf("%w: укажите решение оператора и причину принятия пробела", ErrTaskAuditInvalid)
	}
	tx, err := d.Begin()
	if err != nil {
		return TaskAuditCheck{}, err
	}
	defer tx.Rollback()
	audit, err := lockTaskAuditTx(tx, taskID)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	if audit.Phase != TaskAuditPhaseReview || audit.CompletedAt != nil {
		return TaskAuditCheck{}, fmt.Errorf("%w: пробел принимается в фазе проверки выводов", ErrTaskAuditPhase)
	}
	current, err := getTaskAuditCheckTx(tx, taskID, checkID, true)
	if err != nil {
		return TaskAuditCheck{}, err
	}
	if current.Status == TaskAuditStatusNotApplicable || current.Status == TaskAuditStatusCompleted {
		return TaskAuditCheck{}, fmt.Errorf("%w: для этой проверки не требуется принятие пробела", ErrTaskAuditInvalid)
	}
	next, err := scanTaskAuditCheck(tx.QueryRow(`UPDATE task_audit_checks SET gap_reason=$3, gap_accepted_at=now()
WHERE id=$1 AND task_id=$2 RETURNING `+taskAuditCheckColumns, checkID, taskID, reason))
	if err != nil {
		return TaskAuditCheck{}, err
	}
	if err := recordTaskAuditEventTx(tx, taskID, &checkID, "gap_accepted", reason, current, next); err != nil {
		return TaskAuditCheck{}, err
	}
	return next, tx.Commit()
}
