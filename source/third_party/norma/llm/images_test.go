package llm

import (
	"encoding/json"
	"testing"
)

func imageHistory() []Message {
	return []Message{
		{Role: RoleAssistant, Content: []ContentBlock{{Type: BlockToolUse, ID: "screen", Name: "Screenshot", Input: json.RawMessage(`{}`)}, {Type: BlockToolUse, ID: "state", Name: "Snapshot", Input: json.RawMessage(`{}`)}}},
		{Role: RoleUser, Content: []ContentBlock{
			{Type: BlockToolResult, ToolUseID: "screen", Content: []ContentBlock{ImageBlock("image/png", "aGVsbG8=")}},
			{Type: BlockToolResult, ToolUseID: "state", Content: []ContentBlock{TextBlock("Window ready")}},
		}},
	}
}

func TestChatToolImagesFollowAllToolResults(t *testing.T) {
	msgs := sanitizeOpenAIMessages(toOpenAIMessages("", imageHistory()), false)
	if len(msgs) != 4 || msgs[1].Role != "tool" || msgs[2].Role != "tool" || msgs[3].Role != "user" {
		t.Fatalf("invalid tool pairing/order: %#v", msgs)
	}
	encoded, err := json.Marshal(msgs[3])
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Content []struct {
			Type     string      `json:"type"`
			ImageURL *oaImageURL `json:"image_url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Content) != 2 || wire.Content[1].ImageURL == nil || wire.Content[1].ImageURL.URL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("image lost: %s", encoded)
	}
}

func TestResponsesToolImagesAndTextCompatibility(t *testing.T) {
	items := toResponsesInput(imageHistory())
	if len(items) != 5 || items[2].Type != "function_call_output" || items[3].Type != "function_call_output" || items[4].Role != "user" {
		t.Fatalf("invalid response image order: %#v", items)
	}
	data, _ := json.Marshal(items[4])
	var wire struct {
		Content []orContentPart `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Content) != 2 || wire.Content[1].Type != "input_image" || wire.Content[1].ImageURL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("image lost: %s", data)
	}
	data, _ = json.Marshal(orInputItem{Type: "function_call", CallID: "x", Name: "echo", Arguments: "{}"})
	var obj map[string]any
	_ = json.Unmarshal(data, &obj)
	if _, exists := obj["content"]; exists {
		t.Fatalf("unexpected content on function call: %s", data)
	}
	plain, _ := json.Marshal(toOpenAIMessages("", []Message{UserText("hello")})[0])
	if string(plain) != `{"role":"user","content":"hello"}` {
		t.Fatalf("text format changed: %s", plain)
	}
}

func TestAnthropicToolResultRetainsImageSource(t *testing.T) {
	data, err := json.Marshal(imageHistory()[1])
	if err != nil {
		t.Fatal(err)
	}
	var restored Message
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	b := restored.Content[0].Content[0]
	if b.Type != BlockImage || b.Source == nil || b.Source.Type != "base64" || b.Source.MediaType != "image/png" || b.Source.Data != "aGVsbG8=" {
		t.Fatalf("image source lost: %s", data)
	}
}
