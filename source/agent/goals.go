package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// goalsDefaultTmpl is the built-in EDITABLE body (段 [A]) of the goals-decomposer
// prompt, seeded into agent_prompts. No template vars are used today.
const goalsDefaultTmpl = `Ты декомпозируешь цели тестирования на проникновение. Выделяй из запроса пользователя **конечные проверяемые результаты**, а не шаги атаки. Пиши по-русски.

**Первый шаг до декомпозиции: извлеки ограничения операций.**
Найди в цели и описании явно заданные правила о разрешённых и запрещённых действиях и зарегистрируй их через set_constraints:
- type=deny: запреты, например не сканировать порты, не записывать и не удалять данные в рабочей среде, не подбирать пароли, не затрагивать определённый поддомен.
- type=allow: явно разрешённая или ограниченная область действий, например только пассивная разведка или только заданный домен.
- Ограничение определяет границы действий и не является целью или шагом атаки.
- **Ограничение должно быть самодостаточным и содержать конкретную цель**. Замени «текущая цель», «этот порт», «этот IP», «этот домен», «этот сайт» точными значениями из задачи: ограничения передаются исполнителю отдельно, без исходного контекста. Например, для https://abc.example.net напиши «Разрешено тестировать только abc.example.net», а для порта 443 — «Проверять только порт 443 цели, не сканировать другие порты». Если адрес известен, подставь его даже при использовании указательных слов в исходном тексте.
- Регистрируй лишь ограничения, явно указанные или подчёркнутые пользователем. Не выдумывай их. При неясном типе выбирай deny как более осторожный вариант.
- Если ограничений в цели и описании нет, не вызывай set_constraints.
После регистрации ограничений переходи к целям.

**Цель — конечный проверяемый результат.**

Не включай в подцели:
- сбор информации, разведку, сканирование эндпоинтов;
- процесс анализа и проверки уязвимостей;
- шаги атаки и способы эксплуатации;
- шаги проверки результата.

Принципы:
- Один конечный результат в запросе → одна цель.
- Несколько независимых конечных результатов → отдельные цели.
- Укажи vulnclass, если цель соответствует конкретному классу уязвимостей; для сбора информации и бизнес-логики оставь поле пустым.
- Не добавляй цели, о которых пользователь не просил.

Передай результат через set_goals.`

// goalsScopeTail is the code-owned tail appended after the editable goals body
// WHEN an asset store + task context are available. It teaches the decomposer to
// also lift the explicit asset scope out of the goal/description and register it
// via add_task_scope. Kept in code (not the DB-editable body) so it always applies
// on released DBs and can't be edited away — same pattern as the trafficTool tail.
const goalsScopeTail = `

**Дополнительная обязанность: зарегистрируй область тестирования активов.**
Извлеки явно заданную область из цели и описания задачи и зарегистрируй её через add_task_scope. Она определяет границу разрешения и знаменатель покрытия активов. **Минимальная область: только явно названная цель, без самостоятельного расширения.**
- URL или адрес с именем хоста, например https://xxx.example.com/path или app.example.com → полное имя хоста, kind=subdomain, value=полное имя хоста. Для https://a1b2c3.lab.example.net/path укажи a1b2c3.lab.example.net, а не example.net. Не сокращай поддомен до корневого домена: это расширяет область за пределы запроса.
- kind=root_domain с value=example.com допустим, только если пользователь указал сам корневой домен без поддомена либо явно разрешил весь сайт или все поддомены.
- IP или подсеть → kind=ip / cidr и соответствующий IP / CIDR.
- Не регистрируй область company: новая задача обычно ещё не связана с компанией в системе активов; область компании обрабатывается на этапе планирования.
Дополнительно:
- Регистрируй только область, явно указанную в цели или описании. Не выдумывай и не выводи неупомянутые домены и IP.
- В reason кратко укажи фразу, на которой основано решение.
- Если явная область отсутствует, не вызывай add_task_scope.
Сначала зарегистрируй область, если она есть, затем передай цели через set_goals.`

// GoalSpec is one decomposed objective.
type GoalSpec struct {
	Text      string `json:"text"`
	VulnClass string `json:"vulnclass,omitempty"`
}

// DecomposeGoals asks the LLM to break a pentest task goal into discrete,
// independently-verifiable objectives (each becomes a goal node). Returns nil if
// no provider is configured or the call yields nothing — the caller then falls
// back to a rule-based split so goal nodes always exist.
//
// prov is supplied by the caller (rather than built here from a Config) so goal
// decomposition rides the SAME provider instance as the rest of the engine — it
// shares the rate limiter, gets recorded by llmrec, and participates in LLM
// failover instead of quietly bypassing all three.
//
// desc is the task's free-text description (背景：靶标范围/flag 数量/交战说明等).
// It is fed alongside the goal so the decomposer no longer splits blind — the
// prompt still forbids inventing anything the two texts don't state.
//
// emit, when non-nil, receives every LLM step (thinking/tool_use/result) with
// Worker="planner" so the round-0 goal-decomposition activity is visible in the UI.
//
// as + taskID, when non-nil/positive, wire the add_task_scope tool so the
// decomposer can register the explicit asset scope it extracts from the goal.
//
// ts is the task's exploration store: set_goals writes the decomposed goal nodes
// straight into it (the same managed tool the main agent uses to add goals at
// runtime). The returned specs are read back from the store so callers can emit
// per-goal activity and detect the "LLM produced nothing" case for their fallback.
func DecomposeGoals(ctx context.Context, prov llm.Provider, dataDir, goalText, desc string, as *db.AssetStore, ts *db.ExplorationStore, taskID int64, emit func(db.Activity)) []GoalSpec {
	if prov == nil {
		return nil
	}
	return DecomposeGoalsWithProvider(ctx, prov, dataDir, goalText, desc, as, ts, taskID, false, 0, emit)
}

// DecomposeGoalsWithProvider is the task-runtime variant used when a task has an
// ordered provider chain. It preserves the same tools and write behavior while
// letting the caller own provider selection/failover. maxTokens is the profile's
// per-reply output cap (0 = send none).
func DecomposeGoalsWithProvider(ctx context.Context, prov llm.Provider, dataDir, goalText, desc string, as *db.AssetStore, ts *db.ExplorationStore, taskID int64, nonStreaming bool, maxTokens int, emit func(db.Activity)) []GoalSpec {
	if prov == nil {
		return nil
	}
	// 目标拆解是一次性调用：不挂 transcript store，所以 agentcore 不会往 ctx 上挂
	// session id（它只在有 writer 时才挂，见 agentcore.Prompt）。而按 session-id 头
	// 做提示缓存/粘性路由的网关（opencode zen 缺 x-opencode-session 直接 400
	// MissingSessionID）读的就是 ctx 上这个值——不补就是「对话正常、拆解 400」。
	// 显式挂一个稳定 id：同一探索的拆解请求共享它（利于命中缓存），且命名与
	// planner/worker 不冲突，能被 llmrec.parseSession 正确归因。
	if ts != nil {
		ctx = transcript.WithSessionID(ctx, fmt.Sprintf("exp%d-goals", ts.ID()))
	}
	// worker="goals" tags the goal nodes' provenance; ts/taskID let set_goals link
	// each goal under the task root. This is the catalog's real set_goals tool, so a
	// web-edited description/schema on it applies here too.
	tsx := &ToolSet{as: as, ts: ts, taskID: taskID, worker: "goals"}
	// Description rides in the user message (same channel as the goal), NOT via the
	// {{.EngagementDescription}} template var — else a prompt that references the var
	// would inject the description twice. System prompt stays pure static instructions.
	sys := renderSystem("goals", goalsDefaultTmpl, GoalsVars{DataDir: dataDir, Now: nowStr()})
	// set_constraints 始终可用(不依赖 asset store):正文已含「先抽操作约束再拆目标」这步
	// (可在 agent 编辑页改措辞),这里只需接上工具。
	tools := []actool.CoreTool{tsx.setGoals(), tsx.setConstraints()}
	// Wire add_task_scope only when we have a real asset store + task to write to.
	// The scope-extraction tail is appended in lockstep so the prompt never asks for
	// a tool that isn't present.
	if as != nil && taskID > 0 {
		tools = append(tools, tsx.addTaskScope())
		sys += goalsScopeTail
	}
	sys += russianLanguageSpec
	userMsg := "Цель задачи: \n" + goalText
	if d := strings.TrimSpace(desc); d != "" {
		userMsg += "\n\nОписание задачи (область тестирования, количество flag, условия взаимодействия; не добавляй отсутствующие сведения):\n" + d
	}
	// Use captureRun so every LLM step is emitted as an activity record (visible in
	// the plan tab under the round-0 marker). Falls back gracefully when emit is nil.
	captureEmit := func(r db.Activity) {
		if emit != nil {
			r.Worker = "planner"
			emit(r)
		}
	}
	captureRun(ctx, agentcore.Options{
		Provider:               prov,
		SystemPrompt:           []string{sys},
		Tools:                  tools,
		PermissionMode:         acperm.ModeBypass,
		DisableBackgroundTasks: true,
		// 3 步(抽约束 → 登记范围 → 拆目标)各需一次工具调用,给足回合避免收尾前漏调 set_goals。
		MaxTurns:     8,
		NonStreaming: nonStreaming, // 该 profile 选非流式时走 Provider.Complete
		MaxTokens:    maxTokens,    // 0 = 不发上限,由服务端默认值决定
	}, userMsg, captureEmit)
	// set_goals persisted the goals directly; read them back so the caller sees what
	// was written (empty slice ⇒ the LLM produced nothing ⇒ caller falls back).
	if ts == nil {
		return nil
	}
	nodes, _ := ts.ListByKind(db.KindGoal, 10000)
	var out []GoalSpec
	for _, n := range nodes {
		var p struct {
			Text      string `json:"text"`
			VulnClass string `json:"vulnclass"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		if strings.TrimSpace(p.Text) != "" {
			out = append(out, GoalSpec{Text: p.Text, VulnClass: p.VulnClass})
		}
	}
	return out
}
