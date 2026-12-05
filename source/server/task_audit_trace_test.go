package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskAuditTraceImportAndCurrentVersion(t *testing.T) {
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer m.Close()
	task, err := m.CreateTask("audit trace import", "deduplicate artifacts and preserve runs", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	taskID, _ := strconv.ParseInt(task.ID, 10, 64)
	defer func() { _ = m.pg.DeleteTask(taskID) }()
	check, err := m.pg.CreateTaskAuditCheck(taskID, db.TaskAuditCheckInput{
		Title: "Проверка контроля доступа", WSTGID: "WSTG-ATHZ-01", ExpectedResult: "Чужие объекты недоступны",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(context.Background(), m, t.TempDir(), t.TempDir(), t.TempDir())
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	base := "/api/tasks/" + task.ID
	artifactContent := []byte("HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
	digest := sha256.Sum256(artifactContent)
	artifactHash := hex.EncodeToString(digest[:])
	artifact := db.TaskAuditArtifactInput{
		Name: "response.http", MediaType: "text/plain", ContentBase64: base64.StdEncoding.EncodeToString(artifactContent),
	}
	observations := []db.TaskAuditObservationInput{
		{
			Stance: db.TaskAuditStanceSupports, Observation: "Сервер вернул 403 на чужой объект",
			Basis: "Отказ в доступе подтверждает отсутствие отклонения", ArtifactBasis: "HTTP-ответ — непосредственный источник наблюдения", Artifact: artifact,
		},
		{
			Stance: db.TaskAuditStanceContradicts, Observation: "В журнале встретился единичный код 500",
			Basis: "Ошибка обработки требует отделить отказ доступа от сбоя", ArtifactBasis: "Тот же ответ сохраняет контекст противоречия", Artifact: artifact,
		},
		{
			Stance: db.TaskAuditStanceHypothesis, Observation: "Поведение может зависеть от роли делегирования",
			Basis: "Гипотезу нужно оценить отдельным запуском с другой ролью", ArtifactBasis: "Ответ фиксирует исходную роль для будущего сравнения", Artifact: artifact,
		},
	}
	firstInput := db.TaskAuditImportInput{
		CheckID: check.ID, Source: "scanner", ExternalResultID: "scanner-result-001", RunID: "run-a",
		AppVersion: "2.0.0", TestRole: "auditor-readonly", Outcome: db.TaskAuditOutcomeNoDeviation,
		Conclusion: "Отклонение не обнаружено", CheckBasis: "Вывод относится к проверке контроля доступа",
		RunBasis: "Запуск зафиксирован в выгрузке сканера", Observations: observations,
	}

	response := doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/import", firstInput)
	requireTaskAuditHTTPStatus(t, response, http.StatusCreated)
	first := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, response)
	if first.Idempotent || first.Attempt.ID == 0 || first.Attempt.Result.ID == 0 || !first.Attempt.IsCurrentVersion {
		t.Fatalf("unexpected first import: %+v", first)
	}
	if len(first.ArtifactSHA256) != 1 || first.ArtifactSHA256[0] != artifactHash {
		t.Fatalf("artifact hash=%v, want %s", first.ArtifactSHA256, artifactHash)
	}
	if first.Attempt.RunID != "run-a" || first.Attempt.AppVersion != "2.0.0" || first.Attempt.TestRole != "auditor-readonly" {
		t.Fatalf("run metadata not preserved: %+v", first.Attempt)
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/import", firstInput)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	repeated := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, response)
	if !repeated.Idempotent || repeated.Attempt.ID != first.Attempt.ID || repeated.Attempt.Result.ID != first.Attempt.Result.ID {
		t.Fatalf("repeat import created a duplicate: first=%+v repeated=%+v", first, repeated)
	}

	conflicting := firstInput
	conflicting.RunID = "changed-run-for-same-result"
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/import", conflicting)
	requireTaskAuditHTTPStatus(t, response, http.StatusConflict)

	secondInput := firstInput
	secondInput.ExternalResultID = "scanner-result-002"
	secondInput.RunID = "run-b"
	secondInput.AppVersion = "1.9.0"
	secondInput.Observations = observations[:1]
	response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/import", secondInput)
	requireTaskAuditHTTPStatus(t, response, http.StatusCreated)
	second := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, response)
	if second.Attempt.ID == first.Attempt.ID || second.Attempt.Result.ID == first.Attempt.Result.ID {
		t.Fatalf("independent runs were merged: %+v %+v", first, second)
	}
	if second.Attempt.Result.Conclusion != first.Attempt.Result.Conclusion || second.ArtifactSHA256[0] != first.ArtifactSHA256[0] {
		t.Fatalf("independent runs must retain equal conclusion and artifact: %+v %+v", first, second)
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit/journal", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	journal := decodeTaskAuditHTTP[db.TaskAuditJournal](t, response)
	if len(journal.Attempts) != 2 || len(journal.Artifacts) != 1 || journal.Artifacts[0].SHA256 != artifactHash {
		t.Fatalf("journal dedup mismatch: %+v", journal)
	}
	byResult := map[int64]db.TaskAuditAttempt{}
	for _, attempt := range journal.Attempts {
		byResult[attempt.Result.ID] = attempt
	}
	if !byResult[first.Attempt.Result.ID].IsCurrentVersion || byResult[second.Attempt.Result.ID].IsCurrentVersion {
		t.Fatalf("current version markers are wrong: %+v", journal.Attempts)
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit/trace-graph?result_id="+fmt.Sprint(first.Attempt.Result.ID), nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	graph := decodeTaskAuditHTTP[db.TaskAuditTraceGraph](t, response)
	if len(graph.Supporting) != 1 || len(graph.Contradicting) != 1 || len(graph.Hypotheses) != 1 {
		t.Fatalf("observation groups mismatch: %+v", graph)
	}
	if len(graph.Nodes) != 7 || len(graph.Edges) != 8 {
		t.Fatalf("trace graph size nodes=%d edges=%d, want 7/8: %+v", len(graph.Nodes), len(graph.Edges), graph)
	}
	nodeIDs := map[string]bool{}
	currentResult := false
	artifactFound := false
	for _, node := range graph.Nodes {
		nodeIDs[node.ID] = true
		if node.Kind == "result" && node.RefID == first.Attempt.Result.ID {
			currentResult = node.IsCurrentVersion
		}
		if node.Kind == "artifact" && node.SHA256 == artifactHash {
			artifactFound = true
		}
	}
	if !currentResult || !artifactFound {
		t.Fatalf("trace lacks current result or source artifact: %+v", graph.Nodes)
	}
	for _, edge := range graph.Edges {
		if strings.TrimSpace(edge.Rationale) == "" || !nodeIDs[edge.Source] || !nodeIDs[edge.Target] {
			t.Fatalf("trace edge lacks rationale or endpoints: %+v", edge)
		}
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, "/api/report?task="+task.ID, nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	reportText := response.Body.String()
	traceLink := fmt.Sprintf("/function/tasks/detail?id=%s&tab=graph&trace_result=%d", task.ID, first.Attempt.Result.ID)
	for _, expected := range []string{traceLink, "2.0.0 — текущая", "Отклонение не обнаружено"} {
		if !strings.Contains(reportText, expected) {
			t.Fatalf("report lacks %q:\n%s", expected, reportText)
		}
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit/artifacts/"+artifactHash, nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	if response.Body.String() != string(artifactContent) {
		t.Fatalf("artifact content changed: %q", response.Body.String())
	}

	response = doTaskAuditHTTP(t, handler, token, http.MethodPut, base+"/audit/context", map[string]string{
		"current_app_version": "1.9.0", "reason": "Откат стенда на предыдущую версию",
	})
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit/journal", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	journal = decodeTaskAuditHTTP[db.TaskAuditJournal](t, response)
	byResult = map[int64]db.TaskAuditAttempt{}
	for _, attempt := range journal.Attempts {
		byResult[attempt.Result.ID] = attempt
	}
	if byResult[first.Attempt.Result.ID].IsCurrentVersion || !byResult[second.Attempt.Result.ID].IsCurrentVersion {
		t.Fatalf("current version did not move to run-b: %+v", journal.Attempts)
	}

	for _, item := range []struct {
		externalID string
		runID      string
		outcome    string
		conclusion string
	}{
		{"scanner-result-003", "run-c", db.TaskAuditOutcomeExecutionFailed, "Проверку не удалось выполнить"},
		{"scanner-result-004", "run-d", db.TaskAuditOutcomeNotPerformed, "Проверка ещё не проводилась"},
	} {
		input := firstInput
		input.ExternalResultID = item.externalID
		input.RunID = item.runID
		input.AppVersion = "1.9.0"
		input.Outcome = item.outcome
		input.Conclusion = item.conclusion
		input.Observations = nil
		response = doTaskAuditHTTP(t, handler, token, http.MethodPost, base+"/audit/import", input)
		requireTaskAuditHTTPStatus(t, response, http.StatusCreated)
	}
	response = doTaskAuditHTTP(t, handler, token, http.MethodGet, base+"/audit/journal", nil)
	requireTaskAuditHTTPStatus(t, response, http.StatusOK)
	journal = decodeTaskAuditHTTP[db.TaskAuditJournal](t, response)
	if len(journal.Attempts) != 4 || len(journal.Artifacts) != 1 {
		t.Fatalf("all outcomes must share one artifact without merging runs: %+v", journal)
	}
	outcomes := map[string]bool{}
	for _, attempt := range journal.Attempts {
		outcomes[attempt.Outcome] = true
	}
	for _, outcome := range []string{db.TaskAuditOutcomeNoDeviation, db.TaskAuditOutcomeExecutionFailed, db.TaskAuditOutcomeNotPerformed} {
		if !outcomes[outcome] {
			t.Fatalf("journal lacks outcome %s: %+v", outcome, journal.Attempts)
		}
	}
}
