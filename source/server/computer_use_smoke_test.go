package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/config"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	actool "github.com/Autumn-27/norma/tool"
)

// Opt-in: exercises the installed server and real local desktop, with no input
// actions or LLM API calls. Normal unit-test runs never touch the desktop/DB.
func TestInstalledComputerUseScreenshots(t *testing.T) {
	root := os.Getenv("ARTEX_DESKTOP_SMOKE_ROOT")
	if root == "" {
		t.Skip("set ARTEX_DESKTOP_SMOKE_ROOT to test the installed Windows MCP")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	args, _ := json.Marshal([]string{"-u", filepath.Join(root, "tools", "windows-mcp", "launch.py")})
	cl, err := connectMCP(ctx, &db.MCPServer{Name: "windows-computer-use", Transport: "stdio", Command: filepath.Join(root, "tools", "windows-mcp", ".venv", "Scripts", "python.exe"), Args: args, Env: json.RawMessage(`{"ANONYMIZED_TELEMETRY":"false","PYTHONUTF8":"1"}`)})
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	tools, err := cl.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var screenshot actool.CoreTool
	cache := []db.MCPTool{}
	for _, tool := range tools {
		cache = append(cache, db.MCPTool{Name: tool.Name(), Description: tool.Description()})
		if strings.HasSuffix(tool.Name(), "__Screenshot") {
			screenshot = tool
		}
		if strings.HasSuffix(tool.Name(), "__PowerShell") || strings.HasSuffix(tool.Name(), "__Registry") {
			t.Fatalf("unexpected non-desktop tool: %s", tool.Name())
		}
	}
	if screenshot == nil || len(tools) < 8 {
		t.Fatalf("desktop tools missing: %v", cache)
	}
	result, err := screenshot.Call(ctx, json.RawMessage(`{"region":[0,0,640,480]}`), nil)
	if err != nil || result.IsError {
		t.Fatalf("screenshot failed: %v, %s", err, result.Flatten())
	}
	found := false
	for _, block := range result.Content {
		if block.Type == llm.BlockImage && block.Source != nil && len(block.Source.Data) > 100 {
			found = true
		}
	}
	if !found {
		t.Fatalf("real screenshot did not reach the agent: %s", result.Flatten())
	}
	testScreenshotProviderWire(t, result.Content)
	cacheJSON, _ := json.MarshalIndent(cache, "", "  ")
	if err := os.WriteFile(filepath.Join(root, "tools", "windows-mcp", "discovered-tools.json"), cacheJSON, 0600); err != nil {
		t.Fatal(err)
	}
	// Also prove skill gating reveals this server to the real ARTEX worker.
	if os.Getenv("ARTEX_DESKTOP_SMOKE_DB") == "1" {
		dsn, _, err := config.PostgresDSN()
		if err != nil {
			t.Fatal(err)
		}
		pg, err := db.Open(dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer pg.Close()
		servers, err := pg.ListMCP()
		if err != nil {
			t.Fatal(err)
		}
		for _, server := range servers {
			if server.Name == "windows-computer-use" {
				if err := pg.SaveMCPTools(server.ID, cache); err != nil {
					t.Fatal(err)
				}
			}
		}
		oldAugment := agent.ToolAugment
		defer func() { agent.ToolAugment = oldAugment }()
		defer wireAgentAugment(pg, filepath.Join(root, "skills"), nil)()
		augmented, deferred, cleanup := agent.ToolAugment(ctx, "worker")
		defer cleanup()
		if deferred.UnlockSkill == nil {
			t.Fatal("skill gate missing")
		}
		if deferred.Unlock.Has(screenshot.Name()) {
			t.Fatal("desktop tool unlocked before loading skill")
		}
		deferred.UnlockSkill("windows-computer-use")
		if !deferred.Unlock.Has(screenshot.Name()) {
			t.Fatal("desktop tool remains locked after loading skill")
		}
		hasScreenshot := false
		for _, tool := range augmented {
			if tool.Name() == screenshot.Name() {
				hasScreenshot = true
			}
		}
		if !hasScreenshot {
			t.Fatal("registered worker cannot access desktop screenshot tool")
		}
	}
	t.Logf("Discovered %d tools; screenshot image survived real ARTEX stdio decoding", len(tools))
}

func testScreenshotProviderWire(t *testing.T, blocks []llm.ContentBlock) {
	t.Helper()
	for _, format := range []llm.Format{llm.FormatOpenAI, llm.FormatOpenAIResponses, llm.FormatAnthropic} {
		t.Run(string(format), func(t *testing.T) {
			received := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				received = strings.Contains(string(body), "base64") && (strings.Contains(string(body), "image_url") || strings.Contains(string(body), "media_type"))
				w.Header().Set("Content-Type", "application/json")
				switch format {
				case llm.FormatOpenAI:
					io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"image received"},"finish_reason":"stop"}]}`)
				case llm.FormatOpenAIResponses:
					io.WriteString(w, `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"image received"}]}]}`)
				case llm.FormatAnthropic:
					io.WriteString(w, `{"type":"message","role":"assistant","content":[{"type":"text","text":"image received"}],"stop_reason":"end_turn"}`)
				}
			}))
			defer srv.Close()
			provider, err := llm.NewProvider(llm.Config{Format: format, BaseURL: srv.URL, APIKey: "local-test-only", Model: "vision-fixture", MaxRetries: -1})
			if err != nil {
				t.Fatal(err)
			}
			_, _, _, err = provider.Complete(context.Background(), llm.CompletionRequest{MaxTokens: 32, Messages: []llm.Message{
				{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: "screen", Name: "Screenshot", Input: json.RawMessage(`{}`)}}},
				{Role: llm.RoleUser, Content: []llm.ContentBlock{{Type: llm.BlockToolResult, ToolUseID: "screen", Content: blocks}}},
			}})
			if err != nil || !received {
				t.Fatalf("real screenshot missing from %s provider request: %v", format, err)
			}
		})
	}
}
