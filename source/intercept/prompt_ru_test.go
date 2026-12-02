package intercept

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseRussianVerdict(t *testing.T) {
	comment := "Действие: чтение файла; Последствия: возвращается содержимое; Правило: A5"
	for _, decision := range []string{"allow", "ask", "deny"} {
		raw, _ := json.Marshal(map[string]string{"decision": decision, "comment": comment})
		got := ParseVerdict(string(raw))
		if got.Action != decision || got.Reason != comment {
			t.Fatalf("Russian verdict lost: %+v", got)
		}
	}
	for _, incomplete := range []string{
		strings.Replace(comment, "чтение файла", "", 1),
		strings.Replace(comment, "возвращается содержимое", "", 1),
		strings.Replace(comment, "; Правило: A5", "", 1),
		strings.Replace(comment, "A5", "", 1),
	} {
		raw, _ := json.Marshal(map[string]string{"decision": "deny", "comment": incomplete})
		if got := ParseVerdict(string(raw)); got.Action != "" {
			t.Fatalf("incomplete verdict accepted: %+v", got)
		}
	}
}
