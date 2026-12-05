package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestFindingReportCVSS(t *testing.T) {
	zero := 0.0
	for _, example := range []struct{ version, vector string }{
		{"2.0", "AV:L/AC:H/Au:M/C:N/I:N/A:N"},
		{"3.1", "CVSS:3.1/AC:L/AV:N/UI:N/PR:N/S:U/C:N/I:N/A:N"},
		{"4.0", "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:N/VI:N/VA:N/SC:N/SI:N/SA:N/E:P"},
	} {
		in := &db.FindingCVSS{Version: example.version, Vector: example.vector, Score: &zero}
		got, err := normalizeCVSS(in)
		if err != nil || got == nil || *got.Score != 0 || got.Vector != example.vector {
			t.Fatalf("lost CVSS %s: %+v %v", example.version, got, err)
		}
	}
	invalid := &db.FindingCVSS{Version: "3.1", Vector: "CVSS:3.1/AV:N/AV:A/AC:L/PR:N/UI:N/S:U/C:N/I:N/A:N", Score: &zero}
	if _, err := normalizeCVSS(invalid); err == nil {
		t.Fatal("duplicate metric accepted")
	}
	details, err := NormalizeFindingReport(db.FindingReportDetails{
		CVSS: &db.FindingCVSS{Version: "3.1", Score: &zero}, CVSSReason: "Влияние на данные не установлено",
	})
	if err != nil || details.CVSS != nil || details.CVSSReason != "Влияние на данные не установлено" {
		t.Fatalf("partial score was not kept blank: %+v %v", details, err)
	}
}

func TestFindingReportFixtureAndLink(t *testing.T) {
	raw := json.RawMessage(`{"a@private.invalid":{"account":"AB","same":"AB"},"bob":"CD","password":"onefixture","session_id":"fixture-cookie","fixture_field_1":"EF","http_status":200,"numeric":67812,"enabled":true}`)
	anon, err := anonymizeRegressionFixture(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := anonymizeRegressionFixture(anon)
	if err != nil || !bytes.Equal(again, anon) {
		t.Fatalf("sanitizing twice changed the fixture: %s vs %s (%v)", anon, again, err)
	}
	for _, secret := range []string{"private.invalid", "onefixture", "fixture-cookie", "67812", `"AB"`, `"CD"`} {
		if bytes.Contains(anon, []byte(secret)) {
			t.Fatalf("source value remained in anonymized fixture: %q", secret)
		}
	}
	if !strings.Contains(string(anon), `"http_status":200`) || !strings.Contains(string(anon), `"enabled":true`) {
		t.Fatal("status code and boolean were lost", string(anon))
	}
	const commit = "5aee6c186db71b3bb38cd844ad53c5c37187ba38"
	const destination = "https://example.invalid/team/repository/blob/" + commit + "/tests/viewer_test.go"
	withCredentials := "https://operator:demo-link-password@example.invalid/team/repository/blob/" + commit + "/tests/viewer_test.go?token=demo-query#L9-L13"
	safe, err := NormalizeRegressionTest(db.RegressionTest{
		Verification: "Проверьте видимость поля. POSTGRES_PASSWORD=demo-credential",
		TestURL:      withCredentials, CodeVersion: commit,
	})
	if err != nil || safe.TestURL != destination+"#L9-L13" || safe.CodeVersion != commit || strings.Contains(safe.Verification, "demo-credential") {
		t.Fatal("link, revision or text retained credentials or was lost", safe, err)
	}
	for _, raw := range []json.RawMessage{json.RawMessage(`"only-a-string"`), json.RawMessage(`{"broken"`)} {
		if _, err := anonymizeRegressionFixture(raw); err == nil {
			t.Fatal("invalid fixture was accepted")
		}
	}
}
