package report

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func auditPhaseLabel(phase string) string {
	switch phase {
	case db.TaskAuditPhasePlanning:
		return "Планирование"
	case db.TaskAuditPhaseEvidenceCollection:
		return "Сбор доказательств"
	case db.TaskAuditPhaseReview:
		return "Проверка выводов"
	default:
		return phase
	}
}

func auditCheckStatusLabel(status string) string {
	switch status {
	case db.TaskAuditStatusPending:
		return "Ожидает"
	case db.TaskAuditStatusInProgress:
		return "В работе"
	case db.TaskAuditStatusCompleted:
		return "Завершена"
	case db.TaskAuditStatusNotApplicable:
		return "Неприменима"
	case db.TaskAuditStatusBlocked:
		return "Заблокирована"
	default:
		return status
	}
}

func auditEvidenceMarkdown(ref db.TaskAuditEvidenceRef) string {
	label := strings.TrimSpace(ref.Label)
	if label == "" {
		label = ref.Ref
	}
	label = strings.NewReplacer("[", "\\[", "]", "\\]", "\n", " ").Replace(label)
	switch ref.Kind {
	case "url":
		return fmt.Sprintf("[%s](%s)", label, ref.Ref)
	case "finding":
		return fmt.Sprintf("[%s](/function/findings/detail?id=%s)", label, url.QueryEscape(ref.Ref))
	default:
		return fmt.Sprintf("%s (`%s`)", label, strings.ReplaceAll(ref.Ref, "`", "'"))
	}
}

func auditMarkdown(audit *db.TaskAudit) string {
	if audit == nil {
		return ""
	}
	var b strings.Builder
	status := "Черновик"
	if audit.CompletedAt != nil {
		status = "Аудит завершён"
	}
	fmt.Fprintf(&b, "## План проверок\n\n")
	fmt.Fprintf(&b, "- **Статус**: %s\n", status)
	fmt.Fprintf(&b, "- **Фаза**: %s\n", auditPhaseLabel(audit.Phase))
	coverage := audit.Coverage
	if coverage.Pct != nil {
		fmt.Fprintf(&b, "- **Покрытие проверок**: %d из %d применимых (%.0f%%)\n", coverage.Completed, coverage.Applicable, *coverage.Pct*100)
	} else {
		fmt.Fprintf(&b, "- **Покрытие проверок**: %d из %d применимых\n", coverage.Completed, coverage.Applicable)
	}
	fmt.Fprintf(&b, "- **Неприменимые**: %d; **заблокированные**: %d\n\n", coverage.NotApplicable, coverage.Blocked)
	if len(audit.Checks) == 0 {
		b.WriteString("_Проверки ещё не выбраны._\n\n")
		return b.String()
	}
	for i, check := range audit.Checks {
		title := check.Title
		if check.WSTGID != "" {
			title = check.WSTGID + " · " + title
		}
		fmt.Fprintf(&b, "### %d. %s\n\n", i+1, title)
		fmt.Fprintf(&b, "- **Статус**: %s\n", auditCheckStatusLabel(check.Status))
		fmt.Fprintf(&b, "- **Ожидаемый результат**: %s\n", nz(check.ExpectedResult, "Не указан"))
		fmt.Fprintf(&b, "- **Фактический результат**: %s\n", nz(check.ActualResult, "Нет результата"))
		if check.SelectedResultID != nil {
			fmt.Fprintf(&b, "- [Открыть доказательства результата #%d](/function/tasks/detail?id=%d&tab=graph&trace_result=%d)\n", *check.SelectedResultID, audit.TaskID, *check.SelectedResultID)
		}
		if check.StatusReason != "" {
			fmt.Fprintf(&b, "- **Причина статуса**: %s\n", check.StatusReason)
		}
		if check.GapAcceptedAt != nil {
			fmt.Fprintf(&b, "- **Пробел принят оператором**: %s\n", check.GapReason)
		}
		if len(check.EvidenceRefs) > 0 {
			links := make([]string, 0, len(check.EvidenceRefs))
			for _, ref := range check.EvidenceRefs {
				links = append(links, auditEvidenceMarkdown(ref))
			}
			fmt.Fprintf(&b, "- **Доказательства**: %s\n", strings.Join(links, "; "))
		} else if check.SelectedResultID == nil {
			b.WriteString("- **Доказательства**: не связаны\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}
