package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

const reportDemoCode = "5aee6c186db71b3bb38cd844ad53c5c37187ba38"
const reportDemoTestURL = "https://example.invalid/team/repository/blob/" + reportDemoCode + "/tests/viewer_test.go"
const reportDemoFinding = "Служебное поле доступно роли «Читатель»"
const reportDemoBlocked = "Проверка настроек в браузере"
const reportDemoBlockReason = "Браузерный стенд для этой сборки недоступен."
const reportDemoGapReason = "Оператор принял пробел для версии 1.4.2. Браузерную проверку повторят после восстановления стенда."

var reportDemoSecrets = []string{
	"fixture-body-secret", "fixture-cookie-secret", "fixture-token-secret", "fixture-password-secret",
	"fixture-note-secret", "fixture-url-secret", "fixture-link-password", "fixture-user-31337", "fixture-agent-old-report",
}

type portableReportScenario struct {
	task                 *auditTestTask
	findingID, blockedID int64
	endpoint, export     string
	details              db.FindingReportDetails
}

func seedPortableReportScenario(t *testing.T, testURL string) portableReportScenario {
	t.Helper()
	s, recorded, req := trafficEvidenceServer(t)
	finding, err := s.m.pg.GetFinding(recorded.FindingID)
	if err != nil || finding == nil || finding.TaskID == nil {
		t.Fatal("test finding not found", err)
	}
	id := *finding.TaskID
	if _, err := s.m.pg.Exec(`UPDATE tasks SET description=$2,goal=$3 WHERE id=$1`,
		id, "Демонстрационный аудит настроек", "Проверить видимость служебных настроек для роли «Читатель»."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.Exec(`UPDATE findings SET name=$2,report=$3,evidence=$4 WHERE id=$1`,
		finding.ID, reportDemoFinding, reportDemoSecrets[8], reportDemoSecrets[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.pg.SetFindingStatus(finding.ID, "confirmed"); err != nil {
		t.Fatal(err)
	}
	seedServerEvidenceFlow(t, s, "demo-fixture", []byte(`{"maintenance_mode_visible":true,"secret":"fixture-body-secret"}`))
	sqlite := s.m.traffic.DB()
	if _, err := sqlite.Exec(`UPDATE exchanges SET method='GET',url='http://evidence.local/?token=fixture-url-secret' WHERE id='demo-fixture'`); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.Exec(`UPDATE exchange_bodies SET req_head=?,resp_head=? WHERE id='demo-fixture'`,
		"GET / HTTP/1.1\r\nAuthorization: Bearer "+reportDemoSecrets[2],
		"HTTP/1.1 200 OK\r\nSet-Cookie: sid="+reportDemoSecrets[1]); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("/api/exploration/findings/%d", finding.ID)
	bound := req("POST", base+"/traffic", `{"traffic_refs":[{"traffic_id":"demo-fixture","role":"proof"}]}`)
	requireTaskAuditHTTPStatus(t, bound, 200)
	token, err := signJWT(s.jwtKey)
	if err != nil {
		t.Fatal(err)
	}
	task := &auditTestTask{t: t, pg: s.m.pg, handler: s.Handler(), token: token, id: id,
		base: fmt.Sprintf("/api/tasks/%d/audit", id), report: fmt.Sprintf("/api/report?task=%d", id)}
	task.request("PUT", task.base+"/context", map[string]string{"current_app_version": "1.4.2"}, 200)
	verify := task.check("Видимость служебных полей для читателя")
	blocked := task.check(reportDemoBlocked)
	task.request("PATCH", fmt.Sprintf("%s/checks/%d", task.base, verify.ID), map[string]any{
		"status": "completed", "actual_result": "Служебное поле присутствует в результате для читателя.",
		"evidence_refs": []db.TaskAuditEvidenceRef{{Kind: "finding", Ref: fmt.Sprint(finding.ID)}},
	}, 200)
	task.request("PATCH", fmt.Sprintf("%s/checks/%d", task.base, blocked.ID), map[string]string{
		"status": "blocked", "status_reason": reportDemoBlockReason,
	}, 200)
	task.phase("evidence_collection")
	task.phase("review")
	task.request("POST", fmt.Sprintf("%s/checks/%d/accept-gap", task.base, blocked.ID), map[string]string{"reason": reportDemoGapReason}, 200)
	details := db.FindingReportDetails{
		AffectedVersion: "1.4.2",
		Expected:        "В наборе настроек для роли «Читатель» отображаются только общедоступные поля.",
		Observed:        "Ответ для роли «Читатель» содержал служебное поле maintenance_mode.",
		Evidence:        "В сохранённой записи ответ имел код HTTP 200 и содержал поле maintenance_mode. Фикстура фиксирует наличие поля, ожидаемое отсутствие и код ответа.\nCookie: sid=fixture-note-secret",
		Impact:          "Роль «Читатель» видит внутренний флаг режима обслуживания.",
		Remediation:     "Формировать список настроек по разрешённым для роли полям перед сериализацией ответа.",
		CVSSReason:      "Объём затронутых настроек ещё не установлен.",
		RegressionTest: db.RegressionTest{
			Verification: "Запустите локальный регрессионный сценарий ViewerSettingsHidePrivateFields. Используйте роль «Читатель» и данные фикстуры. Проверка проходит, если результат содержит общедоступные настройки, сохраняет HTTP 200 и не содержит поля maintenance_mode.",
			TestURL:      testURL,
			CodeVersion:  reportDemoCode,
		},
		Fixture: json.RawMessage(`{"http_status":200,"expected":{"maintenance_mode_visible":false},"observed":{"maintenance_mode_visible":true},"tenant_id":"fixture-user-31337","password":"fixture-password-secret"}`),
	}
	details = decodeTaskAuditHTTP[db.FindingReportDetails](t, task.request("PUT", base+"/report-details", details, 200))
	return portableReportScenario{task: task, findingID: finding.ID, blockedID: blocked.ID, endpoint: base + "/report-details",
		export: fmt.Sprintf("/api/report/export?task=%d", id), details: details}
}

func reportArchiveFiles(t *testing.T, body []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string]string, len(r.File))
	for _, item := range r.File {
		f, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[item.Name] = string(data)
	}
	return files
}

func assertNoReportSecrets(t *testing.T, body string) {
	t.Helper()
	for _, secret := range reportDemoSecrets {
		if strings.Contains(body, secret) {
			t.Fatalf("report leaked synthetic credential %q", secret)
		}
	}
}

func TestTaskReportExportsRedactedFindingAndBlockedCheck(t *testing.T) {
	url := strings.Replace(reportDemoTestURL, "https://", "https://viewer:"+reportDemoSecrets[6]+"@", 1) +
		"?access_token=" + reportDemoSecrets[5] + "#L9"
	demo := seedPortableReportScenario(t, url)
	task := demo.task
	if demo.details.TestURL != reportDemoTestURL+"#L9" || demo.details.EvidenceVersion == nil || *demo.details.EvidenceVersion != 1 {
		t.Fatal("report metadata was not saved with its evidence version")
	}
	unauthenticated := doTaskAuditHTTP(t, task.handler, "", http.MethodGet, demo.export+"&format=md", nil)
	requireTaskAuditHTTPStatus(t, unauthenticated, 401)
	draft := task.request("GET", demo.export+"&format=md", nil, 200).Body.String()
	if !strings.Contains(draft, "Черновик") {
		t.Fatal("expected a draft before completion")
	}
	task.request("POST", task.base+"/complete", nil, 200)
	markdown := task.request("GET", demo.export+"&format=md", nil, 200).Body.String()
	id := demo.findingID
	anchor := fmt.Sprintf("#e-f%d", id)
	for _, want := range []string{reportDemoFinding, reportDemoBlocked, reportDemoGapReason, reportDemoBlockReason,
		"Затронутая версия — 1.4.2", "Ожидаемое поведение", "Наблюдаемое поведение", "Влияние", "Рекомендация по исправлению",
		"ViewerSettingsHidePrivateFields", reportDemoCode, reportDemoTestURL + "#L9", demo.details.CVSSReason, "## Исключения, принятые оператором",
		"(" + anchor + ")", fmt.Sprintf("### E-F%d\n", id), fmt.Sprintf("### Fixture-F%d\n", id), `"maintenance_mode_visible": true`} {
		if !strings.Contains(markdown, want) {
			t.Fatalf("Markdown has no %q:\n%s", want, markdown)
		}
	}
	assertNoReportSecrets(t, markdown)
	archive := task.request("GET", demo.export+"&format=zip", nil, 200)
	files := reportArchiveFiles(t, archive.Body.Bytes())
	evidencePath := fmt.Sprintf("evidence/finding-%d.md", id)
	fixturePath := fmt.Sprintf("fixtures/finding-%d.json", id)
	if len(files) != 4 || !strings.Contains(files[evidencePath], `maintenance\_mode`) || !strings.Contains(files[evidencePath], "| GET | 200 |") ||
		!strings.Contains(files[fixturePath], `"http_status": 200`) || !strings.Contains(files["report.md"], reportDemoGapReason) {
		t.Fatal("missing offline report evidence, fixture or exceptions", files)
	}
	links := regexp.MustCompile(`\]\(([\w/-]+\.(?:md|json))\)`)
	for name, content := range files {
		assertNoReportSecrets(t, content)
		for _, match := range links.FindAllStringSubmatch(content, -1) {
			if _, ok := files[match[1]]; !ok {
				t.Fatalf("broken link in %s: %s", name, match[1])
			}
		}
	}
	history, err := task.pg.ListTaskAuditEvents(task.id, nil, 10)
	if err != nil || len(history) == 0 || !history[0].HasReport {
		t.Fatal("missing structured revision", err)
	}
	revision := fmt.Sprintf("&revision=%d", history[0].ID)
	demo.details.Observed = "Обновление после фиксации отчёта."
	task.request("PUT", demo.endpoint, demo.details, 200)
	if got := task.request("GET", demo.export+"&format=md"+revision, nil, 200).Body.String(); got != markdown {
		t.Fatal("historical Markdown changed")
	}
	if got := task.request("GET", demo.export+"&format=zip"+revision, nil, 200).Body.Bytes(); !bytes.Equal(got, archive.Body.Bytes()) {
		t.Fatal("historical ZIP changed")
	}
	if _, err := task.pg.Exec(`UPDATE task_audit_events SET report_input=NULL WHERE id=$1`, history[0].ID); err != nil {
		t.Fatal(err)
	}
	task.request("GET", demo.export+"&format=zip"+revision, nil, 409)
	if got := task.request("GET", demo.export+"&format=md", nil, 200).Body.String(); !strings.Contains(got, demo.details.Observed) ||
		!strings.Contains(got, "собран из текущих записей") {
		t.Fatal("legacy audit did not get a newly generated safe export")
	}
}

func TestFindingReportTemplates(t *testing.T) {
	task := newAuditTestTask(t)
	path := findingReportsPath + "/regression-templates"
	name := fmt.Sprintf("Review fixture %d", task.id)
	t.Cleanup(func() { _, _ = task.pg.Exec(`DELETE FROM finding_regression_templates WHERE name=$1`, name) })
	template := map[string]any{
		"preview": true, "name": name, "verification": "Проверить набор полей. Authorization: Bearer fixture-token-secret",
		"test_url": reportDemoTestURL, "code_version": reportDemoCode,
	}
	preview := decodeTaskAuditHTTP[db.FindingRegressionTemplate](t, task.request("POST", path, template, 200))
	if preview.ID != 0 || preview.Verification != "Проверить набор полей. [скрыто]" {
		t.Fatal("preview was not sanitized", preview)
	}
	before := decodeTaskAuditHTTP[[]db.FindingRegressionTemplate](t, task.request("GET", path, nil, 200))
	for _, existing := range before {
		if existing.Name == name {
			t.Fatal("preview saved a template")
		}
	}
	saved := decodeTaskAuditHTTP[db.FindingRegressionTemplate](t, task.request("POST", path, preview, 201))
	retry := decodeTaskAuditHTTP[db.FindingRegressionTemplate](t, task.request("POST", path, preview, 201))
	if saved.ID <= 0 || saved != retry || saved.RegressionTest != preview.RegressionTest {
		t.Fatal("saved template differs from review or retry")
	}
	preview.Verification = "Other procedure"
	task.request("POST", path, preview, 409)
}
