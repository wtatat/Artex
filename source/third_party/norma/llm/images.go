package llm

import "encoding/json"

type oaImageURL struct {
	URL string `json:"url"`
}

type oaContentPart struct {
	Type     string      `json:"type"`
	Text     string      `json:"text,omitempty"`
	ImageURL *oaImageURL `json:"image_url,omitempty"`
}

type orContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

func imageDataURL(b ContentBlock) string {
	if b.Type != BlockImage || b.Source == nil || b.Source.Type != "base64" || b.Source.Data == "" {
		return ""
	}
	return "data:" + b.Source.MediaType + ";base64," + b.Source.Data
}

// Keep string content for text-only requests and compatibility with gateways.
func (m oaMessage) MarshalJSON() ([]byte, error) {
	type wire oaMessage
	var content any
	if m.Content != "" {
		content = m.Content
	}
	if len(m.Parts) > 0 {
		content = m.Parts
	}
	return json.Marshal(struct {
		wire
		Content any `json:"content,omitempty"`
	}{wire(m), content})
}

func (m orInputItem) MarshalJSON() ([]byte, error) {
	type wire orInputItem
	var content any
	if m.Content != "" {
		content = m.Content
	}
	if len(m.Parts) > 0 {
		content = m.Parts
	}
	return json.Marshal(struct {
		wire
		Content any `json:"content,omitempty"`
	}{wire(m), content})
}
