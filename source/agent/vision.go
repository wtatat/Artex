package agent

// Vision capability: can the model this agent runs on actually look at an image?
//
// Why this exists: Read used to answer every binary file — images included — with
// "[binary file … not shown]". A vision model therefore never received the
// screenshot, and in practice fell back to an OCR tool instead of looking. Now
// Read attaches the picture, but only when the profile is actually able to accept
// image content: sending an image part to a text-only endpoint fails the whole
// request (400), which would break perfectly good text-only setups.
//
// Resolution order (Config.VisionEnabled):
//  1. explicit profile mode "on" / "off" — the operator knows best;
//  2. otherwise a heuristic on the model id, with "can see" as the default,
//     because a model that cannot will merely get a placeholder after the
//     operator flips the profile switch to "off".

import "strings"

// visionTextOnlyMarkers are model-id fragments of families whose chat endpoints do
// not accept image input. Matched case-insensitively as substrings, since gateways
// usually keep the upstream model id in the profile's model field. Deliberately
// narrow: a wrong match here silently blinds a model that could see, so only
// unambiguous text-only ids are listed (o1/o3 full models DO accept images, so
// only their -mini/-preview variants are here).
var visionTextOnlyMarkers = []string{
	"deepseek-chat", "deepseek-reasoner", "deepseek-coder", "deepseek-v3", "deepseek-r1",
	"gpt-3.5", "text-davinci",
	"o1-mini", "o1-preview", "o3-mini",
	"qwen2.5-coder", "qwen-2.5-coder", "qwen-coder",
	"codellama", "llama-2", "llama2", "llama-3-8b", "llama3-8b", "mixtral", "gemma-2", "gemma2",
	"phi-3", "phi3",
	"command-r", "grok-beta",
	"text-embedding", "whisper",
}

// ModelSeesImages reports whether a model id is expected to accept image content.
// Unknown ids are treated as vision-capable: the feature exists to let models see,
// and the per-profile switch is the escape hatch when the guess is wrong.
func ModelSeesImages(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return true
	}
	for _, marker := range visionTextOnlyMarkers {
		if strings.Contains(m, marker) {
			return false
		}
	}
	return true
}

// VisionEnabled resolves the effective capability from the profile's mode:
// "on"/"off" (several spellings) are authoritative, anything else falls back to
// the model heuristic.
func (c Config) VisionEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(c.Vision)) {
	case "on", "true", "1", "yes", "always":
		return true
	case "off", "false", "0", "no", "never":
		return false
	}
	return ModelSeesImages(c.Model)
}
