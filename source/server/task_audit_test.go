package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

type taskAuditHTTPResponse struct {
	db.TaskAudit
	History []db.TaskAuditEvent `json:"history"`
}

func doTaskAuditHTTP(t *testing.T, handler http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if body == nil {
		request = httptest.NewRequest(method, path, nil)
	} else {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request = httptest.NewRequest(method, path, bytes.NewReader(raw))
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func decodeTaskAuditHTTP[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, response.Body.String())
	}
	return value
}

func requireTaskAuditHTTPStatus(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status=%d, want %d; body=%s", response.Code, status, response.Body.String())
	}
}

func findTaskAuditHTTPCheck(checks []db.TaskAuditCheck, id int64) *db.TaskAuditCheck {
	for i := range checks {
		if checks[i].ID == id {
			return &checks[i]
		}
	}
	return nil
}

func TestTaskAuditAcceptanceFlow(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	task, err := m.CreateTask("audit acceptance flow", "verify three checks", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _ = m.pg.DeleteTask(taskID) }()
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	base := "/api/tasks/" + task.ID
	initialTask, err := m.pg.GetTask(taskID)
	if err != nil || initialTask == nil {
		t.Fatalf("load initial task: %+v err=%v", initialTask, err)
	}
	assertTaskUnchanged := func() {
		t.Helper()
		current, err := m.pg.GetTask(taskID)
		if err != nil || current == nil {
			t.Fatalf("load task: %+v err=%v", current, err)
		}
		if current.Status != initialTask.Status || current.Paused != initialTask.Paused || current.Queued != initialTask.Queued {
			t.Fatalf("audit mutated execution state: before=%+v after=%+v", initialTask, current)
		}
	}

	response := doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	empty := decodeTaskAuditHTTP[taskAuditHTTPResponse](t, response)
	if empty.Phase != db.TaskAuditPhasePlanning || len(empty.Checks) != 0 || len(empty.History) != 0 {
		t.Fatalf("legacy task did not receive a default audit: %+v", empty)
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, "/api/report?task="+task.ID, nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	if !strings.Contains(response.Body.String(), "Черновик") || !strings.Contains(response.Body.String(), "План проверок") {
		t.Fatalf("draft report must be available immediately: %s", response.Body.String())
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/phase", map[string]any{"phase": db.TaskAuditPhaseReview})
	requireTaskAuditHTTPStatus(t, response, http.StatusConflict)

	checkInputs := []db.TaskAuditCheckInput{
		{Title: "Контроль доступа", WSTGID: "wstg-athz-01", ExpectedResult: "Определить возможность чужого доступа"},
		{Title: "Проверка SSO", WSTGID: "WSTG-IDNT-05", ExpectedResult: "Оценить интеграцию SSO"},
		{Title: "Проверка административного API", WSTGID: "WSTG-CONF-05", ExpectedResult: "Проверить разграничение прав"},
	}
	checkIDs := make([]int64, 0, len(checkInputs))
	for _, input := range checkInputs {
		response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/checks", input)
		requireTaskAuditHTTPStatus(t, response, http.StatusCreated)
		check := decodeTaskAuditHTTP[db.TaskAuditCheck](t, response)
		checkIDs = append(checkIDs, check.ID)
		if check.WSTGID != strings.ToUpper(check.WSTGID) {
			t.Fatalf("WSTG id was not normalized: %+v", check)
		}
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/phase", map[string]any{"phase": db.TaskAuditPhaseEvidenceCollection})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	assertTaskUnchanged()

	firstActualResult := "Доступ к чужому объекту запрещён: HTTP 403"
	firstPatch := db.TaskAuditCheckPatch{
		ActualResult: &firstActualResult,
		Status:       stringPointer(db.TaskAuditStatusCompleted),
		EvidenceRefs: &[]db.TaskAuditEvidenceRef{{Kind: "url", Ref: "https://evidence.example.test/case-1", Label: "Ответ сервера"}},
	}
	response = doTaskAuditHTTP(t, handler, token, http.MethodPatch, base+"/audit/checks/"+strconv.FormatInt(checkIDs[0], 10), firstPatch)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)

	notApplicableReason := "SSO в приложении не используется"
	response = doTaskAuditHTTP(t, handler, token, http.MethodPatch, base+"/audit/checks/"+strconv.FormatInt(checkIDs[1], 10), db.TaskAuditCheckPatch{
		Status: stringPointer(db.TaskAuditStatusNotApplicable), StatusReason: &notApplicableReason,
	})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)

	blockedReason := "Тестовая учётная запись администратора не предоставлена"
	response = doTaskAuditHTTP(t, handler, token, http.MethodPatch, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10), db.TaskAuditCheckPatch{
		Status: stringPointer(db.TaskAuditStatusBlocked), StatusReason: &blockedReason,
	})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	planned := decodeTaskAuditHTTP[taskAuditHTTPResponse](t, response)
	coverage := planned.Coverage
	if coverage.Total != 3 || coverage.Applicable != 2 || coverage.Completed != 1 || coverage.NotApplicable != 1 || coverage.Blocked != 1 || coverage.Pct == nil || *coverage.Pct != 0.5 {
		t.Fatalf("acceptance coverage mismatch: %+v", coverage)
	}
	blocked := findTaskAuditHTTPCheck(planned.Checks, checkIDs[2])
	if blocked == nil || blocked.StatusReason != blockedReason {
		t.Fatalf("blocked reason is not exposed: %+v", blocked)
	}
	if planned.Completion.Ready {
		t.Fatal("audit with an unresolved blocked check must not be ready")
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/phase", map[string]any{"phase": db.TaskAuditPhaseReview})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	assertTaskUnchanged()

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, "/api/report?task="+task.ID, nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	reportText := response.Body.String()
	for _, expected := range []string{"1 из 2", firstActualResult, notApplicableReason, blockedReason, "Черновик"} {
		if !strings.Contains(reportText, expected) {
			t.Fatalf("draft report lacks %q:\n%s", expected, reportText)
		}
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/complete", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusConflict)

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10)+"/accept-gap", map[string]string{"reason": ""})
	requireTaskAuditHTTPStatus(t, response, http.StatusBadRequest)
	gapReason := "Заказчик принимает пробел до выдачи учётной записи; проверка перенесена в следующий цикл"
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10)+"/accept-gap", map[string]string{"reason": gapReason})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/complete", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	completed := decodeTaskAuditHTTP[db.TaskAudit](t, response)
	if completed.CompletedAt == nil || completed.Phase != db.TaskAuditPhaseReview {
		t.Fatalf("audit was not completed in review: %+v", completed)
	}
	assertTaskUnchanged()

	response = doTaskAuditHTTP(t, handler, token, http.MethodPatch, base+"/audit/checks/"+strconv.FormatInt(checkIDs[0], 10), firstPatch)
	requireTaskAuditHTTPStatus(t, response, http.StatusConflict)
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10)+"/reopen", map[string]string{"reason": ""})
	requireTaskAuditHTTPStatus(t, response, http.StatusBadRequest)
	reopenReason := "Заказчик предоставил административную учётную запись"
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10)+"/reopen", map[string]string{"reason": reopenReason})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	reopened := decodeTaskAuditHTTP[db.TaskAudit](t, response)
	if reopened.CompletedAt != nil || reopened.Phase != db.TaskAuditPhaseEvidenceCollection {
		t.Fatalf("reopen did not resume evidence collection: %+v", reopened)
	}
	reopenedCheck := findTaskAuditHTTPCheck(reopened.Checks, checkIDs[2])
	if reopenedCheck == nil || reopenedCheck.Status != db.TaskAuditStatusPending || reopenedCheck.ActualResult != "" || reopenedCheck.GapAcceptedAt != nil {
		t.Fatalf("check was not reset for repeat work: %+v", reopenedCheck)
	}
	assertTaskUnchanged()

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	history := decodeTaskAuditHTTP[taskAuditHTTPResponse](t, response).History
	actions := map[string]bool{}
	reopenReasonSaved := false
	for _, event := range history {
		actions[event.Action] = true
		if event.Action == "check_reopened" && event.Reason == reopenReason {
			reopenReasonSaved = true
		}
	}
	for _, action := range []string{"check_created", "check_updated", "phase_changed", "gap_accepted", "audit_completed", "check_reopened"} {
		if !actions[action] {
			t.Fatalf("history lacks %s: %+v", action, history)
		}
	}
	if !reopenReasonSaved {
		t.Fatalf("reopen reason was not saved: %+v", history)
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPatch, base+"/audit/checks/"+strconv.FormatInt(checkIDs[2], 10), db.TaskAuditCheckPatch{
		ActualResult: stringPointer("Доступ предоставлен; неавторизованные операции отклонены"),
		Status:       stringPointer(db.TaskAuditStatusCompleted),
	})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/phase", map[string]any{"phase": db.TaskAuditPhaseReview})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/complete", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	assertTaskUnchanged()
}

func stringPointer(value string) *string { return &value }
