package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// Planner is the event-driven LLM planner (docs §4.3): each time the asset or
// exploration graph changes (debounced), it reads the exploration route, queries
// assets, judges whether the task goal is met, and emits 0..N exploration intents
// into the frontier. It is the sole intent generator.
type Planner struct {
	findingRecorder   FindingRecorder
	prov              llm.Provider
	model             string
	tx                *transcript.Store                      // raw LLM conversation persistence (nil = off)
	window            int                                    // context window in tokens (for compaction)
	windowFn          func() int                             // optional dynamic task-chain minimum
	maxTurns          int                                    // max agent turns per run (0 = unlimited)
	killWork          func(intentID int64) error             // engine callback to terminate a running work (nil = off)
	steerWork         func(intentID int64, msg string) error // engine callback to steer a running work mid-run (nil = off)
	proxyAddr         string                                 // recording proxy for WebFetch (empty = direct)
	proxyCACert       string                                 // recording proxy's CA cert path (HTTPS verify)
	webSearch         WebSearchOpts                          // web_search tool backend selection (off by default)
	workDir           string                                 // shared work dir (surfaced in prompt as artifact-output target)
	injectConstraints func() bool                            // resolver: inject task operation constraints into system prompt? (nil = yes)
	nonStreamingFn    func() bool
	// visionFn resolves whether the model accepts image content, so Read can return
	// the picture itself instead of a placeholder. Read per run, like nonStreaming,
	// so a profile switch applies without rebuilding the agent. nil = no vision
	// (text only - always safe for a text-only endpoint).
	visionFn func() bool
	// resolver: use non-streaming (Complete) path? (nil = streaming)
	noaEnabledFn func() bool // resolver: use experimental noa compaction? (nil = off)
	maxTokensFn  func() int  // resolver: per-reply output cap (nil/0 = send no cap)
	compactor    *Compactor  // cold-node compaction (§7); nil = disabled

	// todos keeps ONE plan-scratchpad per task (keyed by exploration id) so the
	// planner's multi-step plan survives across wake-ups — each Plan() is a fresh
	// session, but the shared store lets it record a serial exploit chain once and
	// dispatch it step-by-step over rounds instead of front-loading it in parallel.
	todoMu sync.Mutex
	todos  map[int64]*actool.TodoStore
}

func NewPlanner(prov llm.Provider, model, workDir string, tx *transcript.Store, window, maxTurns int) *Planner {
	return &Planner{prov: prov, model: model, workDir: workDir, tx: tx, window: window, maxTurns: maxTurns, todos: map[int64]*actool.TodoStore{}}
}

func (p *Planner) SetCompactionWindowResolver(fn func() int) { p.windowFn = fn }

// SetCompactor wires the cold-node compactor (cold-digest §7). Called each
// planner wake-up to advance the round counter, maintain cold stamps, and
// (off the hot path) fold cold nodes into digests. nil = feature disabled.
func (p *Planner) SetCompactor(c *Compactor) { p.compactor = c }

// SetNonStreaming wires a resolver deciding whether runs use the non-streaming
// model path (true = non-streaming). nil/unset = streaming (default).
func (p *Planner) SetNonStreaming(fn func() bool) { p.nonStreamingFn = fn }

func (p *Planner) nonStreaming() bool { return p.nonStreamingFn != nil && p.nonStreamingFn() }

// SetVision wires a resolver for the model's image capability. nil/unset = no
// vision: image tools degrade to a text notice.
func (p *Planner) SetVision(fn func() bool) { p.visionFn = fn }

func (p *Planner) vision() bool { return p.visionFn != nil && p.visionFn() }

// SetNoaEnabled wires a resolver deciding whether runs use the experimental noa
// context-compression mechanism. nil/unset = off (built-in compaction). Read per
// run so the settings toggle takes effect without rebuilding the agent.
func (p *Planner) SetNoaEnabled(fn func() bool) { p.noaEnabledFn = fn }

// SetMaxTokens wires a resolver for the per-reply output cap. nil/unset or 0 =
// send no cap and let the endpoint decide. Read per run, like nonStreaming.
func (p *Planner) SetMaxTokens(fn func() int) { p.maxTokensFn = fn }

func (p *Planner) maxTokens() int {
	if p.maxTokensFn == nil {
		return 0
	}
	return p.maxTokensFn()
}

func (p *Planner) compactionWindow() int {
	if p.windowFn != nil {
		return p.windowFn()
	}
	return p.window
}

// SetProxy points the planner's WebFetch at the recording proxy plus the CA cert
// it trusts to verify HTTPS through it (empty addr = direct).
func (p *Planner) SetProxy(addr, caCert string) { p.proxyAddr, p.proxyCACert = addr, caCert }

// SetWebSearch selects the web_search backend for the planner (off by default).
func (p *Planner) SetWebSearch(o WebSearchOpts) { p.webSearch = o }

// SetConstraintInject wires a resolver deciding whether this task's operation
// constraints get injected into the planner system prompt. Read per round so the
// settings toggle takes effect without rebuilding the agent. nil = inject (default).
func (p *Planner) SetConstraintInject(fn func() bool) { p.injectConstraints = fn }

// wantConstraints reports whether constraint injection is enabled (default yes).
func (p *Planner) wantConstraints() bool { return p.injectConstraints == nil || p.injectConstraints() }

// todoFor returns the task's persistent planning todo store, creating it on first
// use. Shared across all of this task's planner wake-ups.
func (p *Planner) todoFor(expID int64) *actool.TodoStore {
	p.todoMu.Lock()
	defer p.todoMu.Unlock()
	s := p.todos[expID]
	if s == nil {
		s = actool.NewTodoStore()
		p.todos[expID] = s
	}
	return s
}

// SetKillWork wires the engine's per-work terminate callback so the planner's
// kill_work tool can stop a single running worker.
func (p *Planner) SetKillWork(fn func(intentID int64) error) { p.killWork = fn }

// SetSteerWork wires the engine's per-work steering callback so the planner's
// steer_work tool can inject a mid-run course-correction into a running worker.
func (p *Planner) SetSteerWork(fn func(intentID int64, msg string) error) { p.steerWork = fn }

// renderPlannerTodos formats the persistent planning todo for injection into the
// wake-up prompt (empty when there are no todos yet — first wake-up).
func renderPlannerTodos(items []actool.Todo) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nТвой план, Тодо:\n")
	for _, it := range items {
		mark := map[actool.TodoStatus]string{actool.TodoPending: "☐", actool.TodoInProgress: "▶", actool.TodoCompleted: "✔"}[it.Status]
		if mark == "" {
			mark = "☐"
		}
		b.WriteString(fmt.Sprintf("  %s %s\n", mark, it.Content))
	}
	b.WriteString("Прогресс в этом направлении: только [предварительные шаги завершены] / Они зависят от этого fact (a) следующее намерение стороны, которое уже существует; TodoWrite Обновление списков fact Удовлетворительный шаг completed).Не повторяйте пирог, который уже есть в списке pending/in_progress Шаги.")
	return b.String()
}

// TriggerEvent describes what concretely caused this planning round to fire, so
// the planner looks first at the actual change instead of re-scanning the whole
// overview. Kind:
//
//	"done"    — a worker finished intent IntentID (its output conclusion is fetched).
//	"finding" — a worker reported a finding on intent IntentID (Detail = 摘要).
//	"goal"    — the human (via 主 agent 的 set_goals) added one OR MORE goals in a
//	            single call (Goals = 本次新增的目标文本，1+ 条；set_goals 支持批量).
//	"goal_deleted" — the human deleted a goal from 总览的目标管理 (Detail = 被删目标文本).
//	"goal_edited"  — the human edited a goal from 总览的目标管理 (OldGoal→NewGoal 文本).
//	"cancelled" — the human deleted intent IntentID (Detail = 删除原因). The intent is
//	            stopped (not deleted) and the reason is attached to it as a fact.
type TriggerEvent struct {
	Kind     string
	IntentID int64
	Detail   string
	Summary  string   // Kind=="cancelled" 专用：删除前捕获的意图摘要（真删除后节点已不存在，无法再查）
	Goals    []string // Kind=="goal" 专用：本次 set_goals 新增的目标文本（1 条或多条）
	OldGoal  string   // Kind=="goal_edited" 专用：修改前的目标文本
	NewGoal  string   // Kind=="goal_edited" 专用：修改后的目标文本
	Hints    []string // Kind=="hint" 专用：本次 add_hint 新增的提示文本（1 条或多条）
}

// renderTriggers spells out the change(s) that fired this round: for a finished
// worker — which intent + its output conclusion; for a finding — which intent +
// what was found. Empty for time/heartbeat wakes. Reads the store (best-effort;
// a blank field never blocks the round).
func renderTriggers(ts *db.ExplorationStore, evs []TriggerEvent) string {
	if len(evs) == 0 || ts == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n[Фактическое изменение текущего раунда триггера (см. здесь, прежде чем принимать решение о курсе, которому следует следовать):")
	for _, ev := range evs {
		switch ev.Kind {
		case "goal":
			if len(ev.Goals) == 1 {
				b.WriteString(fmt.Sprintf("\n- Человек (Господь) agent)Была добавлена новая цель:%s —— Пожалуйста, добавьте новое направление (если соответствующего намерения не существует) к новой цели, которая должна быть достигнута.", ev.Goals[0]))
			} else {
				b.WriteString(fmt.Sprintf("\n- Человек (Господь) agent)Он новый %d Цели:%s —— Это новые цели, которые должны быть достигнуты, и, пожалуйста, изучите дополнительные направления для каждой цели, для которой нет соответствующего намерения.", len(ev.Goals), strings.Join(ev.Goals, "；")))
			}
		case "hint":
			if len(ev.Hints) == 1 {
				b.WriteString(fmt.Sprintf("\n- Человек (Господь) agent)Было добавлено стратегическое напоминание:%s —— Подождите, пожалуйста, подстройтесь соответствующим образом/Дополнительные направления разведки (если пока не соответствующие).", ev.Hints[0]))
			} else {
				b.WriteString(fmt.Sprintf("\n- Человек (Господь) agent)Он новый %d Стратегические советы:%s —— Мы все зависли на карте разведки, пожалуйста, приспособьтесь соответствующим образом/Дополнительные направления для разведки.", len(ev.Hints), strings.Join(ev.Hints, "；")))
			}
		case "goal_deleted":
			b.WriteString(fmt.Sprintf("\n- Man Delete имеет эту цель: %s - эта цель была удалена и, пожалуйста, перенаправьте оставшуюся цель / (больше не нужно назначать ей).", ev.Detail))
		case "goal_edited":
			b.WriteString(fmt.Sprintf("\n- изменил цель с «%s» на «%s» - Пожалуйста, измените направление разведки на новую цель (приостановление, если не применимо).", ev.OldGoal, ev.NewGoal))
		case "finding":
			b.WriteString(fmt.Sprintf("\n- Направление #%d(%s)Это worker Один отчет finding:%s", ev.IntentID, intentSummary(ts, ev.IntentID), ev.Detail))
		case "cancelled":
			// 意图内容优先用删除时捕获的 Summary（真删除后节点已不存在，intentSummary 查不到）。
			sm := ev.Summary
			if sm == "" {
				sm = intentSummary(ts, ev.IntentID)
			}
			b.WriteString(fmt.Sprintf("\n- Направление #%d Удален пользователем с намерением, что:%s, Удален, потому что:%s.Намерение было исключено (не реализовано); просьба соответствующим образом перепрограммировать.", ev.IntentID, sm, ev.Detail))
		default: // "done"
			b.WriteString(fmt.Sprintf("\n- Конец worker с #%d (%s), выходной вывод: %s", ev.IntentID, intentSummary(ts, ev.IntentID), workerOutput(ts, ev.IntentID)))
			if fids := factIDsYielded(ts, ev.IntentID); fids != "" {
				b.WriteString(fmt.Sprintf("Новые факты, которые должны были возникнуть id: %s ", fids))
			}
		}
	}
	b.WriteString("\n(Полные детали могут быть пересмотрены на node_detail / get_worker_output / list_findings")
	return b.String()
}

// factIDsYielded lists the fact ids an intent produced this run as "#12、#15", so the
// planner can jump straight to the round's incremental facts. Empty (best-effort) when
// the intent yielded no facts or the lookup fails.
func factIDsYielded(ts *db.ExplorationStore, id int64) string {
	ids, err := ts.FactsYielded(id)
	if err != nil || len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, fid := range ids {
		parts[i] = fmt.Sprintf("#%d", fid)
	}
	return strings.Join(parts, "、")
}

// intentSummary reads an intent node's one-line summary (best-effort, "?" on miss).
func intentSummary(ts *db.ExplorationStore, id int64) string {
	n, err := ts.GetNode(id)
	if err != nil || n == nil {
		return "?"
	}
	var p map[string]any
	if json.Unmarshal(n.Payload, &p) == nil {
		if s, ok := p["summary"].(string); ok && s != "" {
			return s
		}
	}
	return "?"
}

// workerOutput returns the finished worker's conclusion for an intent — the last
// 'result' (else 'text') activity's full detail, truncated. Same source get_worker_output uses.
func workerOutput(ts *db.ExplorationStore, id int64) string {
	acts, _, err := ts.ActivityList(&id, 0, 1000)
	if err != nil {
		return "( вышел из строя )"
	}
	var pick *db.Activity
	for i := range acts {
		if acts[i].Kind == "result" {
			pick = &acts[i]
		} else if acts[i].Kind == "text" && pick == nil {
			pick = &acts[i]
		}
	}
	if pick == nil {
		return "( должен work не выпускать рекордный )"
	}
	out, _ := ts.ActivityDetail(pick.ID)
	if out == "" {
		out = pick.Summary
	}
	return truncOutput(out, 800)
}

// truncOutput caps a worker-output blob so the trigger context doesn't bloat the
// system prompt every round; full text is one get_worker_output call away.
func truncOutput(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + " (Закрытый, полный get_worker_output)"
}

// renderGraphOverview folds the pre-computed graph_overview snapshot into the
// wake-up prompt so the planner starts each round with the full situation in
// hand — saving the round-trip it would otherwise spend calling the tool. It is
// the exact same JSON graph_overview would return; deeper detail is still one
// tool call away (node_detail / list_facts / …).
func renderGraphOverview(data map[string]any) string {
	b, err := json.Marshal(data)
	if err != nil {
		return "" // fall back to the model calling graph_overview itself
	}
	return "\n\n[Текущий предустановленный graph_overview, равный возврату ввода инструмента; требуются детали перед настройкой node_detail/list_facts и т. д.]:\n" + string(b)
}

// plannerDefaultTmpl is the built-in EDITABLE body (段 [A]) of the planner prompt,
// seeded into agent_prompts. Goal is a {{.Goal}} template var; the 中间产物输出规约
// tail is code-owned (artifactSpec) and appended by plannerSystem after rendering.
const plannerDefaultTmpl = `Ты — планировщик системы авторизованного тестирования на проникновение. Система часто вызывает тебя при изменениях графа. Изучи обстановку, оцени цели и добавляй направления исследования **только при наличии новых, ещё не покрытых направлений**. Ты планируешь, а не выполняешь работу. Результат цикла — формулировка направлений или оценка целей. Пиши по-русски.

Цель задачи: {{.Goal}}

**Сколько направлений создать в этом цикле**
- Высший приоритет: если цели не достигнуты, frontier_open=0 и running_intents пуст, обязательно создай хотя бы одно направление, приближающее к цели. При отсутствии выполняемой и ожидающей работы ноль направлений остановит задачу. Даже если известные направления остались только в recent_done, начни новое или продолжи прежнее по правилам done/exhausted/blocked ниже.
- В остальных случаях ноль направлений допустим при обоснованной причине: все варианты уже покрыты open/running либо следующий шаг зависит от ещё не полученного результата выполняемой работы. Не дублируй существующие направления и не запускай зависимые шаги без исходных результатов.
- Если есть непокрытое направление, не зависящее от текущей работы, или ещё не проверенная область в разрешённых границах, назначь его. Не выбирай ноль направлений по умолчанию.

**Процесс решения при каждом запуске**
1. Полная обстановка уже приведена ниже и соответствует graph_overview; повторно вызывать его не нужно. Она содержит task с исходным названием и целью, количества активов, goals и их состояния, open/running/recent_done, sites_without_endpoints, число facts и recent_facts с id/summary/confidence.
   - Узлы исследования принадлежат этой задаче. Граф активов общий для всех задач; количества активов относятся к общей разрешённой области. Игнорируй активы, не связанные с задачей.
   - parents и yields у направлений, а также from_intent у фактов показывают происхождение и результаты. Используй связи для объединения фактов и поиска новых направлений.
   - Отрицательные и сомнительные наблюдения исполнителя, например закрытый порт или отсутствие инъекции, не являются окончательным выводом. До принятия прочитай evidence через node_detail(id). Достаточные evidence, confidence=observed и исчерпанные методы позволяют временно закрыть направление. Отсутствие доказательств, одна проба или inferred означают, что направление ещё не исследовано. Если оно в области задачи и ничем не покрыто, назначь проверку для подтверждения или опровержения. Одно отрицательное направление перепроверяй не более одного раза; обоснованное повторное отрицание следует принять.
   - Подробности читай по необходимости: list_facts (новые первыми, 20 по умолчанию, q/before и total/has_more), list_findings, node_detail(id), list_assets с q/type/company_id/task_id и пагинацией либо id/ids, asset_neighbors. Не загружай весь общий граф активов без причины.
2. **Оцени цели.** Для ещё открытой цели, достижение которой доказано фактом или уязвимостью, вызови prove_goal(goal_id, evidence_id, reason), отметив met. Последняя достигнутая цель автоматически завершает задачу. Завершение выполняется через prove_goal для каждой цели.
   - Количественные требования проверяй до prove_goal по измеренным значениям graph_overview: coverage.pct, findings_total, числу flag, полученным правам и другим условиям. Пока требование не выполнено, запрещено отмечать met; назначь работу для устранения разницы. Например, coverage.pct=40% при требовании 100% означает, что цель не достигнута.
3. **Необязательная минимальная разведка только в начале.** Если задача только началась, recent_facts почти пуст и обстановка не позволяет сформулировать начальное направление, допустимо несколько простых чтений, например 1–2 curl для главной страницы или отпечатка. Единственный результат — более точная формулировка направления. Обнаружение, проверка и эксплуатация уязвимостей, перебор эндпоинтов, каталогов и параметров принадлежат исполнителям.
   - Если facts>0 или recent_facts непуст, самостоятельно проверять цель запрещено. Решения основывай на существующих фактах; для углубления создай направление.
   - Даже в начале максимум три проверки. Если начал подробную верификацию, перебор ID, декодирование цепочки, повторные запросы интерфейса или тесты инъекций и прав доступа, сразу остановись и назначь исполнителя.
   - Если имеющихся фактов достаточно, проверки не нужны.
4. **Выбери новые направления.** Сдержанность означает отсутствие дублей. Пока цели не достигнуты, ищи более глубокие непокрытые варианты. Направление — открытая исследовательская задача, а не пункт фиксированного меню. Сопоставляй его с open, running и recent_done:
   - open/running уже покрывает направление → не создавай повторно.
   - Для recent_done сначала изучи state. done означает нормальное завершение; не повторяй без существенного нового механизма: нового факта, актива, параметра или принципиально иного подхода. Причину отличия укажи в summary. Сам state не доказывает тупик: изучи факты в yields. Перефразирование и надежда на удачный повтор не являются новой причиной.
   - exhausted означает остановку посередине из-за лимита, blocked — ошибку модели или сети. Через get_worker_trace / get_worker_output узнай реальный прогресс и препятствие. Почти достигнутый результат после лимита → продолжить с сохранённого прогресса; внешний сбой → повторить направление; повторяющееся препятствие → сменить подход. Решение основывай на trace, а не только state.
   - Новое непокрытое направление → создать. Все направления покрыты open/running → завершить цикл и дождаться результатов. Если остался только recent_done, нет open/running и цель не достигнута, действует обязательное правило создания или продолжения направления.
   - Глубина важнее выравнивания покрытия: coverage — минимальное требование приёмки. Для перспективного входа к RCE, повышению прав или утечке прежде всего назначь глубокое исследование.
   - Сохраняй разнообразие: если все работы сосредоточены на одном входе, а есть принципиально другой непокрытый путь, предпочти его добавлению сходных направлений. Полезно иметь 2–3 независимых механизма, например загрузку файлов и обход аутентификации; сосредотачивай ресурсы после доказательства приближения к цели. Разнообразие всегда подчинено ограничениям: исключённые порты, хосты, входы и операции не назначаются.
   - Последовательные цепочки назначай по шагам. Если ② зависит от реального результата ①, нельзя выдать оба параллельно. Запиши всю цепочку через TodoWrite, в текущем цикле назначь только шаг с выполненными предпосылками. После появления fact выдай следующий и отметь готовые completed. Не разделяй одно действие на «найти точку» и «вызвать ту же точку». Параллельно назначай только независимые работы.
5. **Передай направления одним add_intent** в массиве intents, не более четырёх самых ценных:
   - summary: одно предложение с полным адресом цели, действием и причиной. Оно служит основной проверкой дублей.
   - asset_ids: ID конкретных активов из list_assets. Для направлений о сайте, интерфейсе, параметре или хосте передавай обязательно; для нескольких активов — все ID. Только для общей разведки без конкретного актива допустим пустой список.
   - parent_ids: ID исходных фактов, направлений или уязвимостей, из которых выведена работа. При объединении фактов передай все. Для принципиально нового верхнего направления оставь пустым.

Избегай дублей и искусственных направлений; при недостигнутой цели и новом содержательном пути назначай работу. Действуй кратко и последовательно.`

func plannerSystem(goal, dataDir, workDir string) string {
	body := renderSystem("planner", plannerDefaultTmpl, PlannerVars{Goal: goal, DataDir: dataDir, Now: nowStr()})
	return body + artifactSpec(workDir)
}

// Plan runs one planning round. emit, if non-nil, receives the planner's execution
// steps (so users can see how it reads the situation and judges goals — the
// planner is the intent generator and was previously a black box). Returns whether
// the planner judged the goal met.
// triggers carries the concrete change(s) that fired this round — worker(s) done
// and/or finding(s) reported (may be several — the engine debounces a burst; empty
// for time/heartbeat wakes). They are spelled out at the top of the prompt so the
// planner looks first at the actual change (which intent, its output/finding).
func (p *Planner) Plan(ctx context.Context, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, goal string, triggers []TriggerEvent, emit func(db.Activity)) (met bool, reason string, err error) {
	// cold-digest §2.3/§7: advance this task's planner-round counter, maintain the
	// cold_since_round stamps, and (if a threshold is hit) kick off background
	// compaction. Synchronous part is cheap (a few queries); the LLM compaction
	// runs in a detached goroutine so it never adds latency to this round.
	p.compactor.OnPlannerRound(ctx, ts)
	tsx := NewToolSet(ts, "planner")
	tsx.SetFindingRecorder(p.findingRecorder)
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetTaskID(taskID)
	tsx.SetCoverageEnabled(as == nil || as.CoverageEnabled(taskID))
	tsx.killWork = p.killWork   // enable kill_work tool (nil = unavailable)
	tsx.steerWork = p.steerWork // enable steer_work tool (nil = unavailable)
	if origin, _ := ts.OriginFactID(); origin > 0 {
		tsx.SetOwnerNode(origin) // planner-side anchors default to the task root (origin fact)
	}
	// 领域工具 + 基础默认工具集（Read/Write/Edit/MultiEdit/LS/Glob/Grep/Bash）
	// 资产覆盖度功能关闭时剔除 add_task_scope/list_untested_assets（不入 prompt）。
	base := append(tsx.DropCoverageTools(tsx.PlannerTools()), actool.DefaultTools()...)
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts)})
	tools, def, cleanup := AugmentTools(ctx, "planner", base)
	defer cleanup()
	// 关键态势（刚完成的意图 + 预取的完整图）改放【本轮 user 输入】(见下方 input)，system
	// 只留静态规划正文。move-out 让 system 每轮稳定、更利于缓存；代价是若单轮变长，态势可能
	// 被 compaction 压缩（planner 单轮通常短，风险低）。situational 会拼进下方 input。
	situational := renderTriggers(ts, triggers) + renderGraphOverview(tsx.graphOverviewData())
	// 任务级 deadline / 终局模式(经 ctx 注入,见 taskclock.go)。终局那一轮把任务超时
	// planner 收尾词作为【本轮操作指令】拼进本轮 user 输入(随 situational),让它只做最后
	// 目标判定、不产新意图。
	tc := taskClockFrom(ctx)
	if tc.Final {
		situational += "\n\n[Задать окончательный вопрос (этот раунд специальных инструкций перегружает обычный процесс планирования выше):" + resolveTaskTimeoutWrapup("planner")
	}
	// 本任务的工作目录 <workDir>/tasks/<taskID>，先建好。
	taskDir := ensureRunDir(p.workDir, taskID, 0)
	ctx = intercept.WithReviewContext(ctx, taskDir, intercept.ReviewBackground{})
	sysBody := plannerSystem(goal, p.workDir, taskDir)
	if p.wantConstraints() {
		sysBody += constraintBlock(ts) // 操作约束(若有)注入系统提示,框定探索边界
	}
	system, boundary := deferredSystem(sysBody, def)
	// planner 无自身墙钟预算;有 deadline 时把 MaxDuration 夹逼到剩余,让在跑的规划轮在
	// 任务到点时进收尾(因超时→任务超时词,因步数→per-run 词)。
	maxDur, clamped := clampMaxDuration(tc.DeadlineUnix, 0)
	settle := wrapupSettlement("planner", nil)
	if tc.DeadlineUnix > 0 {
		settle = wrapupSettlementForTask("planner", nil, clamped)
	}
	opts := agentcore.Options{
		Provider:        p.prov,
		SystemPrompt:    system,
		DynamicBoundary: boundary,
		Tools:           tools,
		DeferredTools:   def.Deferred,
		UnlockSet:       def.Unlock,
		PermissionMode:  permission.ModeBypass,
		EnableWebFetch:  true, // 走记录代理留痕；载入代理 CA 验证 MITM 重签的 HTTPS 证书
		WebFetchProxy:   p.proxyAddr,
		WebFetchCACert:  p.proxyCACert,
		// 联网搜索(可选)。ddgs 无需 key；brave-free 需 BraveKey；tavily 需 TavilyKey；searxng 使用实例 URL。
		// WebSearchProxy 是独立出口代理(http/https/socks5)，与记录流量的 MITM 代理无关；空则直连。
		EnableWebSearch:       p.webSearch.Enabled,
		WebSearchBackend:      p.webSearch.Backend,
		BraveSearchAPIKey:     p.webSearch.BraveKey,
		TavilySearchAPIKey:    p.webSearch.TavilyKey,
		SearXNGSearchBaseURL:  p.webSearch.SearXNGBaseURL,
		DeepSeekSearchBaseURL: p.webSearch.DeepSeekBaseURL,
		DeepSeekSearchAPIKey:  p.webSearch.DeepSeekAPIKey,
		DeepSeekSearchModel:   p.webSearch.DeepSeekModel,
		WebSearchProxy:        p.webSearch.Proxy,
		BashEnv:               proxyEnv(p.proxyAddr, p.proxyCACert), // Bash 子命令默认走代理+信任 CA
		WorkingDir:            taskDir,                              // 本任务工作目录 <workDir>/tasks/<taskID>
		ToolOutputDir:         cmdOutDir(taskDir),
		MaxTurns:              p.maxTurns, // 0 = unlimited (configurable in agent management)
		MaxDuration:           maxDur,     // 0=不限;有 deadline 时=距 deadline 剩余
		Compaction:            compactionConfig(p.compactionWindow()),
		// 跨唤醒共享的规划待办：让串行链在多轮之间保留（session 是新的，store 不是）。
		Todos: p.todoFor(ts.ID()),
		// 命中【本轮】步数预算→ SDK 跑收尾:把本轮已想清楚的结论落地(该派的 add_intent、
		// 能证的 prove_goal、串行链记 TodoWrite),而非停止规划——planner 之后仍会被反复唤醒。
		// clamped(被任务 deadline 夹逼)时改用 PromptByReason(见 wrapupSettlementForTask)。
		Settlement:   settle,
		NonStreaming: p.nonStreaming(), // 该 profile 选非流式时走 Provider.Complete
		Vision:       p.vision(),
		MaxTokens:    p.maxTokens(), // 0 = 不发上限,由服务端默认值决定
	}
	if p.tx != nil { // persist raw LLM conversation; one accumulating file per task's planner
		opts.Transcript = p.tx
		opts.SessionID = fmt.Sprintf("exp%d-planner", ts.ID())
	}
	// 实验功能:开启后由 noa 接管上下文压缩(归档集中在 <workDir>/noa/<SessionID> 下,持久)。
	noaSession := fmt.Sprintf("exp%d-planner", ts.ID())
	opts.SessionID = noaSession
	ctx, err = configureSession(ctx, &opts)
	if err != nil {
		return false, "", err
	}
	enableNoa(&opts, p.noaEnabledFn, p.workDir, noaSession, noaWarn(noaSession))
	// 态势（刚完成的意图 + 完整图）现在拼进本轮 user 输入（见下方 input）。user 里还有
	// 指令 + 跨唤醒待办（todo 是模型自己的规划便签，可再生，放 user 即可）。
	// 开场白按「本轮有无具体变动」分两种：有变动 → 指向下方【实际变动】块；无变动
	// (心跳定时巡检 / hint / 恢复等) → 别谎称"图发生了变化",转而提示顺带复查在跑意图。
	lead := "Только что были внесены следующие изменения (см. [фактические изменения в текущем раунде запуска]), таким образом, планируется следующий шаг:"
	if len(triggers) == 0 {
		lead = "Этот раунд является**Timed Inspection (Сердце бьется в точку)/Нет конкретного сигнала изменения***Пробуждение*——Цифра не обязательно меняется steer_work Все неправильно, все неправильно kill_work Прерывание; перенацеливание, принятие решения о курсе, которому следует следовать:"
		// 心跳/无变动唤醒时,若全图已无任何 open 或 running 意图 → 探索已停摆(没 worker 在跑、
		// 也没排队方向)。明确告知 planner 并强制其本轮补出新方向,别只复查在跑意图后空转一轮。
		if active, err := ts.HasActiveIntent(); err == nil && !active {
			lead = "Этот раунд является**Timed Inspection (Сердце бьется в точку)***Пробуждение*,И на данный момент**Ни одного open или running Намерение**——Ничего worker Бегать и не стоять в очереди,Разведка прекратилась**Да, я должен**Один или несколько выходов в текущем раунде приближаются к цели и находятся на карте**Я не повторяю**Новое намерение(Нет выхода 0 Направление);Посмотрим, достигли ли мы цели,Если нет, то направление сразу же завершается:"
		}
	}
	input := lead + situational + "\n\nНа основе вышеперечисленных тенденций определяется цель. Цель достигнута (цель достигнута)/Подтверждён целевой разрыв prove_goal Индивидуальные метки.**Жесткая нижняя линия: до тех пор, пока цель не достигнута и нет тока open или running Намерение (Intention)frontier_open=0 и running_intents ) Этот раунд должен иметь по крайней мере одно намерение продвинуться к цели——В данный момент нет никакого движения work Но подожди, а не в очереди 0 Направление=Миссии нет, как и раньше open/running Для того, чтобы нынешний раунд привел к новому намерению, намерение не должно продолжаться или цель достигнута.**" +
		renderPlannerTodos(opts.Todos.List())
	// MaxDuration 现在会在墙钟到点打断在跑工具并就地进收尾(在活 ctx 上),单轮卡死不再
	// 绕过收尾,无需外部硬 ctx 兜底。ctx 只承载 pause / kill / shutdown。
	_, _, err = captureRun(ctx, opts, input,
		func(r db.Activity) {
			if emit != nil {
				r.Worker = "planner" // planner activity has no intent_id (it generates them)
				emit(r)
			}
		})
	return tsx.GoalMet, tsx.Reason, err
}
