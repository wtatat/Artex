package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

type auditTestTask struct {
	t                   *testing.T
	pg                  *db.DB
	handler             http.Handler
	token, base, report string
	id                  int64
}

func newAuditTestTask(t *testing.T) *auditTestTask {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v)", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	task, err := m.CreateTask(t.Name(), "Audit fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	id, err := strconv.ParseInt(task.ID, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.pg.DeleteTask(id) })
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	return &auditTestTask{t: t, pg: m.pg, handler: s.Handler(), token: token, base: "/api/tasks/" + task.ID + "/audit", report: "/api/report?task=" + task.ID, id: id}
}

func (f *auditTestTask) request(method, path string, body any, code int) *httptest.ResponseRecorder {
	f.t.Helper()
	response := doTaskAuditHTTP(f.t, f.handler, f.token, method, path, body)
	requireTaskAuditHTTPStatus(f.t, response, code)
	return response
}

func (f *auditTestTask) check(title string) db.TaskAuditCheck {
	f.t.Helper()
	return decodeTaskAuditHTTP[db.TaskAuditCheck](f.t, f.request("POST", f.base+"/checks", map[string]string{"title": title}, 201))
}
func (f *auditTestTask) phase(phase string) {
	f.t.Helper()
	f.request("POST", f.base+"/phase", map[string]string{"phase": phase}, 200)
}
func savedAuditResult(checkID int64, key string) db.TaskAuditImportInput {
	return db.TaskAuditImportInput{CheckID: checkID, Source: "review", ExternalResultID: key, RunID: "run-" + key, AppVersion: "v1", TestRole: "reader",
		Outcome: db.TaskAuditOutcomeNoDeviation, Conclusion: "Conclusion " + key, CheckBasis: "Matches this check", RunBasis: "Matches this run",
		Observations: []db.TaskAuditObservationInput{{Stance: db.TaskAuditStanceSupports, Observation: "Fixture present", Basis: "Observed value",
			ArtifactBasis: "Saved original text", Artifact: db.TaskAuditArtifactInput{Name: "evidence.txt", ContentBase64: "ZXZpZGVuY2U="}}}}
}

func TestTaskAuditDurableResults(t *testing.T) {
	f := newAuditTestTask(t)
	f.request("PUT", f.base+"/context", map[string]string{"current_app_version": "v1"}, 200)
	manual, imported, waiting := f.check("Manual"), f.check("Imported"), f.check("Waiting")
	mp := fmt.Sprintf("%s/checks/%d", f.base, manual.ID)
	ip := fmt.Sprintf("%s/checks/%d", f.base, imported.ID)
	wp := fmt.Sprintf("%s/checks/%d", f.base, waiting.ID)
	journal := func() db.TaskAuditJournal {
		return decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal", nil, 200))
	}
	refs := []db.TaskAuditEvidenceRef{{Kind: "url", Ref: "https://example.invalid/saved", Label: "Original reference"}}
	m := decodeTaskAuditHTTP[db.TaskAuditCheck](t, f.request("PATCH", mp, map[string]any{"status": "completed", "actual_result": "Saved note", "evidence_refs": refs}, 200))
	if m.SelectedResultID == nil {
		t.Fatal("manual result has no trace")
	}
	tracePath := fmt.Sprintf("%s/trace-graph?result_id=%d", f.base, *m.SelectedResultID)
	trace := decodeTaskAuditHTTP[db.TaskAuditTraceGraph](t, f.request("GET", tracePath, nil, 200))
	if len(trace.Supporting) != 1 || trace.Supporting[0].EvidenceRef == nil || *trace.Supporting[0].EvidenceRef != refs[0] || trace.Supporting[0].Artifact != nil {
		t.Fatalf("invalid source reference: %+v", trace)
	}
	f.request("PATCH", mp, map[string]string{"status": "pending", "actual_result": ""}, 409)
	f.request("POST", mp+"/reopen", map[string]string{"reason": ""}, 400)
	f.request("DELETE", mp, nil, 409)
	firstInput := savedAuditResult(imported.ID, "first")
	first := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, f.request("POST", f.base+"/import", firstInput, 201))
	secondInput := firstInput
	secondInput.ExternalResultID = "second"
	secondInput.RunID = "independent"
	second := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, f.request("POST", f.base+"/import", secondInput, 201))
	if !first.Attempt.Result.Selected || second.Attempt.Result.Selected || first.Attempt.ID == second.Attempt.ID {
		t.Fatal("unexpected automatic selection or duplicate attempt")
	}
	j := journal()
	if len(j.UnperformedChecks) != 1 || j.UnperformedChecks[0].ID != waiting.ID || len(j.Artifacts) != 1 {
		t.Fatalf("journal coverage=%+v", j)
	}
	f.request("POST", ip+"/reopen", map[string]string{"reason": "Choose repeat run"}, 200)
	f.request("DELETE", ip, nil, 409)
	f.request("POST", wp+"/select-result", map[string]int64{"result_id": second.Attempt.Result.ID}, 400)
	f.request("POST", ip+"/select-result", map[string]int64{"result_id": second.Attempt.Result.ID}, 200)
	f.phase("evidence_collection")
	f.request("PATCH", wp, map[string]string{"actual_result": "Waiting for input", "status": "pending"}, 200)
	f.phase("review")
	f.request("POST", f.base+"/complete", nil, 409)
	f.request("POST", wp+"/accept-gap", map[string]string{"reason": "Explicit operator decision"}, 200)
	f.request("POST", f.base+"/complete", nil, 200)
	report := f.request("GET", f.report, nil, 200).Body.String()
	if !strings.Contains(report, "2 из 3") || !strings.Contains(report, fmt.Sprintf("trace_result=%d", *m.SelectedResultID)) {
		t.Fatalf("incomplete report: %s", report)
	}
	f.request("POST", f.base+"/import", firstInput, 200)
	f.request("POST", f.base+"/import", savedAuditResult(imported.ID, "late"), 409)
	f.request("PUT", f.base+"/context", map[string]string{"current_app_version": "v2"}, 409)
	state := decodeTaskAuditHTTP[taskAuditHTTPResponse](t, f.request("GET", f.base, nil, 200))
	var revision int64
	for _, event := range state.History {
		if event.HasReport {
			revision = event.ID
			break
		}
	}
	if revision == 0 || state.CompletedAt == nil {
		t.Fatal("missing published revision")
	}
	f.request("POST", ip+"/reopen", map[string]string{"reason": "Next release"}, 200)
	f.request("PUT", f.base+"/context", map[string]string{"current_app_version": "v2"}, 200)
	f.request("POST", ip+"/select-result", map[string]int64{"result_id": first.Attempt.Result.ID}, 400)
	if got := f.request("GET", fmt.Sprintf("%s&revision=%d", f.report, revision), nil, 200).Body.String(); got != report {
		t.Fatal("published Markdown changed on reopen")
	}
	f.request("GET", f.report+"&revision=999999999", nil, 404)
	if got := f.request("GET", f.report, nil, 200).Body.String(); !strings.Contains(got, "Черновик") {
		t.Fatal("expected a new draft")
	}
	if len(journal().UnperformedChecks) != 3 {
		t.Fatal("old attempts marked as performed on the new version")
	}
	f.request("PUT", f.base+"/context", map[string]string{"current_app_version": "v1"}, 200)
	f.request("POST", mp+"/select-result", map[string]int64{"result_id": *m.SelectedResultID}, 200)
	trace = decodeTaskAuditHTTP[db.TaskAuditTraceGraph](t, f.request("GET", tracePath, nil, 200))
	if *trace.Supporting[0].EvidenceRef != refs[0] {
		t.Fatal("evidence changed on reopening the audit")
	}
}

func TestTaskAuditDatabaseFinalizationFreezesInputs(t *testing.T) {
	f := newAuditTestTask(t)
	check := f.check("Direct completion")
	f.request("PATCH", fmt.Sprintf("%s/checks/%d", f.base, check.ID), map[string]string{"status": "completed", "actual_result": "Verified before closure"}, 200)
	f.phase("evidence_collection")
	f.phase("review")
	if _, err := f.pg.CompleteTaskAudit(f.id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pg.Exec(`UPDATE tasks SET description='Renamed after closure' WHERE id=$1`, f.id); err != nil {
		t.Fatal(err)
	}
	history, err := f.pg.ListTaskAuditEvents(f.id, nil, 20)
	if err != nil || !history[0].HasReport {
		t.Fatal("missing snapshot after database finalization", err)
	}
	revision := fmt.Sprintf("%s&revision=%d", f.report, history[0].ID)
	saved := f.request("GET", revision, nil, 200).Body.String()
	if !strings.Contains(saved, t.Name()) || strings.Contains(saved, "Renamed after closure") {
		t.Fatal("published report read mutable task inputs")
	}
	if current := f.request("GET", f.report, nil, 200).Body.String(); current != saved {
		t.Fatal("historical and current published reports differ")
	}
	if _, err := f.pg.ReopenTaskAuditCheck(f.id, check.ID, "Fresh review"); err != nil {
		t.Fatal(err)
	}
	if f.request("GET", revision, nil, 200).Body.String() != saved {
		t.Fatal("frozen database report changed on reopen")
	}
}

func TestTaskAuditUnperformedChecks(t *testing.T) {
	f := newAuditTestTask(t)
	check := f.check("Waiting")
	row := savedAuditResult(check.ID, "not-started")
	row.Outcome = db.TaskAuditOutcomeNotPerformed
	row.Observations = nil
	f.request("POST", f.base+"/import", row, 201)
	row.ExternalResultID = "another-note"
	f.request("POST", f.base+"/import", row, 201)
	j := decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal", nil, 200))
	if len(j.UnperformedChecks) != 1 || j.UnperformedChecks[0].ID != check.ID || len(j.Attempts) != 2 {
		t.Fatalf("incorrect count after two notes: %+v", j)
	}
	row.Outcome = db.TaskAuditOutcomeExecutionFailed
	row.ExternalResultID = "failed"
	f.request("POST", f.base+"/import", row, 201)
	j = decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal", nil, 200))
	if len(j.UnperformedChecks) != 0 || j.Attempts[0].Outcome != db.TaskAuditOutcomeExecutionFailed {
		t.Fatal("failed attempt still marked unperformed")
	}
	state := decodeTaskAuditHTTP[taskAuditHTTPResponse](t, f.request("GET", f.base, nil, 200))
	if state.Coverage.Completed != 0 || state.Completion.Ready {
		t.Fatal("failed attempt was counted as a completed check")
	}
}

func TestTaskAuditLongJournal(t *testing.T) {
	f := newAuditTestTask(t)
	check := f.check("Series")
	first := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, f.request("POST", f.base+"/import", savedAuditResult(check.ID, "oldest"), 201))
	_, err := f.pg.Exec(`WITH inserted AS (
        INSERT INTO task_audit_attempts(task_id,check_id,source,external_result_id,import_hash,run_id,app_version,test_role,outcome,basis)
        SELECT $1,$2,'test','item-'||i,'','run-'||i,'v1','reader','execution_failed','fixture' FROM generate_series(1,500) n(i)
        RETURNING id,task_id,check_id,run_id)
        INSERT INTO task_audit_results(task_id,attempt_id,check_id,conclusion,check_basis)
        SELECT task_id,id,check_id,run_id,'fixture' FROM inserted`, f.id, check.ID)
	if err != nil {
		t.Fatal(err)
	}
	j := decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal", nil, 200))
	page := decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal?limit=50", nil, 200))
	if len(page.Attempts) != 50 || page.NextBefore != page.Attempts[49].ID || page.Matching != 501 || page.ArtifactCount != 1 || page.OutcomeCounts[db.TaskAuditOutcomeExecutionFailed] != 500 {
		t.Fatal("incorrect page or journal totals")
	}
	next := decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", fmt.Sprintf("%s/journal?limit=50&before=%d", f.base, page.NextBefore), nil, 200))
	if next.Attempts[0].ID != j.Attempts[50].ID {
		t.Fatal("cursor skipped or repeated an attempt")
	}
	filtered := decodeTaskAuditHTTP[db.TaskAuditJournal](t, f.request("GET", f.base+"/journal?outcome=no_deviation&current=1&limit=1", nil, 200))
	if len(filtered.Attempts) != 1 || filtered.Attempts[0].ID != first.Attempt.ID || filtered.NextBefore != 0 || filtered.Matching != 1 {
		t.Fatal("filter excluded an older result")
	}
	f.request("GET", f.base+"/journal?limit=-1", nil, 400)
	if len(j.Attempts) != 501 || j.Attempts[500].ID != first.Attempt.ID {
		t.Fatalf("incomplete journal, %d records", len(j.Attempts))
	}
	report := f.request("GET", f.report, nil, 200).Body.String()
	if strings.Count(report, "Открыть трассировку вывода") != 501 || !strings.Contains(report, first.Attempt.Result.Conclusion) {
		t.Fatal("older report entries were lost")
	}
	trace := decodeTaskAuditHTTP[db.TaskAuditTraceGraph](t, f.request("GET", fmt.Sprintf("%s/trace-graph?result_id=%d", f.base, first.Attempt.Result.ID), nil, 200))
	if len(trace.ResultIDs) != 1 || trace.ResultIDs[0] != first.Attempt.Result.ID {
		t.Fatal("wrong result on deep link")
	}
	f.request("GET", f.base+"/trace-graph?result_id=999999999", nil, 404)
}
