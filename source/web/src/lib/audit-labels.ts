import type { TaskAuditAttemptOutcome, TaskAuditObservationStance } from "@/lib/types";

export const auditOutcomeLabels: Record<TaskAuditAttemptOutcome, string> = {
  recorded: "Результат записан оператором",
  no_deviation: "Выполнена, отклонение не обнаружено",
  deviation_found: "Выполнена, обнаружено отклонение",
  execution_failed: "Не удалось выполнить",
  not_performed: "Ещё не проводилась",
};

export const auditStanceLabels: Record<TaskAuditObservationStance, string> = {
  supports: "Подтверждает",
  contradicts: "Противоречит",
  hypothesis: "Гипотеза для оценки",
};
