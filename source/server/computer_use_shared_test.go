package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

type desktopClientFixture struct {
	tools   []actool.CoreTool
	listErr error
	closed  atomic.Int32
}

func (c *desktopClientFixture) Tools(context.Context) ([]actool.CoreTool, error) {
	return c.tools, c.listErr
}
func (c *desktopClientFixture) Close() error { c.closed.Add(1); return nil }

func fixtureDesktopTool(run func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{Name: "mcp__windows-computer-use__Screenshot", Run: run})
}

func findDesktopScreenshot(t *testing.T, p *sharedDesktopMCP, config *db.MCPServer) actool.CoreTool {
	t.Helper()
	tools, err := p.Tools(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Name() == "mcp__windows-computer-use__Screenshot" {
			return tool
		}
	}
	t.Fatal("screenshot missing from offline catalog")
	return nil
}

func TestSharedDesktopMCPLazyCatalogAndLease(t *testing.T) {
	var dials, calls atomic.Int32
	client := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls.Add(1)
		return actool.Text("image fixture"), nil
	})}}
	p := newSharedDesktopMCP(func(context.Context, *db.MCPServer) (mcpClient, error) { dials.Add(1); return client, nil })
	defer p.Close()
	config := &db.MCPServer{Name: desktopMCPName, Transport: "stdio", Command: "fixture"}
	a, b := &desktopLease{}, &desktopLease{}
	defer a.release()
	defer b.release()
	first := &desktopLeaseTool{CoreTool: findDesktopScreenshot(t, p, config), lease: a}
	second := &desktopLeaseTool{CoreTool: findDesktopScreenshot(t, p, config), lease: b}
	for _, tool := range []actool.CoreTool{first, second} {
		if tool.Description() == "" || tool.InputSchema()["type"] != "object" {
			t.Fatal("missing offline metadata")
		}
		tool.CheckPermissions(context.Background(), nil, permission.Context{})
	}
	if dials.Load() != 0 {
		t.Fatal("metadata lookup started Python")
	}
	if result, err := first.Call(context.Background(), nil, nil); err != nil || result.IsError {
		t.Fatalf("first call: %v %v", result, err)
	}
	if result, err := second.Call(context.Background(), nil, nil); err != nil || !result.IsError {
		t.Fatalf("competing desktop owner accepted: %v %v", result, err)
	}
	if calls.Load() != 1 || dials.Load() != 1 {
		t.Fatal("busy worker reached the backend")
	}
	a.release() // agent cleanup must not close the shared process
	if client.closed.Load() != 0 {
		t.Fatal("agent cleanup closed the shared backend")
	}
	if result, err := second.Call(context.Background(), nil, nil); err != nil || result.IsError {
		t.Fatalf("next owner: %v %v", result, err)
	}
	if dials.Load() != 1 || calls.Load() != 2 {
		t.Fatal("second agent did not reuse the backend")
	}
	p.Close()
	p.Close()
	if client.closed.Load() != 1 {
		t.Fatal("shutdown is not idempotent")
	}
	if _, err := second.Call(context.Background(), nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed backend restarted: %v", err)
	}
}

func TestSharedDesktopMCPConcurrentFirstCalls(t *testing.T) {
	var dials, calls atomic.Int32
	client := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls.Add(1)
		return actool.Text("ok"), nil
	})}}
	p := newSharedDesktopMCP(func(context.Context, *db.MCPServer) (mcpClient, error) { dials.Add(1); return client, nil })
	defer p.Close()
	tool := findDesktopScreenshot(t, p, &db.MCPServer{Name: desktopMCPName})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if r, err := tool.Call(context.Background(), nil, nil); err != nil || r.IsError {
				t.Errorf("concurrent call failed: %v %v", r, err)
			}
		})
	}
	wg.Wait()
	if dials.Load() != 1 || calls.Load() != 20 {
		t.Fatalf("dials=%d calls=%d", dials.Load(), calls.Load())
	}
}

func TestSharedDesktopMCPFailureRecoveryWithoutReplay(t *testing.T) {
	var dials, calls int
	badList := &desktopClientFixture{listErr: errors.New("disconnected during tools/list")}
	badCall := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls++
		return actool.Errorf("connection closed after action"), nil
	})}}
	good := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		calls++
		return actool.Text("ok"), nil
	})}}
	p := newSharedDesktopMCP(func(context.Context, *db.MCPServer) (mcpClient, error) {
		dials++
		switch dials {
		case 1:
			return nil, errors.New("startup failed")
		case 2:
			return badList, nil
		case 3:
			return badCall, nil
		default:
			return good, nil
		}
	})
	defer p.Close()
	tool := findDesktopScreenshot(t, p, &db.MCPServer{Name: desktopMCPName})
	for i := 1; i <= 3; i++ {
		if r, err := tool.Call(context.Background(), nil, nil); err != nil || !r.IsError {
			t.Fatalf("failure %d: %v %v", i, r, err)
		}
		if dials != i {
			t.Fatal("a failed request was automatically replayed")
		}
	}
	if calls != 1 || badList.closed.Load() != 1 || badCall.closed.Load() != 1 {
		t.Fatal("failed connections were not disposed")
	}
	if r, err := tool.Call(context.Background(), nil, nil); err != nil || r.IsError {
		t.Fatalf("explicit retry: %v %v", r, err)
	}
	if dials != 4 || calls != 2 {
		t.Fatal("explicit retry did not reconnect")
	}
}

func TestSharedDesktopMCPCloseCancelsActiveCall(t *testing.T) {
	started := make(chan struct{})
	client := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(ctx context.Context, _ json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
		close(started)
		<-ctx.Done()
		return actool.Result{}, ctx.Err()
	})}}
	p := newSharedDesktopMCP(func(context.Context, *db.MCPServer) (mcpClient, error) { return client, nil })
	defer p.Close()
	tool := findDesktopScreenshot(t, p, &db.MCPServer{Name: desktopMCPName})
	done := make(chan error, 1)
	go func() { _, err := tool.Call(context.Background(), nil, nil); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not start")
	}
	closed := make(chan struct{})
	go func() { p.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown hung behind active call")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("call survived shutdown: %v", err)
	}
	if client.closed.Load() != 1 {
		t.Fatal("backend closed more than once")
	}
}

func TestSharedDesktopMCPConfigurationSnapshot(t *testing.T) {
	var dials int
	var clients []*desktopClientFixture
	p := newSharedDesktopMCP(func(_ context.Context, config *db.MCPServer) (mcpClient, error) {
		dials++
		if dials == 1 && string(config.Args) != `["original"]` {
			t.Fatal("caller mutated captured configuration")
		}
		client := &desktopClientFixture{tools: []actool.CoreTool{fixtureDesktopTool(func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
			return actool.Text("ok"), nil
		})}}
		clients = append(clients, client)
		return client, nil
	})
	defer p.Close()
	config := &db.MCPServer{Name: desktopMCPName, Command: "first", Args: json.RawMessage(`["original"]`)}
	tool := findDesktopScreenshot(t, p, config)
	copy(config.Args, `["modified"]`)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tool.Call(canceled, nil, nil); !errors.Is(err, context.Canceled) || dials != 0 {
		t.Fatal("canceled call started backend")
	}
	if r, err := tool.Call(context.Background(), nil, nil); err != nil || r.IsError {
		t.Fatalf("first config: %v %v", r, err)
	}
	newConfig := &db.MCPServer{Name: desktopMCPName, Command: "second"}
	tool = findDesktopScreenshot(t, p, newConfig)
	if r, err := tool.Call(context.Background(), nil, nil); err != nil || r.IsError {
		t.Fatalf("new config: %v %v", r, err)
	}
	if dials != 2 || clients[0].closed.Load() != 1 {
		t.Fatal("configuration change did not replace the backend")
	}
	newConfig.Tools = []string{"cache changed"}
	tool = findDesktopScreenshot(t, p, newConfig)
	if r, err := tool.Call(context.Background(), nil, nil); err != nil || r.IsError {
		t.Fatalf("cache change: %v %v", r, err)
	}
	if dials != 2 {
		t.Fatal("tool name cache change restarted the backend")
	}
}

func TestSharedDesktopMCPSchemaIsolation(t *testing.T) {
	p := newSharedDesktopMCP(nil)
	defer p.Close()
	config := &db.MCPServer{Name: desktopMCPName}
	first := findDesktopScreenshot(t, p, config)
	first.InputSchema()["properties"].(map[string]any)["agent_override"] = "first agent only"
	second := findDesktopScreenshot(t, p, config)
	if _, ok := second.InputSchema()["properties"].(map[string]any)["agent_override"]; ok {
		t.Fatal("one agent's schema override leaked into another agent")
	}
}

func TestSharedDesktopMCPImageResult(t *testing.T) {
	const image = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jF9sAAAAASUVORK5CYII="
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch request.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "fixture", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{"name": "Screenshot", "inputSchema": map[string]any{"type": "object"}}}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "image", "mimeType": "image/png", "data": image}}}
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
	}))
	defer srv.Close()
	p := newSharedDesktopMCP(connectMCP)
	defer p.Close()
	tool := findDesktopScreenshot(t, p, &db.MCPServer{Name: desktopMCPName, Transport: "http", URL: srv.URL})
	result, err := tool.Call(context.Background(), json.RawMessage(`{}`), nil)
	if err != nil || result.IsError {
		t.Fatalf("image RPC failed: %v %s", err, result.Flatten())
	}
	if len(result.Content) != 1 || result.Content[0].Type != llm.BlockImage || result.Content[0].Source == nil || result.Content[0].Source.Data != image {
		t.Fatal("shared backend lost image content")
	}
}

func TestSharedDesktopMCPAugmentSkillGate(t *testing.T) {
	if os.Getenv("ARTEX_LAZY_MCP_TEST_DB") != "1" {
		t.Skip("requires an explicitly isolated test database")
	}
	dsn, _, err := db.DSN()
	if err != nil {
		t.Fatal(err)
	}
	pg, err := db.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	server := &db.MCPServer{Name: desktopMCPName, Transport: "stdio", Command: "nonexistent-do-not-start-python", Enabled: true}
	server.ID, err = pg.SaveMCP(server)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.DeleteMCP(server.ID)
	a, err := pg.CreateAgent("lazy_desktop_test", "Lazy desktop test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Exec(`DELETE FROM agents WHERE id=$1`, a.ID)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, desktopMCPName), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, desktopMCPName, "SKILL.md"), []byte("---\nname: windows-computer-use\ndescription: fixture\nmcps: windows-computer-use\n---\nFixture desktop tools."), 0600); err != nil {
		t.Fatal(err)
	}
	if err := pg.SetAgentSkillVisibility(a.ID, []string{desktopMCPName}); err != nil {
		t.Fatal(err)
	}
	old := agent.ToolAugment
	defer func() { agent.ToolAugment = old }()
	defer wireAgentAugment(pg, dir, nil)()
	tools, deferred, cleanup := agent.ToolAugment(context.Background(), a.Key)
	defer cleanup()
	const screenshot = "mcp__windows-computer-use__Screenshot"
	if len(deferred.Deferred) != 11 || deferred.Unlock.Has(screenshot) {
		t.Fatal("offline catalog or initial skill gate incorrect")
	}
	deferred.UnlockSkill(desktopMCPName)
	if !deferred.Unlock.Has(screenshot) {
		t.Fatal("loading skill did not unlock desktop tools")
	}
	found := false
	for _, tool := range tools {
		if tool.Name() == screenshot {
			found = tool.InputSchema()["type"] == "object"
		}
	}
	if !found {
		t.Fatal("desktop schemas unavailable without starting Python")
	}
	// A cache refresh must also remain metadata-only, even with an invalid command.
	s := &Server{m: &Manager{pg: pg}}
	if err := s.discoverAndCacheMCP(context.Background(), server); err != nil {
		t.Fatal(err)
	}
	names, err := pg.MCPToolNames(server.ID)
	if err != nil || len(names) != 11 {
		t.Fatalf("offline cache population failed: %v %v", names, err)
	}
}

func TestInstalledSharedDesktopMCP(t *testing.T) {
	root := os.Getenv("ARTEX_DESKTOP_SMOKE_ROOT")
	if root == "" {
		t.Skip("set ARTEX_DESKTOP_SMOKE_ROOT to exercise the installed MCP")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	args, _ := json.Marshal([]string{"-u", filepath.Join(root, "tools", "windows-mcp", "launch.py")})
	config := &db.MCPServer{Name: desktopMCPName, Transport: "stdio", Command: filepath.Join(root, "tools", "windows-mcp", ".venv", "Scripts", "python.exe"), Args: args, Env: json.RawMessage(`{"ANONYMIZED_TELEMETRY":"false","PYTHONUTF8":"1"}`)}
	dials := 0
	p := newSharedDesktopMCP(func(ctx context.Context, config *db.MCPServer) (mcpClient, error) {
		dials++
		return connectMCP(ctx, config)
	})
	defer p.Close()
	a, b := &desktopLease{}, &desktopLease{}
	defer a.release()
	defer b.release()
	// ControlStatus observes the installed server without competing with the
	// user's mouse. Image forwarding is exercised by the local image RPC test.
	tools, err := p.Tools(config)
	if err != nil {
		t.Fatal(err)
	}
	var status actool.CoreTool
	for _, tool := range tools {
		if tool.Name() == "mcp__windows-computer-use__ControlStatus" {
			status = tool
		}
	}
	if status == nil {
		t.Fatal("ControlStatus missing")
	}
	first := &desktopLeaseTool{CoreTool: status, lease: a}
	second := &desktopLeaseTool{CoreTool: status, lease: b}
	if dials != 0 {
		t.Fatal("building tools started the installed MCP")
	}
	checkStatus := func(tool actool.CoreTool) {
		t.Helper()
		result, err := tool.Call(ctx, json.RawMessage(`{}`), nil)
		if err != nil || result.IsError {
			t.Fatalf("shared ControlStatus failed: %v %s", err, result.Flatten())
		}
	}
	checkStatus(first)
	// Verify the embedded catalog exactly matches this pinned installed server.
	proxies, err := p.Tools(config)
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != len(p.tools) {
		t.Fatal("installed tool count differs from embedded catalog")
	}
	for _, proxy := range proxies {
		live := p.tools[proxy.Name()]
		if live == nil {
			t.Fatalf("embedded tool missing upstream: %s", proxy.Name())
		}
		want, _ := json.Marshal(live.InputSchema())
		got, _ := json.Marshal(proxy.InputSchema())
		if string(want) != string(got) || live.Description() != proxy.Description() {
			t.Fatalf("embedded metadata differs: %s", proxy.Name())
		}
	}
	if result, err := second.Call(ctx, json.RawMessage(`{}`), nil); err != nil || !result.IsError {
		t.Fatal("real competing desktop call was not blocked")
	}
	a.release()
	checkStatus(second)
	if dials != 1 {
		t.Fatalf("agent switch launched %d MCP processes", dials)
	}
	t.Log("two agent runs used one installed MCP; ControlStatus, ownership and all 11 schemas verified")
}
