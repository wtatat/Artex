package agent

import (
	"encoding/json"
	"fmt"

	"github.com/Autumn-27/artex/db"
	actool "github.com/Autumn-27/norma/tool"
)

const findingIDGuidance = "\n\n**Занятость с использованием ямы**:finding_id Это независимая уязвимость ID;finding_node_id Это исследовательский узел ID.list_findings / list_task_findings / node_detail / get_task_node_detail Это id Держите как исследуемый узел ID,Возвращается с того же finding_id Читает отдельное число.get_finding_traffic / bind_finding_traffic Используйте свою независимость finding_id.Старый update_finding_report Это finding_id Параметры продолжают проходить finding_node_id.Не накладывай это на меня report_finding Первая строка цифр используется для доказательственных инструментов, и никакие другие цифры не угадываются после неправильного пронумерования."

// The server supplies the persisted setting. A missing setting/host is off.
// Consulted at assembly and again on writes so an already-running session
// cannot keep binding after the user switches the feature off.
var FindingTrafficBindingEnabled func() bool

func findingTrafficBindingEnabled() bool {
	return FindingTrafficBindingEnabled != nil && FindingTrafficBindingEnabled()
}

// Applied after ToolResolve: user descriptions and prompts remain intact, while
// all actual reporters (including Planner and custom chat agents) see the same
// API contract. Disabled/unbound tools are never reintroduced here.
func findingWorkflowTools(agentKey string, tools []actool.CoreTool) ([]actool.CoreTool, string) {
	if !findingTrafficBindingEnabled() {
		out := make([]actool.CoreTool, 0, len(tools))
		for _, tool := range tools {
			if tool.Name() == "bind_finding_traffic" {
				continue
			}
			if agentKey == "reporter" && (tool.Name() == "traffic_search" || tool.Name() == "traffic_get" || tool.Name() == "traffic_blob") {
				continue
			}
			switch tool.Name() {
			case "report_finding", "add_hint", "add_task_hint":
				// Work on a copy: toggling back on must restore the original schema.
				raw, _ := json.Marshal(tool.InputSchema())
				var schema map[string]any
				if json.Unmarshal(raw, &schema) == nil {
					stripTrafficParameters(schema)
					tool = DecorateTool(tool, tool.Description(), schema)
				}
			}
			out = append(out, tool)
		}
		return out, ""
	}
	out := append([]actool.CoreTool(nil), tools...)
	has := map[string]bool{}
	for i, tool := range out {
		has[tool.Name()] = true
		note := ""
		switch tool.Name() {
		case "report_finding":
			note = "\nДефолт по отчету Agent Проверяет и связывает трафик перед подготовкой отчета evidence Ключевой выход, фактический поток, который уже существует ID и их использование в целях отчетности Agent Проверьте запись исполнения; никакие дополнительные пакеты не должны быть связаны: traffic_refs или evidence_hint_id Может представить проверенные ссылки, которые читают это назначение задачи hint ; либо недействительным является результат неспособности сообщить обо всем этом.TCP/Ни один из этих вариантов не требуется finding_id и finding_node_id Это означает отдельные записи и разведочные узлы."
		case "add_hint", "add_task_hint":
			note = "\nКогда нарушение было подтверждено, ID, цель, описание и последовательность проверенного потока (одна полоса вверху, с партией, соответствующей элементам hints) сохраняются в traffic_refs, соответствующей соответствующему намеку, а конкретная уязвимость, которую он продемонстрировал, указана в text. Звонящий не может просто перевернуть текст и отбросить существующую ссылку на поток. Непроверенные кандидаты не могут быть переданы в качестве доказательства."
		case "get_finding_traffic", "bind_finding_traffic", "list_findings", "list_task_findings", "node_detail", "get_task_node_detail", "update_finding_report":
			note = findingIDGuidance
		}
		if note != "" {
			out[i] = DecorateTool(tool, tool.Description()+note, tool.InputSchema())
		}
	}
	guidance := ""
	if has["report_finding"] || has["add_task_hint"] || has["add_hint"] {
		guidance = "\n\n**Передача доказательств потока (факультативно)**:Автоматическая привязка дефолта посредством отчетности Agent Репортер должен: evidence Держите команды аутентификации, выход ключа, реальный поток ID и их использование, пояс миссии intent_id,Удобство отчетности Agent Ретроактивность; не нужно делать, чтобы связать дополнительные наборы.Auto / Planner Не отбрасывайте существующие ссылки со стороны исполнителя при представлении отчетности от имени отчета.add_hint / add_task_hint Доступный traffic_refs Передача; видимая мгновенная привязка все еще совместима report_finding Это traffic_refs / evidence_hint_id.TCP Не могу догадаться ID,Повторное обнаружение невозможно только для патчей."
		if has["add_task_hint"] && !has["add_hint"] {
			guidance += "\nДиалог с платформой не вызывает report_finding напрямую, когда нет контекста миссии; add_task_hint передается существующему аналогу, зарегистрированному Agent и проверенному list_task_findings."
		}
		if has["prove_goal"] || has["goal_met"] {
			guidance += "\nЭта передача / завершается до того, как цель будет определена. Не прекращайте задачу, отменяйте Worker; ни один пакет не требует ожидания или принудительных захватов, когда доказательства не были переданы."
		}
	}
	if has["update_finding_report"] && has["bind_finding_traffic"] && has["get_finding_traffic"] {
		guidance += "\n\n**Автоматический корреляционный трафик перед отчетностью (открыт)**:Вы будете нести ответственность за проверку и связывание трафика для утечек, вызванных этим событием report_finding Назад JSON или get_task_node_detail / list_task_findings Проясни это finding_id и finding_node_id.Ознакомьтесь с деталями лазеек, записями исполнения соответствующего намерения и списком имеющихся доказательств, отдавая приоритет использованию подлинной информации, которую передал репортер ID.Если это сертифицировано как HTTP И инструменты потока доступны traffic_search Кандидат фильтра, повторное использование traffic_get Просьбы о проверке по статьям/Ответ действительно поддерживает лазейку; доменные имена и время используются только для скрининга и не доказывают атрибуцию bind_finding_traffic(finding_id, traffic_refs) Ассоциация, отбор baseline / proof / verification / supporting Используйте только эту ошибку. Не повторяйте создание уязвимости или повторное обнаружение цели get_finding_traffic Свежие новости version,Прочитайте необходимый текст, а затем прочитайте его version Как evidence_version Передай update_finding_report(другой finding_id Параметры остаются в использовании finding_node_id).Существующая привязка не нуждается в повторении.TCP, Пропустить автоматическое связывание, когда оно не собрано, инструменты не доступны или нет точного соответствия, основанного на тексте/Приказы о том, чтобы доказательства были правильно написаны и аргументированы, и чтобы не было никаких спекуляций относительно потока средств."
	}
	if guidance != "" || has["get_finding_traffic"] || has["update_finding_report"] {
		guidance += findingIDGuidance
	}
	return out, guidance
}

func stripTrafficParameters(schema map[string]any) {
	props, _ := schema["properties"].(map[string]any)
	delete(props, "traffic_refs")
	delete(props, "evidence_hint_id")
	if required, ok := schema["required"].([]any); ok {
		kept := required[:0]
		for _, key := range required {
			if key != "traffic_refs" && key != "evidence_hint_id" {
				kept = append(kept, key)
			}
		}
		schema["required"] = kept
	}
	if hints, ok := props["hints"].(map[string]any); ok {
		if items, ok := hints["items"].(map[string]any); ok {
			stripTrafficParameters(items)
		}
	}
}

// HintTrafficSchema is shared by the task-local and cross-task hint tools.
func HintTrafficSchema() map[string]any {
	return map[string]any{"type": "array", "description": "Факультативный: проверенный и соответствующий конкретным ссылкам на уязвимость в этом совете, в порядке удержания; report_finding может быть передан evidence_hint_id для переноса этих ссылок после передачи.", "items": obj(map[string]any{"traffic_id": str("Реальный трафик ID"), "role": str("baseline / proof / verification / supporting"), "note": str("Какой вывод дает транспортная поддержка?")}, "traffic_id")}
}

func (t *ToolSet) findingRefsFromHint(hintID int64, explicit []db.TrafficRef) ([]db.TrafficRef, error) {
	if hintID <= 0 {
		return db.NormalizeTrafficRefs(explicit)
	}
	n, err := t.ts.GetNode(hintID) // local store only: inherited hints cannot supply evidence
	if err != nil {
		return nil, err
	}
	if n == nil || n.Kind != db.KindHint {
		return nil, fmt.Errorf("evidence_hint_id=%d должен быть узлом подсказки для этого инструмента (подсказка о наследовании не может быть использована непосредственно для связывания)", hintID)
	}
	var payload struct {
		Refs []db.TrafficRef `json:"traffic_refs"`
	}
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		return nil, err
	}
	return db.NormalizeTrafficRefs(append(append([]db.TrafficRef{}, explicit...), payload.Refs...))
}
