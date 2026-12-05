package db

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTaskAuditCoverageAndCompletion(t *testing.T) {
	selected := int64(10)
	checks := []TaskAuditCheck{
		{ID: 1, Title: "Проверка с результатом", Status: TaskAuditStatusCompleted, ActualResult: "Подтверждено", SelectedResultID: &selected},
		{ID: 2, Title: "Неприменимая проверка", Status: TaskAuditStatusNotApplicable, StatusReason: "Функция отсутствует"},
		{ID: 3, Title: "Заблокированная проверка", Status: TaskAuditStatusBlocked, StatusReason: "Нет тестовой учётной записи"},
	}
	coverage, completion := taskAuditCoverageAndCompletion(checks)
	if coverage.Total != 3 || coverage.Applicable != 2 || coverage.Completed != 1 || coverage.NotApplicable != 1 || coverage.Blocked != 1 {
		t.Fatalf("unexpected coverage: %+v", coverage)
	}
	if coverage.Pct == nil || *coverage.Pct != 0.5 {
		t.Fatalf("coverage pct=%v, want 0.5", coverage.Pct)
	}
	if completion.Ready || len(completion.Blockers) != 1 || !strings.Contains(completion.Blockers[0], checks[2].Title) {
		t.Fatalf("unexpected completion: %+v", completion)
	}

	now := time.Now()
	checks[2].GapAcceptedAt = &now
	checks[2].GapReason = "Риск принят до предоставления доступа"
	_, completion = taskAuditCoverageAndCompletion(checks)
	if !completion.Ready || len(completion.Blockers) != 0 {
		t.Fatalf("accepted gap must allow completion: %+v", completion)
	}

	checks[2].GapAcceptedAt = nil
	checks[2].GapReason = ""
	checks[2].ActualResult = "Доступ выдан, проверка выполнена"
	_, completion = taskAuditCoverageAndCompletion(checks)
	if completion.Ready {
		t.Fatalf("a note on a blocked check must not allow completion: %+v", completion)
	}
	checks[2].SelectedResultID = &selected
	checks[2].Status = TaskAuditStatusCompleted
	_, completion = taskAuditCoverageAndCompletion(checks)
	if !completion.Ready {
		t.Fatalf("a completed check with a selected result must allow completion: %+v", completion)
	}
}

func TestTaskAuditEvidenceValidation(t *testing.T) {
	refs, err := normalizeTaskAuditEvidenceRefs([]TaskAuditEvidenceRef{
		{Kind: "url", Ref: "https://evidence.example.test/result", Label: "Результат"},
		{Kind: "url", Ref: "https://evidence.example.test/result", Label: "Результат"},
	})
	if err != nil || len(refs) != 1 {
		t.Fatalf("valid evidence refs=%+v err=%v", refs, err)
	}
	if _, err := normalizeTaskAuditEvidenceRefs([]TaskAuditEvidenceRef{{Kind: "url", Ref: "javascript:alert(1)"}}); err == nil {
		t.Fatal("unsafe evidence URL must be rejected")
	}
	if _, err := normalizeTaskAuditEvidenceRefs([]TaskAuditEvidenceRef{{Kind: "unknown", Ref: "123"}}); err == nil {
		t.Fatal("unknown evidence kind must be rejected")
	}
}

func TestTaskAuditLegacyResultsAreLinkedOnce(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	defer d.Close()
	task, err := d.CreateTask("Legacy records", "Preserve original metadata", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	if _, err = d.Exec(`INSERT INTO task_audits(task_id,current_app_version,evidence_revision) VALUES($1,'next-version',NULL)`, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = d.Exec(`INSERT INTO task_audit_checks(task_id,title,status,actual_result,evidence_refs)
       VALUES($1,'Legacy manual','completed','Saved text','[{"kind":"file","ref":"sample.txt"}]')`, task.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		plan, err := d.GetTaskAudit(task.ID)
		if err != nil || len(plan.Checks) != 1 || plan.Checks[0].SelectedResultID != nil || plan.Checks[0].ActualResult != "Saved text" || plan.Coverage.Completed != 0 {
			t.Fatalf("legacy plan: %+v %v", plan, err)
		}
		j, err := d.GetTaskAuditJournal(task.ID, TaskAuditJournalFilter{})
		if err != nil || len(j.Attempts) != 1 {
			t.Fatalf("legacy journal: %+v %v", j, err)
		}
		a := j.Attempts[0]
		if a.AppVersion != "" || a.IsCurrentVersion || a.Outcome != TaskAuditOutcomeRecorded || a.Result.Observations[0].EvidenceRef.Ref != "sample.txt" {
			t.Fatalf("legacy evidence metadata: %+v", a)
		}
	}
}

func TestTaskAuditArchiveV4DefaultsCurrentVersion(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	defer d.Close()
	task, err := d.CreateTask("legacy audit archive", "restore without current version", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.DeleteTask(task.ID) }()
	tx, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := lockTaskAuditTx(tx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`DELETE FROM task_audits WHERE task_id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	raw, _ := json.Marshal([]map[string]any{{
		"task_id": task.ID, "phase": TaskAuditPhasePlanning, "completed_at": nil,
		"created_at": now, "updated_at": now,
	}})
	if err := insertArchiveRows(tx, "task_audits", raw); err != nil {
		t.Fatal(err)
	}
	var version string
	if err := tx.QueryRow(`SELECT current_app_version FROM task_audits WHERE task_id=$1`, task.ID).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "" {
		t.Fatalf("legacy current version=%q, want empty", version)
	}
}
