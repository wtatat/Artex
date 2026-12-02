package server

import (
	"context"
	"encoding/json"
	"testing"

	actool "github.com/Autumn-27/norma/tool"
)

func TestDesktopLeasePreventsInterleavedWorkers(t *testing.T) {
	called := 0
	tool := actool.Build(actool.Spec{Name: "fixture", Run: func(context.Context, json.RawMessage, *actool.ToolContext) (actool.Result, error) {
		called++
		return actool.Text("ok"), nil
	}})
	a, b := &desktopLease{}, &desktopLease{}
	defer a.release()
	defer b.release()
	first := &desktopLeaseTool{CoreTool: tool, lease: a}
	second := &desktopLeaseTool{CoreTool: tool, lease: b}
	if result, err := first.Call(context.Background(), nil, nil); err != nil || result.IsError {
		t.Fatalf("first owner: %v %v", result, err)
	}
	if result, err := first.Call(context.Background(), nil, nil); err != nil || result.IsError {
		t.Fatalf("same owner: %v %v", result, err)
	}
	if result, err := second.Call(context.Background(), nil, nil); err != nil || !result.IsError {
		t.Fatalf("competing worker was not rejected: %v %v", result, err)
	}
	if called != 2 {
		t.Fatalf("busy worker reached upstream server: calls=%d", called)
	}
	a.release()
	if result, err := second.Call(context.Background(), nil, nil); err != nil || result.IsError {
		t.Fatalf("ownership not released: %v %v", result, err)
	}
}
