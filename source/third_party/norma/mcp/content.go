package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/tool"
)

// DecodeToolResult is shared by stdio and HTTP so screenshots survive both.
// Base64 is kept in an image block and never sent through text truncation.
func DecodeToolResult(raw json.RawMessage, tc *tool.ToolContext) (tool.Result, error) {
	var res struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Data     string `json:"data"`
			MIMEType string `json:"mimeType"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return tool.Result{}, fmt.Errorf("bad MCP response: %w", err)
	}
	out := tool.Result{IsError: res.IsError}
	for _, block := range res.Content {
		switch block.Type {
		case "text":
			out.Content = append(out.Content, llm.TextBlock(tool.Capture(tc, block.Text)))
		case "image":
			switch block.MIMEType {
			case "image/png", "image/jpeg", "image/webp", "image/gif":
			default:
				return tool.Result{}, fmt.Errorf("unsupported MCP image MIME type %q", block.MIMEType)
			}
			if len(block.Data) == 0 || len(block.Data) > base64.StdEncoding.EncodedLen(20*1024*1024) {
				return tool.Result{}, fmt.Errorf("MCP image is empty or exceeds 20 MiB")
			}
			if _, err := base64.StdEncoding.Strict().DecodeString(block.Data); err != nil {
				return tool.Result{}, fmt.Errorf("invalid MCP image base64: %w", err)
			}
			out.Content = append(out.Content, llm.ImageBlock(block.MIMEType, block.Data))
		default:
			out.Content = append(out.Content, llm.TextBlock("[Unsupported MCP content type: "+block.Type+"]"))
		}
	}
	return out, nil
}
