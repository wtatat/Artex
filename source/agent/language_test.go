package agent

import (
	"strings"
	"testing"
)

func TestRussianLanguageAppliesToCustomAgentBodies(t *testing.T) {
	previous := PromptOverride
	t.Cleanup(func() { PromptOverride = previous })
	PromptOverride = func(string) (string, bool) { return "Пользовательские инструкции", true }
	for _, system := range []string{
		plannerSystem("цель", "/data", "/data"),
		workerSystem("", "", "/data", "/data"),
		chatSystem("custom", "/data", "/data/sessions/1"),
	} {
		if !strings.HasPrefix(system, "Пользовательские инструкции") || !strings.HasSuffix(system, russianLanguageSpec) {
			t.Fatalf("custom body or language tail lost: %q", system)
		}
	}
}
