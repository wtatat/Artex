package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Autumn-27/artex/db"
)

type savedReportFixture struct {
	name     string
	format   string
	media    string
	content  []byte
	hash     string
	resultID int64
}

func seedTaskReportFixtures(t *testing.T, task *auditTestTask) []savedReportFixture {
	t.Helper()
	var rows []string
	for i := 1; i <= 600; i++ {
		rows = append(rows, fmt.Sprintf(`{"name":"Setting %d","status":"OK","message":"The stored setting matches the approved configuration.","details":"Administrative metadata recorded for the reference release."}`, i))
	}
	rows = append(rows, `{"severity":"critical","message":"TAIL_JSON: старый профиль по-прежнему выбран. Ссылка https://example.invalid/?access_token=hidden-url. Значение secret-repeat."}`)
	jsonData := `{"result_type":"settings-review","password":"secret-repeat","records":[` + strings.Join(rows, ",") + `]}`
	var xmlData strings.Builder
	xmlData.WriteString(`<roleReview><records>`)
	for i := 1; i <= 250; i++ {
		fmt.Fprintf(&xmlData, `<record status="OK"><title>Role %d</title><message>The saved role matches the expected assignment.</message><details>Administrative archive metadata.</details></record>`, i)
	}
	xmlData.WriteString(`</records><warnings><warning severity="critical"><message>TAIL_XML: назначение роли требует повторной сверки. Authorization: Bearer hidden-header</message></warning></warnings></roleReview>`)
	fixtures := []savedReportFixture{
		{name: "01-settings.json", format: "JSON", media: "application/json", content: []byte(jsonData)},
		{name: "02-roles.xml", format: "XML", media: "application/xml", content: []byte(xmlData.String())},
		{name: "03-broken.json", format: "JSON", media: "application/json", content: []byte(`{"records":[{"name":"hidden-corrupt-text"}`)},
	}
	check := task.check("Control settings stored in the audit")
	for i := range fixtures {
		file := &fixtures[i]
		input := savedAuditResult(check.ID, fmt.Sprintf("report-%d", i))
		input.Observations[0].Artifact = db.TaskAuditArtifactInput{
			Name: file.name, MediaType: file.media, ContentBase64: base64.StdEncoding.EncodeToString(file.content),
		}
		saved := decodeTaskAuditHTTP[db.TaskAuditImportResult](t, task.request("POST", task.base+"/import", input, http.StatusCreated))
		file.hash = saved.ArtifactSHA256[0]
		file.resultID = saved.Attempt.Result.ID
	}
	return fixtures
}

func saveTaskReportTestProfile(t *testing.T, task *auditTestTask, model, base, key string, stream bool) int64 {
	t.Helper()
	id, err := task.pg.SaveProfile(&db.LLMProfile{
		Name: fmt.Sprintf("%s-%d", model, task.id), Model: model, Format: "openai",
		BaseURL: base, APIKey: key, Streaming: stream,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = task.pg.DeleteProfile(id) })
	return id
}

type taskReportTestWire struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	Tools  []json.RawMessage `json:"tools"`
	Stream bool              `json:"stream"`
}

func taskReportTestResponse(w http.ResponseWriter, text string, stream bool, inputTokens int) {
	usage := map[string]int{"prompt_tokens": inputTokens, "completion_tokens": 12}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		chunks := []any{
			map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"role": "assistant", "content": text}}}},
			map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}}},
			map[string]any{"choices": []any{}, "usage": usage},
		}
		for _, chunk := range chunks {
			encoded, _ := json.Marshal(chunk)
			fmt.Fprintf(w, "data: %s\n\n", encoded)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": map[string]string{"content": text}, "finish_reason": "stop"}},
		"usage":   usage,
	})
}

func TestTaskReportPreparation(t *testing.T) {
	f := newAuditTestTask(t)
	files := seedTaskReportFixtures(t, f)
	taskPath := strings.TrimSuffix(f.base, "/audit")
	endpoint := taskPath + "/report/preparation"
	hashes := []string{files[2].hash, files[0].hash, files[1].hash}
	preview := decodeTaskAuditHTTP[taskReportPreparationResult](t, f.request("POST", endpoint,
		map[string]any{"mode": "preview", "artifact_sha256": hashes}, 200))
	if len(preview.Files) != 3 || preview.RawEstimate < 5*preview.CompactEstimate ||
		preview.Files[0].Summary.TotalRecords != 601 || preview.Files[0].Summary.OmittedRecords != 595 ||
		preview.Files[1].Summary.TotalRecords != 250 || preview.Files[2].Summary.ParseError == "" {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	if len(preview.Files[0].Summary.Warnings) != 1 || len(preview.Files[1].Summary.Warnings) != 1 ||
		!strings.Contains(preview.Files[0].Summary.Warnings[0].Text, "TAIL_JSON") ||
		!strings.Contains(preview.Files[1].Summary.Warnings[0].Text, "TAIL_XML") {
		t.Fatal("late warnings missing after sampling")
	}
	f.request("POST", endpoint, map[string]any{"mode": "draft", "artifact_sha256": hashes}, 409)
	f.request("POST", endpoint, map[string]any{"mode": "preview", "artifact_sha256": []string{strings.Repeat("a", 64)}}, 404)

	const summaryKey = "synthetic-summary-key"
	const draftKey = "synthetic-draft-key"
	const chatKey = "synthetic-chat-key"
	var calls []taskReportTestWire
	var lock sync.Mutex
	summariesStarted := make(chan struct{})
	summaryRequests := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire taskReportTestWire
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil || len(wire.Messages) != 2 || len(wire.Tools) != 0 ||
			wire.Messages[0].Role != "system" || wire.Messages[1].Role != "user" {
			t.Errorf("unexpected report request shape: %v", err)
			http.Error(w, "invalid fixture request", 400)
			return
		}
		content := wire.Messages[1].Content
		for _, secret := range []string{"secret-repeat", "hidden-url", "hidden-header", "hidden-corrupt-text", summaryKey, draftKey, chatKey} {
			if strings.Contains(content, secret) {
				t.Errorf("secret left in LLM input: %q", secret)
			}
		}
		isDraft := wire.Messages[0].Content == artifactDraftPrompt
		lock.Lock()
		calls = append(calls, wire)
		if wire.Model == "summary-test" && !isDraft {
			summaryRequests++
			if summaryRequests == 2 {
				close(summariesStarted)
			}
		}
		lock.Unlock()
		if wire.Model == "summary-test" && !isDraft {
			select {
			case <-summariesStarted:
			case <-time.After(4 * time.Second):
				t.Error("summary requests did not run in parallel")
			case <-r.Context().Done():
				return
			}
		}
		if isDraft {
			// Returning the source IDs out of order must not affect the report order.
			taskReportTestResponse(w, `[{"source":"A2","text":"XML conclusion."},{"source":"A1","text":"JSON conclusion."}]`, wire.Stream, 211)
			return
		}
		taskReportTestResponse(w, "Saved evidence summary.", wire.Stream, 123)
	}))
	t.Cleanup(provider.Close)
	summaryID := saveTaskReportTestProfile(t, f, "summary-test", provider.URL, summaryKey, false)
	draftID := saveTaskReportTestProfile(t, f, "draft-test", provider.URL, draftKey, false)
	chatID := saveTaskReportTestProfile(t, f, "chat-test", provider.URL, chatKey, true)
	profilePath := taskPath + "/report/profiles"
	f.request("PUT", profilePath, db.TaskReportProfiles{SummaryID: &summaryID, DraftID: &draftID}, 200)
	f.request("PUT", taskPath+"/llm/session", map[string]any{"session": "main:0", "profile_id": chatID}, 200)
	defaults := decodeTaskAuditHTTP[taskReportModelSelection](t, f.request("GET", endpoint, nil, 200))
	chat := decodeTaskAuditHTTP[taskReportModelSelection](t, f.request("GET", endpoint+"?session=main:0", nil, 200))
	if defaults.Summary.Model != "summary-test" || defaults.Draft.Model != "draft-test" ||
		chat.Summary.Model != "chat-test" || chat.Draft.Model != "chat-test" || chat.Draft.Source != "chat" {
		t.Fatalf("wrong profile order: default=%+v chat=%+v", defaults, chat)
	}
	run := decodeTaskAuditHTTP[taskReportPreparationResult](t, f.request("POST", endpoint,
		map[string]any{"mode": "draft", "artifact_sha256": hashes}, 200))
	if run.DraftError != "" || run.DraftCall == nil || run.DraftCall.Profile.Model != "draft-test" ||
		run.DraftCall.Usage.InputTokens != 211 || !run.DraftCall.UsageReported {
		t.Fatalf("draft model/usage incorrect: %+v", run)
	}
	if len(run.Files) != 3 || run.Files[2].Summary.ParseError == "" || run.Files[2].SummaryCall != nil {
		t.Fatalf("broken file reached provider: %+v", run.Files)
	}
	for i, file := range run.Files {
		fixture := files[i]
		if file.Source.Name != fixture.name || file.Source.ResultID != fixture.resultID || file.Source.SHA256 != fixture.hash {
			t.Fatalf("source order or identity changed: %+v", file.Source)
		}
		if i < 2 && (file.SummaryCall == nil || file.SummaryCall.Usage.InputTokens != 123 ||
			file.SummaryCall.Profile.Model != "summary-test" || file.Draft == "" || !file.SummaryCall.UsageReported) {
			t.Fatalf("invalid result for parsed source: %+v", file)
		}
		if !strings.Contains(run.Markdown, "[Открыть доказательство]("+file.Source.TraceURL+")") {
			t.Fatal("a report entry lost its evidence link")
		}
		link, err := url.Parse(file.Source.TraceURL)
		if err != nil || link.Query().Get("trace_result") != fmt.Sprint(fixture.resultID) || link.Query().Get("id") != fmt.Sprint(f.id) {
			t.Fatalf("wrong citation: %s", file.Source.TraceURL)
		}
		trace := decodeTaskAuditHTTP[db.TaskAuditTraceGraph](t, f.request("GET", f.base+"/trace-graph?result_id="+link.Query().Get("trace_result"), nil, 200))
		if len(trace.Supporting) != 1 || trace.Supporting[0].ArtifactSHA256 != fixture.hash {
			t.Fatalf("citation opened the wrong artifact: %+v", trace)
		}
		if downloaded := f.request("GET", f.base+"/artifacts/"+fixture.hash, nil, 200); downloaded.Body.String() != string(fixture.content) {
			t.Fatalf("original %s changed", fixture.name)
		}
	}
	order := strings.Index(run.Markdown, "JSON conclusion.")
	if order < 0 || order >= strings.Index(run.Markdown, "XML conclusion.") {
		t.Fatalf("model output was not assembled in file order: %s", run.Markdown)
	}
	chatRun := decodeTaskAuditHTTP[taskReportPreparationResult](t, f.request("POST", endpoint,
		map[string]any{"mode": "summaries", "artifact_sha256": []string{files[0].hash}, "session": "main:0"}, 200))
	if call := chatRun.Files[0].SummaryCall; call == nil || call.Profile.Source != "chat" || call.Profile.Model != "chat-test" ||
		call.Usage.InputTokens != 123 || chatRun.Files[0].SummaryError != "" {
		t.Fatalf("chat override did not reach provider or record usage: %+v", chatRun)
	}
	lock.Lock()
	if len(calls) != 4 || calls[2].Model != "draft-test" || calls[3].Model != "chat-test" || !calls[3].Stream {
		t.Errorf("wrong provider routing, got %d calls", len(calls))
	}
	lock.Unlock()
	var total int
	if err := f.pg.QueryRow(`SELECT count(*) FROM llm_usage WHERE task_id=$1 AND worker IN ('report-summary','report-draft')`, fmt.Sprint(f.id)).Scan(&total); err != nil || total != 4 {
		t.Fatalf("expected four metered report calls: %d, %v", total, err)
	}
	t.Logf("same valid saved files, estimated source input: full=%d compact=%d", preview.RawEstimate, preview.CompactEstimate)
}
