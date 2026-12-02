package agentcore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	"github.com/Autumn-27/norma/tool"
)

func TestSearXNGWebSearchEndToEnd(t *testing.T) {
	searchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" || r.URL.Query().Get("q") != "test query" || r.URL.Query().Get("format") != "json" {
			t.Errorf("unexpected SearXNG request: %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"First","url":"https://a.example/1","content":"First snippet"}]}`))
	}))
	defer searchSrv.Close()

	var modelCalls atomic.Int32
	modelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if modelCalls.Add(1) == 1 {
			_, _ = w.Write([]byte(sse(
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"search1","name":"web_search"}}`, ``,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"test query\",\"limit\":2}"}}`, ``,
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`, ``,
				`data: {"type":"message_stop"}`, ``,
			)))
			return
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "First snippet") || !strings.Contains(string(body), "https://a.example/1") {
			t.Errorf("second model request is missing SearXNG results: %s", body)
		}
		_, _ = w.Write([]byte(sse(
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}`, ``,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Search complete."}}`, ``,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, ``,
			`data: {"type":"message_stop"}`, ``,
		)))
	}))
	defer modelSrv.Close()

	provider, err := llm.NewProvider(llm.Config{Format: llm.FormatAnthropic, BaseURL: modelSrv.URL, APIKey: "k", Model: "m"})
	if err != nil {
		t.Fatalf("NewProvider: %v", err)
	}
	session := NewSession(Options{
		Provider:             provider,
		SystemPrompt:         []string{"You are a test agent."},
		Tools:                []tool.CoreTool{},
		PermissionMode:       permission.ModeBypass,
		WorkingDir:           t.TempDir(),
		EnableWebSearch:      true,
		WebSearchBackend:     "searxng",
		SearXNGSearchBaseURL: searchSrv.URL,
	})
	var text string
	for event, err := range session.Prompt(context.Background(), "Search") {
		if err != nil {
			t.Fatalf("Prompt: %v", err)
		}
		if event.Kind == harness.KindText {
			text += event.Text
		}
	}
	if text != "Search complete." {
		t.Fatalf("text = %q", text)
	}
	if got := modelCalls.Load(); got != 2 {
		t.Fatalf("model calls = %d, want 2", got)
	}
}
