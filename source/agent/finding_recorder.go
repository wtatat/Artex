package agent

import (
	"context"

	"github.com/Autumn-27/artex/db"
)

// FindingRecorder is injected by the host; agents never synthesize or copy
// evidence bodies themselves. Its implementation owns the atomic write.
type FindingRecorder interface {
	Record(context.Context, db.RecordFindingInput, []db.TrafficRef) (*db.RecordedFinding, error)
}

// Tool-use guidance is appended without replacing the user's editable prompt.
// It does not require capture or claim that unavailable traffic tools exist.
const findingTrafficGuidance = "\n\n**Доказательства утечки (факультативно)**:Вызов report_finding Если вы проверили и подтвердили поддержку для заключения пробела при отчетности HTTP Запрос/Ответ, доступный traffic_refs Мы привяжем его к реальной вещи в порядке повторного появления ID;Доменные имена и время выбираются только для кандидатов и не считаются связанными.TCP Подожди, подожди, подожди HTTP Пробелы, пропуски или пропуски, когда они не собраны или не точно подобраны [],в evidence Хранит другие проверяемые доказательства, такие как вывод команд, журналы и рекомендует объяснить причины не связывания ID,И не просто обнаружите это снова."

func (t *ToolSet) SetFindingRecorder(r FindingRecorder)   { t.findingRecorder = r }
func (w *Worker) SetFindingRecorder(r FindingRecorder)    { w.findingRecorder = r }
func (p *Planner) SetFindingRecorder(r FindingRecorder)   { p.findingRecorder = r }
func (m *MainAgent) SetFindingRecorder(r FindingRecorder) { m.findingRecorder = r }
