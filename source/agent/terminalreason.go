package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/norma/harness"
)

// runTrace retains the latest tool call so an interrupted run can identify the
// operation that was still in flight.
type runTrace struct {
	startedAt time.Time
	id        string
	name      string
	input     string
	at        time.Time
	pending   bool
}

func (t *runTrace) start(id, name, input string) {
	t.id, t.name, t.input, t.at, t.pending = id, name, input, time.Now(), true
}

func (t *runTrace) done(id string) {
	if id == t.id {
		t.pending = false
	}
}

var reasonHint = map[harness.TerminalReason]string{
	harness.ReasonCompleted:         "Модель завершила цикл без итогового текста; результаты доступны в записях инструментов.",
	harness.ReasonMaxTurns:          "Достигнут предел шагов MaxTurns. SDK сохраняет результаты на этапе завершения, направление отмечается exhausted для дальнейшего планирования.",
	harness.ReasonTimeout:           "Достигнут предел времени MaxDuration. Текущие инструменты прерываются, затем сохраняются факты и активы; направление отмечается exhausted.",
	harness.ReasonModelError:        "Ошибка модели или API: сеть, авторизация, ограничение частоты, 5xx. Направление отмечено blocked. Проверьте get_worker_trace и назначьте повтор или другой подход.",
	harness.ReasonBlockingLimit:     "Контекст достиг жёсткого предела. Сузьте направление исследования.",
	harness.ReasonPromptTooLong:     "Запрос остался слишком длинным после исчерпания попыток сжатия контекста.",
	harness.ReasonImageError:        "Модель не поддерживает изображения в текущем запросе. Выберите модель со зрением или исключите изображения из результатов инструментов.",
	harness.ReasonStopHookPrevented: "Хук Stop заблокировал завершение цикла. Проверьте ограничения Guard задачи.",
	harness.ReasonHookStopped:       "Инструмент или хук остановил выполнение, например из-за выхода за область или запрета команды. Проверьте последний отказ tool_result.",
	harness.ReasonAbortedStreaming:  "Выполнение отменено во время генерации ответа модели.",
	harness.ReasonAbortedTools:      "Выполнение отменено во время вызова инструмента.",
}

// terminalText renders a terminal event with no final text into a compact summary
// and a Markdown detail block.
func terminalText(ctx context.Context, term *harness.Terminal, tr *runTrace) (string, string) {
	reason := term.Reason
	aborted := reason == harness.ReasonAbortedStreaming || reason == harness.ReasonAbortedTools
	// Prompt may return ctx.Err directly without a terminal event. Preserve the
	// cancellation cause instead of falling back to an empty/unknown terminal reason.
	if reason == "" && ctx.Err() != nil {
		aborted = true
	}

	var sum string
	if aborted {
		_, short, _, ok := AbortReason(ctx)
		if !ok {
			short = "Причина отмены не указана"
		}
		stage := "выполнение"
		switch reason {
		case harness.ReasonAbortedStreaming:
			stage = "генерация ответа"
		case harness.ReasonAbortedTools:
			stage = "выполнение инструмента"
		}
		sum = "Выполнение прервано: " + short + "; этап: " + stage + progressSuffix(term, tr) + "; завершение не выполнено"
	} else if reason == harness.ReasonMaxTurns || reason == harness.ReasonTimeout {
		sum = "Достигнут предел выполнения (" + string(reason) + "); результаты сохранены" + progressSuffix(term, tr) + "; итоговый текст отсутствует"
	} else {
		hint := terminalReasonHint(reason)
		sum = "Итоговый текст отсутствует; " + terminalReasonLabel(reason) + ": " + firstLine(hint, 80) + ""
	}

	var b strings.Builder
	b.WriteString(sum)
	b.WriteString("\n\n")
	displayReason := terminalReasonLabel(reason)
	fmt.Fprintf(&b, "- **Завершение**: `%s` — %s\n", displayReason, terminalReasonHint(reason))
	if aborted {
		code, _, why, ok := AbortReason(ctx)
		if ok {
			fmt.Fprintf(&b, "- **Причина** (`%s`): %s\n", code, why)
		} else {
			b.WriteString("- **Причина отмены**: не указана через context.WithCancelCause\n")
		}
	}
	if term.Err != nil {
		fmt.Fprintf(&b, "- **Исходная ошибка**: `%v`\n", term.Err)
	}
	if aborted && strings.TrimSpace(term.Text) != "" {
		b.WriteString("- **Ответ до прерывания**:\n\n")
		b.WriteString(term.Text)
		b.WriteString("\n\n")
	}
	if term.Turns > 0 {
		fmt.Fprintf(&b, "- **Выполнено раундов**: %d\n", term.Turns)
	}
	if !tr.startedAt.IsZero() {
		fmt.Fprintf(&b, "- **Время запуска**: %s\n", roundDur(time.Since(tr.startedAt)))
	}
	if u := term.Usage; u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens > 0 {
		fmt.Fprintf(&b, "- **Всего токенов**: ввод %d / вывод %d / чтение кэша %d / запись кэша %d\n",
			u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens)
	}
	if tr.name == "" {
		b.WriteString("- **Инструменты**: вызовов не было\n")
	} else if tr.pending {
		fmt.Fprintf(&b, "- **Инструмент при прерывании**: `%s` (выполнялся %s, **результат не получен**)\n\n  ```json\n  %s\n  ```\n",
			tr.name, roundDur(time.Since(tr.at)), firstLine(tr.input, 300))
	} else {
		fmt.Fprintf(&b, "- **Последний инструмент**: `%s` (результат получен)\n", tr.name)
	}
	return sum, b.String()
}

func terminalReasonLabel(reason harness.TerminalReason) string {
	if reason == "" {
		return "context_canceled"
	}
	return string(reason)
}

func terminalReasonHint(reason harness.TerminalReason) string {
	if hint := reasonHint[reason]; hint != "" {
		return hint
	}
	if reason == "" {
		return "Контекст отменён без события Terminal"
	}
	return "Неизвестная причина завершения; добавьте описание TerminalReason в reasonHint"
}

func progressSuffix(term *harness.Terminal, tr *runTrace) string {
	var parts []string
	if term.Turns > 0 {
		parts = append(parts, fmt.Sprintf("раундов: %d", term.Turns))
	}
	if !tr.startedAt.IsZero() {
		parts = append(parts, roundDur(time.Since(tr.startedAt)))
	}
	if len(parts) == 0 {
		return ""
	}
	return " · " + strings.Join(parts, " / ")
}

func roundDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return d.Round(100 * time.Millisecond).String()
	case d < time.Hour:
		return d.Round(time.Second).String()
	default:
		return d.Round(time.Minute).String()
	}
}
