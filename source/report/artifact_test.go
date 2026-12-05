package report

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestArtifactSummaryKeepsTailWarning(t *testing.T) {
	rows := []string{}
	for i := range 50 {
		rows = append(rows, fmt.Sprintf(`{"name":"record-%d","status":"ok","password":"hidden-field","payload":"unprojected body"}`, i))
	}
	rows = append(rows, `{"severity":"critical","message":"Tail warning. authorization: Bearer hidden-header"}`)
	warnings := strings.TrimSuffix(strings.Repeat(`"Less important warning",`, 15), ",")
	data := []byte(`{"result_type":"verification","records":[` + strings.Join(rows, ",") + `],"warnings":[` + warnings + `]}`)
	result := SummarizeArtifact("JSON", data)
	if result.ParseError != "" || result.ResultType != "verification" || result.TotalRecords != 51 ||
		result.IncludedRecords != 6 || result.OmittedRecords != 45 || result.OmittedWarnings != 8 {
		t.Fatalf("unexpected limits or type: %+v", result)
	}
	output, _ := json.Marshal(result)
	if !strings.Contains(string(output), "Tail warning.") || !strings.Contains(string(output), `"level":"critical"`) {
		t.Fatal("late critical diagnostic was lost")
	}
	for _, value := range []string{"hidden-field", "hidden-header", "unprojected body"} {
		if strings.Contains(string(output), value) {
			t.Fatalf("unprojected value %q was retained", value)
		}
	}
}

func TestArtifactSummaryRecognizesLogWarning(t *testing.T) {
	entries := strings.Repeat(`"OK",`, 30) + `"[CRITICAL] Late log warning"`
	result := SummarizeArtifact("JSON", []byte("["+entries+"]"))
	if len(result.Warnings) != 1 || result.Warnings[0].Level != "critical" || !strings.Contains(result.Warnings[0].Text, "Late log warning") {
		t.Fatalf("unexpected diagnostics: %+v", result.Warnings)
	}
}

func TestArtifactSummaryXML(t *testing.T) {
	xmlText := `<?xml version="1.0" encoding="UTF-16"?><!DOCTYPE document>
<document><results><result status="ok"><title>Configuration review</title></result><result status="ok">
<title>Second record</title><credential name="api_key" value="hidden-attribute"/></result></results>
<warnings><warning severity="critical"><message>Конец файла. Exact local-key-value and https://login:hidden-url@example.invalid/private.</message></warning></warnings>
</document>`
	content := []byte{0xff, 0xfe}
	for _, word := range utf16.Encode([]rune(xmlText)) {
		content = binary.LittleEndian.AppendUint16(content, word)
	}
	result := SummarizeArtifact("XML", content, "local-key-value")
	if result.ParseError != "" || result.ResultType != "document" || result.TotalRecords != 2 || result.IncludedRecords != 2 ||
		len(result.Warnings) != 1 || result.Warnings[0].Level != "critical" || !strings.Contains(result.Warnings[0].Text, "Конец файла.") {
		t.Fatalf("unexpected XML summary: %+v", result)
	}
	output, _ := json.Marshal(result)
	for _, value := range []string{"hidden-attribute", "hidden-url", "local-key-value"} {
		if strings.Contains(string(output), value) {
			t.Fatalf("credential %q appeared in projection", value)
		}
	}
}

func TestArtifactSummaryParseErrorsContainNoInput(t *testing.T) {
	for _, test := range []struct {
		format string
		input  string
	}{
		{"JSON", `{"records":[{"title":"broken-value"}`},
		{"JSON", `{"records":[]} {"title":"broken-value"}`},
		{"XML", `<report><result>broken-value</report>`},
		{"XML", `<report/><record>broken-value</record>`},
	} {
		result := SummarizeArtifact(test.format, []byte(test.input))
		if result.ParseError == "" || strings.Contains(result.ParseError, "broken-value") ||
			result.IncludedRecords != 0 || len(result.Warnings) != 0 {
			t.Fatalf("invalid input did not produce a clean parse error: %+v", result)
		}
	}
	if value := ArtifactSafeText("Review incomplete. client_secret:\nplain-value", 100); value != "Review incomplete. [скрыто]" {
		t.Fatalf("multiline credential was retained: %q", value)
	}
}
