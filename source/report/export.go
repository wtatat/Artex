package report

import (
	"archive/zip"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func auditExceptions(b *strings.Builder, checks []db.TaskAuditCheck) {
	type section struct {
		title   string
		empty   string
		entries []string
	}
	blocked := section{title: "Заблокированные проверки", empty: "Заблокированных проверок нет."}
	accepted := section{title: "Исключения, принятые оператором", empty: "Исключений, принятых оператором, нет."}
	for _, check := range checks {
		label := fmt.Sprintf("Проверка #%d · %s (задача #%d)", check.ID,
			reportMarkdownText(exportText(check.Title)), check.TaskID)
		if check.WSTGID != "" {
			label += " · " + reportMarkdownText(exportText(check.WSTGID))
		}
		if check.Status == db.TaskAuditStatusBlocked {
			blocked.entries = append(blocked.entries, fmt.Sprintf("- %s — %s", label,
				reportMarkdownText(nz(exportText(check.StatusReason), "Причина не указана"))))
		}
		if check.GapAcceptedAt != nil {
			accepted.entries = append(accepted.entries, fmt.Sprintf("- %s — %s", label,
				reportMarkdownText(nz(exportText(check.GapReason), "Причина не указана"))))
		} else if check.Status == db.TaskAuditStatusNotApplicable {
			accepted.entries = append(accepted.entries, fmt.Sprintf("- %s · Неприменима — %s", label,
				reportMarkdownText(nz(exportText(check.StatusReason), "Причина не указана"))))
		}
	}
	for _, part := range []section{blocked, accepted} {
		fmt.Fprintf(b, "## %s\n\n", part.title)
		if len(part.entries) == 0 {
			b.WriteString(part.empty + "\n\n")
			continue
		}
		b.WriteString(strings.Join(part.entries, "\n") + "\n\n")
	}
}

func TaskExportMarkdown(in Input, rows []db.FindingReportEntry, zip bool) string {
	var b strings.Builder
	writeTaskOverview(&b, in, len(rows))
	if in.Reconstructed {
		b.WriteString("Отчёт собран из текущих записей задачи.\n\n")
	}
	var checks []db.TaskAuditCheck
	if in.Audit != nil {
		checks = in.Audit.Checks
		status := "Черновик"
		if in.Audit.CompletedAt != nil {
			status = "Аудит завершён"
		}
		fmt.Fprintf(&b, "## План проверок\n\n- Статус — %s\n- Фаза — %s\n- Покрытие — %d из %d применимых проверок\n\n",
			status, reportMarkdownText(exportText(auditPhaseLabel(in.Audit.Phase))), in.Audit.Coverage.Completed, in.Audit.Coverage.Applicable)
		b.WriteString("| Проверка | Статус | Доказательства в отчёте |\n| --- | --- | --- |\n")
		findings := make(map[string]db.FindingReportEntry, len(rows))
		for _, row := range rows {
			findings[strconv.FormatInt(row.ID, 10)] = row
		}
		for _, check := range checks {
			var links []string
			seen := map[string]bool{}
			for _, ref := range check.EvidenceRefs {
				if f, ok := findings[ref.Ref]; ref.Kind == "finding" && ok && !seen[ref.Ref] {
					links = append(links, evidenceLink(f, zip))
					seen[ref.Ref] = true
				}
			}
			fmt.Fprintf(&b, "| #%d · %s | %s | %s |\n", check.ID, reportMarkdownText(exportText(check.Title)),
				reportMarkdownText(exportText(auditCheckStatusLabel(check.Status))), nz(strings.Join(links, " · "), "—"))
		}
		b.WriteString("\n")
	}
	findingsSection(&b, rows, zip)
	auditExceptions(&b, checks)
	if !zip {
		embeddedFindingFiles(&b, rows)
	}
	return b.String()
}

// WriteReportZIP writes a portable report and the files referenced by its links.
func WriteReportZIP(dst io.Writer, markdown string, findings []db.FindingReportEntry) error {
	archive := zip.NewWriter(dst)
	write := func(name, content string) error {
		w, err := archive.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, content)
		return err
	}
	if err := write("report.md", markdown); err != nil {
		return err
	}
	for _, f := range findings {
		var doc, evidence strings.Builder
		fmt.Fprintf(&doc, "# F%d · %s\n\n", f.ID, reportMarkdownText(findingTitle(f)))
		findingReportMarkdown(&doc, f, true)
		findingEvidenceMarkdown(&evidence, f)
		if err := write(findingStem(f.ID)+".md", doc.String()); err != nil {
			return err
		}
		if err := write(evidencePath(f.ID), evidence.String()); err != nil {
			return err
		}
		if len(f.Details.Fixture) != 0 {
			if err := write(fixturePath(f.ID), string(fixtureJSON(f.Details.Fixture))); err != nil {
				return err
			}
		}
	}
	return archive.Close()
}
