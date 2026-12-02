package agent

import (
	"strings"

	"github.com/Autumn-27/artex/db"
)

// constraintBlock renders this task's operation constraints (task_constraints) as a
// high-priority block appended to the planner/worker system prompt. allow/deny are
// grouped; empty string when there are no constraints (or ts is nil). The framing
// deliberately puts these ABOVE the exploration/expansion heuristics so a declared
// boundary wins the tug-of-war against "chase another entry surface".
func constraintBlock(ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	rows, err := ts.ListConstraints()
	if err != nil || len(rows) == 0 {
		return ""
	}
	var allow, deny []string
	for _, c := range rows {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		if c.Kind == "allow" {
			allow = append(allow, "- "+text)
		} else {
			deny = append(deny, "- "+text)
		}
	}
	if len(allow) == 0 && len(deny) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n[Приоритеты в отношении портирования (высочайший приоритет, прежде всего наземное исследование расширений /; каждое сгенерированное действие должно проверяться самостоятельно до совершения нарушения или не допускается):")
	if len(allow) > 0 {
		b.WriteString("\nРазрешенные операции:\n")
		b.WriteString(strings.Join(allow, "\n"))
	}
	if len(deny) > 0 {
		b.WriteString("\nЗапрещенная операция:\n")
		b.WriteString(strings.Join(deny, "\n"))
	}
	b.WriteString("\n(Найдены новые цели за пределами границ/Новый порт/Новый мэйнфрейм не является авторизацией: если он не попадает в пределы вышеупомянутого разрешения, он записывается как out-of-scope Факты также пропускаются и не могут быть использованы для их производного намерения или исполнения")
	return b.String()
}
