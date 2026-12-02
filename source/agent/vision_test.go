package agent

import "testing"

func TestModelSeesImages(t *testing.T) {
	vision := []string{
		"gpt-4o", "gpt-4o-mini", "gpt-4.1", "gpt-5", "claude-sonnet-4", "claude-3-5-haiku",
		"gemini-2.0-flash", "qwen2.5-vl-72b", "llama-3.2-11b-vision", "glm-4v", "deepseek-vl2",
		"moondream2", "some-gateway-model",
	}
	for _, m := range vision {
		if !ModelSeesImages(m) {
			t.Errorf("%q: expected vision-capable", m)
		}
	}
	textOnly := []string{
		"deepseek-chat", "deepseek-reasoner", "deepseek-r1", "DeepSeek-V3", "gpt-3.5-turbo",
		"o1-mini", "o1-preview", "o3-mini", "qwen2.5-coder-32b", "codellama-70b", "mixtral-8x7b",
		"gemma-2-27b", "phi-3-mini", "command-r-plus", "text-embedding-3-large",
	}
	for _, m := range textOnly {
		if ModelSeesImages(m) {
			t.Errorf("%q: expected text-only", m)
		}
	}
	if !ModelSeesImages("") {
		t.Errorf("empty model id should default to vision-capable")
	}
}

func TestVisionEnabledHonoursExplicitMode(t *testing.T) {
	// Explicit "on" wins over a text-only-looking id: gateways often keep the
	// upstream name while adding image support.
	cfg := Config{Model: "deepseek-chat", Vision: "on"}
	if !cfg.VisionEnabled() {
		t.Fatal(`vision "on" must override the heuristic`)
	}
	// Explicit "off" wins over a vision-looking id.
	cfg = Config{Model: "gpt-4o", Vision: "off"}
	if cfg.VisionEnabled() {
		t.Fatal(`vision "off" must override the heuristic`)
	}
	// Several spellings are accepted.
	for _, mode := range []string{"on", "ON", "true", "1", "yes", "always"} {
		if !(Config{Model: "deepseek-chat", Vision: mode}).VisionEnabled() {
			t.Errorf("mode %q should enable vision", mode)
		}
	}
	for _, mode := range []string{"off", "OFF", "false", "0", "no", "never"} {
		if (Config{Model: "gpt-4o", Vision: mode}).VisionEnabled() {
			t.Errorf("mode %q should disable vision", mode)
		}
	}
	// Empty mode falls back to the model heuristic.
	if (Config{Model: "gpt-4o", Vision: ""}).VisionEnabled() != true {
		t.Error("auto mode should follow the heuristic (gpt-4o: vision)")
	}
	if (Config{Model: "deepseek-chat", Vision: "auto"}).VisionEnabled() != false {
		t.Error("auto mode should follow the heuristic (deepseek-chat: text)")
	}
}
