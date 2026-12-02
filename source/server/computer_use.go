package server

import (
	"context"
	"encoding/json"
	"sync"

	actool "github.com/Autumn-27/norma/tool"
)

const desktopMCPName = "windows-computer-use"

var desktopOwner sync.Mutex

// One lease belongs to one agent run; ownership spans its observation/action
// loop, so another worker cannot move the window between observation and click.
type desktopLease struct {
	action sync.Mutex
	held   bool
}

func (l *desktopLease) release() {
	l.action.Lock()
	defer l.action.Unlock()
	if l.held {
		l.held = false
		desktopOwner.Unlock()
	}
}

type desktopLeaseTool struct {
	actool.CoreTool
	lease *desktopLease
}

func (t *desktopLeaseTool) IsConcurrencySafe(json.RawMessage) bool { return false }

func (t *desktopLeaseTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	t.lease.action.Lock()
	defer t.lease.action.Unlock()
	if err := ctx.Err(); err != nil {
		return actool.Result{}, err
	}
	if !t.lease.held {
		if !desktopOwner.TryLock() {
			return actool.Errorf("Рабочий стол занят другим агентом ARTEX. Не выполняй параллельное управление: дождись завершения его работы, затем повтори Snapshot."), nil
		}
		t.lease.held = true
	}
	return t.CoreTool.Call(ctx, in, tc)
}
