package report

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
)

var reportLiteral = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "\\", "\\\\",
	"`", "\\`", "*", "\\*", "_", "\\_", "[", "\\[", "]", "\\]", "|", "\\|",
)

func reportMarkdownText(text string) string { return reportLiteral.Replace(text) }

// PortableFindings prepares the saved fields shared by all export formats.
func PortableFindings(findings []db.FindingReportEntry) []db.FindingReportEntry {
	result := make([]db.FindingReportEntry, len(findings))
	for i, finding := range findings {
		finding.TaskDescription = exportText(finding.TaskDescription)
		finding.Name = exportText(finding.Name)
		finding.VulnClass = exportText(finding.VulnClass)
		finding.Severity = exportText(finding.Severity)
		finding.Status = exportText(finding.Status)
		finding.Details = cleanFindingReport(finding.Details)
		finding.Details.CVSS, _ = normalizeCVSS(finding.Details.CVSS)
		if finding.Details.CVSS == nil {
			finding.Details.CVSSReason = nz(finding.Details.CVSSReason, missingCVSS)
		}
		finding.Details.Fixture, _ = anonymizeRegressionFixture(finding.Details.Fixture)
		finding.Traffic = append([]db.FindingReportEvidence(nil), finding.Traffic...)
		for j := range finding.Traffic {
			item := &finding.Traffic[j]
			item.Role = exportText(item.Role)
			item.Method = exportText(item.Method)
		}
		result[i] = finding
	}
	return result
}

func findingTitle(f db.FindingReportEntry) string {
	return nz(f.Name, nz(f.VulnClass, "Без категории"))
}

func findingStem(id int64) string     { return fmt.Sprintf("finding-%d", id) }
func evidenceHeading(id int64) string { return fmt.Sprintf("E-F%d", id) }
func fixtureHeading(id int64) string  { return fmt.Sprintf("Fixture-F%d", id) }
func evidencePath(id int64) string    { return "evidence/" + findingStem(id) + ".md" }
func fixturePath(id int64) string     { return "fixtures/" + findingStem(id) + ".json" }

func evidenceLink(f db.FindingReportEntry, zip bool) string {
	ref := "#" + strings.ToLower(evidenceHeading(f.ID))
	if zip {
		ref = evidencePath(f.ID)
	}
	return fmt.Sprintf("[%s](%s)", evidenceHeading(f.ID), ref)
}

func fixtureLink(f db.FindingReportEntry, zip bool) string {
	ref := "#" + strings.ToLower(fixtureHeading(f.ID))
	if zip {
		ref = fixturePath(f.ID)
	}
	return fmt.Sprintf("[%s](%s)", fixtureHeading(f.ID), ref)
}

func findingReportMarkdown(b *strings.Builder, f db.FindingReportEntry, zip bool) {
	details := f.Details
	write := func(label, text string) {
		fmt.Fprintf(b, "- %s — %s\n", label, reportMarkdownText(nz(text, "Нет данных")))
	}
	if f.TaskID != nil {
		fmt.Fprintf(b, "- Задача #%d\n", *f.TaskID)
	}
	write("Статус", f.Status)
	write("Серьёзность", f.Severity)
	if f.VulnClass != "" {
		write("Класс", f.VulnClass)
	}
	write("Затронутая версия", details.AffectedVersion)
	write("Ожидаемое поведение", details.Expected)
	write("Наблюдаемое поведение", details.Observed)
	fmt.Fprintf(b, "- Доказательство — %s\n", evidenceLink(f, zip))
	write("Влияние", details.Impact)
	write("Рекомендация по исправлению", details.Remediation)
	write("Как проверить исправление", details.Verification)
	if details.TestURL != "" {
		fmt.Fprintf(b, "- [Регрессионный тест](<%s>)\n", details.TestURL)
	}
	if details.CodeVersion != "" {
		write("Версия кода", details.CodeVersion)
	}
	if len(details.Fixture) > 0 {
		fmt.Fprintf(b, "- Обезличенная фикстура — %s\n", fixtureLink(f, zip))
	}
	if cvss := details.CVSS; cvss != nil {
		fmt.Fprintf(b, "- CVSS %s — %.1f · `%s`\n", cvss.Version, *cvss.Score, cvss.Vector)
	} else {
		fmt.Fprintf(b, "- CVSS — без оценки. %s\n", reportMarkdownText(details.CVSSReason))
	}
	if details.EvidenceVersion != nil && *details.EvidenceVersion != f.EvidenceVersion {
		b.WriteString("- Доказательства изменились после сохранения пояснения. Требуется повторный просмотр.\n")
	}
	b.WriteString("\n")
}

func findingsSection(b *strings.Builder, rows []db.FindingReportEntry, zip bool) {
	b.WriteString("## Находки\n\n")
	if len(rows) == 0 {
		b.WriteString("Находок для этого отчёта нет.\n\n")
	}
	for _, f := range rows {
		fmt.Fprintf(b, "### F%d · %s\n\n", f.ID, reportMarkdownText(findingTitle(f)))
		findingReportMarkdown(b, f, zip)
		if zip {
			fmt.Fprintf(b, "[Карточка находки](%s.md)\n\n", findingStem(f.ID))
		}
	}
}

func findingEvidenceMarkdown(b *strings.Builder, f db.FindingReportEntry) {
	fmt.Fprintf(b, "### %s\n\n", evidenceHeading(f.ID))
	if f.Details.Evidence != "" {
		fmt.Fprintf(b, "%s\n\n", reportMarkdownText(f.Details.Evidence))
	} else {
		b.WriteString("Пояснение к доказательству пока не заполнено.\n\n")
	}
	if len(f.Traffic) == 0 {
		return
	}
	b.WriteString("| Запись | Роль | Метод | Код ответа |\n| --- | --- | --- | --- |\n")
	for _, item := range f.Traffic {
		fmt.Fprintf(b, "| #%d | %s | %s | %d |\n", item.ID,
			reportMarkdownText(item.Role), reportMarkdownText(item.Method), item.Status)
	}
	b.WriteString("\n")
}

func embeddedFindingFiles(b *strings.Builder, rows []db.FindingReportEntry) {
	if len(rows) == 0 {
		return
	}
	b.WriteString("## Доказательства и фикстуры\n\n")
	for _, f := range rows {
		findingEvidenceMarkdown(b, f)
		if len(f.Details.Fixture) != 0 {
			fmt.Fprintf(b, "### %s\n\n```json\n%s```\n\n", fixtureHeading(f.ID), fixtureJSON(f.Details.Fixture))
		}
	}
}

func fixtureJSON(raw json.RawMessage) []byte {
	var buf bytes.Buffer
	_ = json.Indent(&buf, raw, "", "  ")
	buf.WriteByte('\n')
	return buf.Bytes()
}

func FindingsMarkdown(rows []db.FindingReportEntry, checks []db.TaskAuditCheck, generatedAt time.Time, zip bool) string {
	var b strings.Builder
	b.WriteString("# Сводный отчёт о находках\n\n")
	fmt.Fprintf(&b, "- Сформирован %s\n- Всего находок — %d\n\n", generatedAt.Format(time.RFC3339), len(rows))
	findingsSection(&b, rows, zip)
	auditExceptions(&b, checks)
	if !zip {
		embeddedFindingFiles(&b, rows)
	}
	return b.String()
}

func FindingsCSV(rows []db.FindingReportEntry) []byte {
	var b bytes.Buffer
	b.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"ID", "Название", "Категория", "Серьёзность", "Статус", "Задача", "Время обнаружения",
		"Затронутая версия", "Наблюдаемое поведение", "Число записей трафика", "ID доказательств трафика"})
	for _, f := range rows {
		ids := make([]string, 0, len(f.Traffic))
		for _, evidence := range f.Traffic {
			ids = append(ids, fmt.Sprint(evidence.ID))
		}
		record := []string{fmt.Sprint(f.ID), findingTitle(f), f.VulnClass, f.Severity, f.Status,
			f.TaskDescription, f.CreatedAt.Format(time.RFC3339), f.Details.AffectedVersion, f.Details.Observed,
			fmt.Sprint(len(ids)), strings.Join(ids, ",")}
		for i, cell := range record {
			if cell != "" && strings.ContainsRune("=+-@", rune(cell[0])) {
				record[i] = "'" + cell
			}
		}
		_ = w.Write(record)
	}
	w.Flush()
	return b.Bytes()
}
