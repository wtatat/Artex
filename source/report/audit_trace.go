package report

import (
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
)

func auditOutcomeLabel(outcome string) string {
	switch outcome {
	case db.TaskAuditOutcomeRecorded:
		return "Результат записан оператором"
	case db.TaskAuditOutcomeNoDeviation:
		return "Проверка выполнена, отклонение не обнаружено"
	case db.TaskAuditOutcomeDeviationFound:
		return "Проверка выполнена, обнаружено отклонение"
	case db.TaskAuditOutcomeExecutionFailed:
		return "Проверку не удалось выполнить"
	case db.TaskAuditOutcomeNotPerformed:
		return "Проверка ещё не проводилась"
	default:
		return outcome
	}
}

func auditJournalMarkdown(journal *db.TaskAuditJournal) string {
	if journal == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Выводы и трассировка\n\n")
	if journal.CurrentAppVersion != "" {
		fmt.Fprintf(&b, "**Текущая версия приложения**: `%s`\n\n", strings.ReplaceAll(journal.CurrentAppVersion, "`", "'"))
	}
	if len(journal.Attempts) == 0 {
		b.WriteString("_Импортированные выводы отсутствуют._\n\n")
		return b.String()
	}
	for _, attempt := range journal.Attempts {
		result := attempt.Result
		fmt.Fprintf(&b, "### Вывод #%d: %s\n\n", result.ID, result.Conclusion)
		fmt.Fprintf(&b, "- **Проверка**: %s\n", result.CheckTitle)
		if result.Selected {
			b.WriteString("- Учтён в плане проверок\n")
		} else {
			b.WriteString("- Запись журнала\n")
		}
		fmt.Fprintf(&b, "- **Исход**: %s\n", auditOutcomeLabel(attempt.Outcome))
		fmt.Fprintf(&b, "- **Запуск**: `%s`; **роль**: %s\n", attempt.RunID, nz(attempt.TestRole, "Не указана"))
		version := nz(attempt.AppVersion, "Не указана")
		if attempt.IsCurrentVersion {
			version += " — текущая"
		}
		fmt.Fprintf(&b, "- **Версия приложения**: %s\n", version)
		fmt.Fprintf(&b, "- [Открыть трассировку вывода](/function/tasks/detail?id=%d&tab=graph&trace_result=%d)\n", journal.TaskID, result.ID)
		fmt.Fprintf(&b, "- **Основание связи с проверкой**: %s\n", result.CheckBasis)
		fmt.Fprintf(&b, "- **Основание связи с запуском**: %s\n", attempt.Basis)
		supporting, contradicting, hypotheses := 0, 0, 0
		for _, observation := range result.Observations {
			switch observation.Stance {
			case db.TaskAuditStanceSupports:
				supporting++
			case db.TaskAuditStanceContradicts:
				contradicting++
			case db.TaskAuditStanceHypothesis:
				hypotheses++
			}
		}
		fmt.Fprintf(&b, "- **Подтверждающие сведения**: %d; **противоречащие**: %d; **гипотезы**: %d\n\n", supporting, contradicting, hypotheses)
	}
	return b.String()
}
