package agent

import (
	"context"
	"errors"
	"fmt"
)

// AbortCause names why an agent run's context was cancelled. Every cancellation
// site should attach one so the activity trace can report the real initiator.
type AbortCause struct {
	Code  string
	Short string
	Text  string
}

func (c *AbortCause) Error() string { return c.Text }

func cause(code, short, text string) *AbortCause {
	return &AbortCause{Code: code, Short: short, Text: text}
}

// Causef builds a cause that includes runtime-specific detail.
func Causef(code, short, format string, args ...any) *AbortCause {
	return &AbortCause{Code: code, Short: short, Text: fmt.Sprintf(format, args...)}
}

var (
	// Task-level execution context.
	AbortPausedByUser = cause("paused_by_user", "Пользователь приостановил задачу",
		"Пользователь приостановил задачу через POST /api/tasks/{id}/control, action=pause. Текущие запуски Planner/Worker отменены; выполнявшиеся направления возвращены в frontier (open) и будут повторно запущены после возобновления.")
	AbortPausedByOrchestrator = cause("paused_by_orchestrator", "Агент приостановил задачу",
		"Агент вызвал pause_task. Запуски Planner/Worker отменены; выполнявшиеся направления возвращены в frontier (open) для возобновления.")
	AbortTaskDeleted = cause("task_deleted", "Задача удалена",
		"Задача удалена через DELETE /api/tasks/{id}. Барьер удаления отменил запуски Planner, Worker и основного агента; они не будут возобновлены.")
	AbortPausedOnReload = cause("paused_on_reload", "Задача восстановлена с паузой",
		"При запуске сервер восстановил состояние приостановленной задачи из базы. Выполнение отменено; агенты не запускаются автоматически.")
	AbortGoalMet = cause("goal_met", "Планировщик подтвердил достижение цели",
		"Планировщик подтвердил достижение цели задачи, установил done и отменил оставшиеся запуски Worker. Направления отмечаются stopped; это не ошибка выполнения.")
	AbortSettleDrainTimeout = cause("settle_drain_timeout", "Истёк срок ожидания завершения",
		"Истёк срок задачи и 90 секунд ожидания завершения запущенных Worker. Выполнение отменено принудительно, направления отмечены exhausted; уже записанные факты и активы сохранены.")

	// Per-work context.
	AbortKilledByPlanner = cause("killed_by_planner", "Планировщик остановил выполнение",
		"Планировщик вызвал kill_work, обычно из-за отклонения от направления или потери его актуальности. Направление отмечено stopped и не будет повторно запущено автоматически.")
	AbortWorkPausedByUser = cause("work_paused_by_user", "Пользователь приостановил направление",
		"Пользователь приостановил выполняемое направление Worker. Текущий вызов инструмента отменён, направление переведено в paused; факты, уязвимости и история сохранены. При возобновлении выполнение начнётся заново.")
	AbortWorkCancelledByUser = cause("work_cancelled_by_user", "Пользователь удалил направление",
		"Пользователь удалил направление Worker. Вызов инструмента отменён; после остановки применяется выбранный способ удаления. Мягкое удаление сохраняет результаты, каскадное удаляет направление и исключительно зависимые от него записи.")
	AbortWorkFinished = cause("work_finished", "Исполнитель завершил работу",
		"Worker завершился нормально; движок освободил контекст запуска. Это не прерывание. Если причина отображается как прерывание, события отмены и завершения произошли одновременно.")
	AbortPausedRaceGuard = cause("paused_race_guard", "Запуск остановлен из-за паузы",
		"Движок отказался запускать Worker в приостановленной задаче, устраняя гонку между назначением направления и паузой. Назначенное направление возвращено в frontier.")

	// Main Agent and standalone conversation contexts.
	AbortChatStoppedByUser = cause("chat_stopped_by_user", "Пользователь остановил ответ",
		"Пользователь остановил текущий ответ основного или отдельного агента. Созданная история сохранена; можно отправить следующее сообщение.")
	AbortChatPausedWithTask = cause("chat_paused_with_task", "Чат остановлен вместе с задачей",
		"Приостановка задачи отменила текущий ответ основного агента. История сохранена; после возобновления сообщение не будет выполняться повторно автоматически.")
	AbortChatTurnFinished = cause("chat_turn_finished", "Ответ агента завершён",
		"Текущий ответ завершился нормально, контекст освобождён. Это не прерывание; сообщение о прерывании означает одновременное наступление отмены и завершения.")

	// Process-level and per-run hard backstop.
	AbortShutdown = cause("shutdown", "Сервер завершает работу",
		"Сервер получил SIGINT или SIGTERM при перезапуске, обновлении или остановке. Все агенты отменены; оставшиеся направления running при следующем запуске будут возвращены в open.")
	AbortRunHardTimeout = cause("run_hard_timeout", "Превышен предел времени запуска",
		"Превышен бюджет времени запуска вместе с дополнительным сроком завершения. Запрос модели или инструмент слишком долго не возвращал результат, поэтому штатное завершение оказалось невозможно.")
)

// AbortReason resolves the named cause attached to a cancelled run context.
func AbortReason(ctx context.Context) (code, short, text string, ok bool) {
	c := context.Cause(ctx)
	if c == nil {
		return "", "", "", false
	}
	var ac *AbortCause
	if errors.As(c, &ac) {
		return ac.Code, ac.Short, ac.Text, true
	}
	switch {
	case errors.Is(c, context.DeadlineExceeded):
		return "deadline_exceeded", "Истёк срок контекста",
			"Срок родительского контекста истёк без именованной причины WithTimeoutCause: " + c.Error(), true
	case errors.Is(c, context.Canceled):
		return "canceled_no_cause", "Контекст отменён без причины",
			"Родительский контекст отменён без именованной причины context.WithCancelCause; проверьте место отмены и регистрацию причины в agent/cancelcause.go", true
	default:
		return "other", firstLine(c.Error(), 80), c.Error(), true
	}
}
