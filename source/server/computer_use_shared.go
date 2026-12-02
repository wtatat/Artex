package server

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/mcp"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// Exported from the pinned windows-mcp==0.8.8 using initialize + tools/list.
// Keeping schemas in the binary lets skill discovery work without starting Python.
//
//go:embed windows_computer_tools.json
var desktopToolCatalogJSON []byte

type desktopToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

var desktopToolDefinitions = sync.OnceValues(func() ([]desktopToolDefinition, error) {
	var catalog struct {
		Tools []desktopToolDefinition `json:"tools"`
	}
	if err := json.Unmarshal(desktopToolCatalogJSON, &catalog); err != nil {
		return nil, err
	}
	if len(catalog.Tools) == 0 {
		return nil, fmt.Errorf("empty Windows-MCP tool catalog")
	}
	return catalog.Tools, nil
})

// One backend belongs to the ARTEX server, not an agent run. Agent-local tools
// keep their own desktopLease, so sharing transport never shares desktop ownership.
type sharedDesktopMCP struct {
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex // serializes connect, calls, configuration changes and close
	dial   func(context.Context, *db.MCPServer) (mcpClient, error)
	client mcpClient
	key    [32]byte
	tools  map[string]actool.CoreTool
}

func newSharedDesktopMCP(dial func(context.Context, *db.MCPServer) (mcpClient, error)) *sharedDesktopMCP {
	ctx, cancel := context.WithCancel(context.Background())
	return &sharedDesktopMCP{ctx: ctx, cancel: cancel, dial: dial}
}

// Tools builds metadata-only proxies. Neither construction, schema lookup nor
// permission checks connect to the server. The enclosing desktopLeaseTool must
// acquire ownership before Call can reach this shared backend.
func (p *sharedDesktopMCP) Tools(server *db.MCPServer) ([]actool.CoreTool, error) {
	definitions, err := desktopToolDefinitions()
	if err != nil {
		return nil, err
	}
	config := *server
	config.Args = append(json.RawMessage(nil), server.Args...)
	config.Env = append(json.RawMessage(nil), server.Env...)
	config.Tools = nil // tool cache updates do not change the connection
	out := make([]actool.CoreTool, 0, len(definitions))
	for _, definition := range definitions {
		name := mcp.ToolName(config.Name, definition.Name)
		// Callers may override schemas per agent; never share mutable schema maps.
		var schema map[string]any
		if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
			return nil, fmt.Errorf("Windows-MCP schema %s: %w", name, err)
		}
		out = append(out, actool.Build(actool.Spec{
			Name: name, Description: definition.Description, Schema: schema,
			Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
				return permission.AskUser("call MCP tool " + name + "?")
			},
			Run: func(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
				return p.call(ctx, &config, name, in, tc)
			},
		}))
	}
	return out, nil
}

func (p *sharedDesktopMCP) call(ctx context.Context, server *db.MCPServer, name string, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	// Server shutdown also cancels calls whose agent context has not unwound yet.
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	defer cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ctx.Err(); err != nil {
		return actool.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return actool.Result{}, err
	}
	encoded, err := json.Marshal(server)
	if err != nil {
		return actool.Result{}, err
	}
	key := sha256.Sum256(encoded)
	if p.client != nil && p.key != key {
		p.resetLocked()
	}
	if p.client == nil {
		// Bound startup/handshake time without shortening a legitimate tool action.
		startupCtx, startupCancel := context.WithTimeout(ctx, 90*time.Second)
		client, err := p.dial(startupCtx, server)
		if err != nil {
			startupCancel()
			return actool.Errorf("Не удалось запустить Windows-MCP: " + err.Error()), nil
		}
		tools, err := client.Tools(startupCtx)
		startupCancel()
		if err != nil {
			_ = client.Close()
			return actool.Errorf("Не удалось получить инструменты Windows-MCP: " + err.Error()), nil
		}
		p.client, p.key = client, key
		p.tools = make(map[string]actool.CoreTool, len(tools))
		for _, tool := range tools {
			p.tools[tool.Name()] = tool
		}
	}
	tool := p.tools[name]
	if tool == nil {
		return actool.Errorf("Windows-MCP не предоставляет инструмент " + name + ". Проверь установленную версию windows-mcp==0.8.8."), nil
	}
	result, err := tool.Call(ctx, in, tc)
	if err != nil || result.IsError {
		// The request may already have acted on the desktop: never replay it.
		// A later explicit call can establish a fresh connection after a failure.
		p.resetLocked()
	}
	return result, err
}

func (p *sharedDesktopMCP) resetLocked() {
	if p.client != nil {
		_ = p.client.Close()
	}
	p.client, p.tools = nil, nil
}

func (p *sharedDesktopMCP) Close() {
	p.cancel() // interrupt an in-flight call before waiting for its mutex
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resetLocked()
}
