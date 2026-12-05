// Package report renders the task report and portable exports.
package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/db"
)

type Input = db.TaskAuditReportData

func writeTaskOverview(b *strings.Builder, in Input, findings int) {
	fmt.Fprintf(b, "# Отчёт о проверке — %s\n\n", reportMarkdownText(nz(exportText(in.Title), "Задача без названия")))
	fmt.Fprintf(b, "- Цель задачи — %s\n", reportMarkdownText(nz(exportText(in.Goal), "Не задана")))
	fmt.Fprintf(b, "- Сформирован %s\n\n", in.GeneratedAt.Format("2006-01-02 15:04:05 MST"))
	fmt.Fprintf(b, "## Сводка\n\n- Находок в отчёте — **%d**\n", findings)
	if len(in.AssetCounts) > 0 {
		types := make([]string, 0, len(in.AssetCounts))
		for key := range in.AssetCounts {
			types = append(types, key)
		}
		sort.Strings(types)
		assets := make([]string, 0, len(types))
		for _, key := range types {
			assets = append(assets, fmt.Sprintf("%s %d", reportMarkdownText(exportText(key)), in.AssetCounts[key]))
		}
		fmt.Fprintf(b, "- Активы — %s\n", strings.Join(assets, " · "))
	}
	b.WriteString("\n")
}

// Markdown keeps the in-app audit and trace links alongside the report findings.
func Markdown(in Input) string {
	rows := PortableFindings(in.ReportFindings)
	var b strings.Builder
	writeTaskOverview(&b, in, len(rows))
	b.WriteString(auditMarkdown(in.Audit))
	b.WriteString(auditJournalMarkdown(in.AuditJournal))
	findingsSection(&b, rows, false)
	if in.Audit != nil {
		auditExceptions(&b, in.Audit.Checks)
	}
	embeddedFindingFiles(&b, rows)
	return b.String()
}

func nz(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
