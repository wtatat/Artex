package mcp

import (
	"encoding/json"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/tool"
)

func TestImageResultsPreserveOrderAndErrorFlag(t *testing.T) {
	res, err := DecodeToolResult(json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"before"},{"type":"image","mimeType":"image/png","data":"aGVsbG8="},{"type":"text","text":"after"}]}`), &tool.ToolContext{MaxOutputChars: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(res.Content) != 3 || res.Content[1].Type != llm.BlockImage || res.Content[1].Source.Data != "aGVsbG8=" {
		t.Fatalf("lost image or metadata: %#v", res)
	}
}

func TestImageResultsRejectBadPayloads(t *testing.T) {
	for _, raw := range []string{
		`{"content":[{"type":"image","mimeType":"image/png","data":"invalid"}]}`,
		`{"content":[{"type":"image","mimeType":"text/html","data":"aGVsbG8="}]}`,
		`{"content":[{"type":"image","mimeType":"image/png","data":""}]}`,
	} {
		if _, err := DecodeToolResult(json.RawMessage(raw), nil); err == nil {
			t.Fatalf("accepted invalid image: %s", raw)
		}
	}
}
