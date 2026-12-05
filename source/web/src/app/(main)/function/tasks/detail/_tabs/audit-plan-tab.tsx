"use client";

import * as React from "react";
import { AuditEvidenceLink } from "@/components/audit-evidence-link";

import {
  ArrowRightIcon,
  CheckCircle2Icon,
  ClipboardCheckIcon,
  FileTextIcon,
  HistoryIcon,
  PencilIcon,
  PlusIcon,
  RotateCcwIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type {
  TaskAudit,
  TaskAuditCheck,
  TaskAuditCheckInput,
  TaskAuditCheckStatus,
  TaskAuditEvent,
  TaskAuditEvidenceKind,
  TaskAuditEvidenceRef,
  TaskAuditPhase,
  TaskAuditResponse,
} from "@/lib/types";

const PHASES: { value: TaskAuditPhase; label: string; description: string }[] = [
  { value: "planning", label: "Планирование", description: "Выбор проверок и ожидаемых результатов" },
  { value: "evidence_collection", label: "Сбор доказательств", description: "Фактические результаты и ссылки" },
  { value: "review", label: "Проверка выводов", description: "Пробелы и завершение аудита" },
];

const STATUS_META: Record<
  TaskAuditCheckStatus,
  { label: string; variant: "default" | "secondary" | "destructive" | "outline" }
> = {
  pending: { label: "Ожидает", variant: "outline" },
  in_progress: { label: "В работе", variant: "secondary" },
  completed: { label: "Завершена", variant: "default" },
  not_applicable: { label: "Неприменима", variant: "secondary" },
  blocked: { label: "Заблокирована", variant: "destructive" },
};

const EVIDENCE_KINDS: { value: TaskAuditEvidenceKind; label: string }[] = [
  { value: "url", label: "HTTP(S)-ссылка" },
  { value: "finding", label: "ID уязвимости" },
  { value: "node", label: "ID узла исследования" },
  { value: "traffic", label: "ID записи трафика" },
  { value: "file", label: "Файл / путь" },
];

const ACTION_LABELS: Record<string, string> = {
  check_created: "Добавлена проверка",
  check_updated: "Проверка изменена",
  check_deleted: "Проверка удалена",
  result_selected: "Результат учтён в плане",
  report_snapshot: "Сохранён отчёт",
  check_reopened: "Проверка повторно открыта",
  phase_changed: "Изменена фаза аудита",
  gap_accepted: "Принят пробел",
  audit_completed: "Аудит завершён",
};

type DraftEvidenceRef = TaskAuditEvidenceRef & { draftKey: string };

let nextEvidenceDraftKey = 0;
function draftEvidenceRef(ref?: TaskAuditEvidenceRef): DraftEvidenceRef {
  nextEvidenceDraftKey += 1;
  return {
    kind: ref?.kind ?? "url",
    ref: ref?.ref ?? "",
    label: ref?.label ?? "",
    draftKey: `evidence-${nextEvidenceDraftKey}`,
  };
}

type CheckDraft = {
  title: string;
  wstg_id: string;
  expected_result: string;
  actual_result: string;
  status: TaskAuditCheckStatus;
  status_reason: string;
  evidence_refs: DraftEvidenceRef[];
};

function draftFromCheck(check?: TaskAuditCheck): CheckDraft {
  return {
    title: check?.title ?? "",
    wstg_id: check?.wstg_id ?? "",
    expected_result: check?.expected_result ?? "",
    actual_result: check?.actual_result ?? "",
    status: check?.status ?? "pending",
    status_reason: check?.status_reason ?? "",
    evidence_refs: check?.evidence_refs?.map((ref) => draftEvidenceRef(ref)) ?? [],
  };
}

function formatDate(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString("ru-RU");
}

function EvidenceList({ taskId, refs }: { taskId: string; refs: TaskAuditEvidenceRef[] }) {
  return (
    <ul className="flex flex-col gap-1">
      {refs.map((ref) => (
        <li key={JSON.stringify(ref)}>
          <AuditEvidenceLink taskId={taskId} evidence={ref} />
        </li>
      ))}
    </ul>
  );
}

function CheckEditor({
  taskId,
  phase,
  check,
  open,
  onOpenChange,
  onSaved,
}: {
  taskId: string;
  phase: TaskAuditPhase;
  check?: TaskAuditCheck;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: () => void | Promise<void>;
}) {
  const [draft, setDraft] = React.useState<CheckDraft>(() => draftFromCheck(check));
  const [saving, setSaving] = React.useState(false);
  const planning = phase === "planning";

  React.useEffect(() => {
    if (open) setDraft(draftFromCheck(check));
  }, [check, open]);

  const update = <K extends keyof CheckDraft>(key: K, value: CheckDraft[K]) =>
    setDraft((current) => ({ ...current, [key]: value }));

  const save = async () => {
    if (!draft.title.trim()) {
      toast.error("Введите название проверки");
      return;
    }
    if (draft.status === "completed" && !draft.actual_result.trim()) {
      toast.error("Для завершённой проверки укажите фактический результат");
      return;
    }
    if (["not_applicable", "blocked"].includes(draft.status) && !draft.status_reason.trim()) {
      toast.error("Укажите причину неприменимости или блокировки");
      return;
    }
    const evidenceRefs = draft.evidence_refs
      .filter((ref) => ref.ref.trim())
      .map(({ kind, ref, label }) => ({ kind, ref, label }));
    const input: TaskAuditCheckInput = planning
      ? { ...draft, evidence_refs: evidenceRefs }
      : {
          actual_result: draft.actual_result,
          status: draft.status,
          status_reason: draft.status_reason,
          evidence_refs: evidenceRefs,
        };
    setSaving(true);
    try {
      if (check) await api.updateTaskAuditCheck(taskId, check.id, input);
      else await api.createTaskAuditCheck(taskId, { ...input, title: draft.title });
      toast.success(check ? "Проверка сохранена" : "Проверка добавлена");
      onOpenChange(false);
      await onSaved();
    } catch (error) {
      toast.error((error as Error).message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !saving && onOpenChange(next)}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{check ? "Изменить проверку" : "Добавить проверку"}</DialogTitle>
          <DialogDescription>
            {planning
              ? "Опишите ожидаемый результат. Идентификатор WSTG необязателен."
              : "Зафиксируйте фактический результат, статус и ссылки на доказательства."}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-4">
          <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_12rem]">
            <div className="grid gap-2">
              <Label htmlFor="audit-check-title">Название проверки</Label>
              <Input
                id="audit-check-title"
                value={draft.title}
                disabled={!planning || saving}
                onChange={(event) => update("title", event.target.value)}
                placeholder="Например, проверка контроля доступа"
              />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="audit-check-wstg">Идентификатор WSTG</Label>
              <Input
                id="audit-check-wstg"
                value={draft.wstg_id}
                disabled={!planning || saving}
                onChange={(event) => update("wstg_id", event.target.value)}
                placeholder="WSTG-ATHZ-01"
              />
            </div>
          </div>
          <div className="grid gap-2">
            <Label htmlFor="audit-check-expected">Ожидаемый результат</Label>
            <Textarea
              id="audit-check-expected"
              rows={3}
              value={draft.expected_result}
              disabled={!planning || saving}
              onChange={(event) => update("expected_result", event.target.value)}
              placeholder="Что должно быть установлено проверкой"
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_14rem]">
            <div className="grid gap-2">
              <Label htmlFor="audit-check-actual">Фактический результат</Label>
              <Textarea
                id="audit-check-actual"
                rows={5}
                value={draft.actual_result}
                disabled={saving}
                onChange={(event) => update("actual_result", event.target.value)}
                placeholder="Наблюдения, вывод и условия воспроизведения"
              />
            </div>
            <div className="grid content-start gap-2">
              <Label>Статус</Label>
              <Select
                value={draft.status}
                disabled={saving}
                onValueChange={(value) => update("status", value as TaskAuditCheckStatus)}
              >
                <SelectTrigger className="w-full" aria-label="Статус проверки">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {Object.entries(STATUS_META).map(([value, meta]) => (
                    <SelectItem key={value} value={value}>
                      {meta.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          {["not_applicable", "blocked"].includes(draft.status) && (
            <div className="grid gap-2">
              <Label htmlFor="audit-check-reason">
                {draft.status === "blocked" ? "Причина блокировки" : "Почему проверка неприменима"}
              </Label>
              <Textarea
                id="audit-check-reason"
                rows={3}
                value={draft.status_reason}
                disabled={saving}
                onChange={(event) => update("status_reason", event.target.value)}
              />
            </div>
          )}
          <div className="grid gap-3">
            <div className="flex items-center justify-between gap-2">
              <Label>Ссылки на доказательства</Label>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={saving}
                onClick={() => update("evidence_refs", [...draft.evidence_refs, draftEvidenceRef()])}
              >
                <PlusIcon /> Добавить ссылку
              </Button>
            </div>
            {draft.evidence_refs.length === 0 && (
              <p className="rounded-md border border-dashed p-3 text-muted-foreground text-sm">
                Можно связать URL, уязвимость, узел исследования, запись трафика или файл.
              </p>
            )}
            {draft.evidence_refs.map((ref, index) => (
              <div
                key={ref.draftKey}
                className="grid items-end gap-2 rounded-md border p-3 sm:grid-cols-[10rem_minmax(0,1fr)_minmax(0,1fr)_auto]"
              >
                <div className="grid gap-1.5">
                  <Label className="text-xs">Тип</Label>
                  <Select
                    value={ref.kind}
                    disabled={saving}
                    onValueChange={(value) =>
                      update(
                        "evidence_refs",
                        draft.evidence_refs.map((item, itemIndex) =>
                          itemIndex === index ? { ...item, kind: value as TaskAuditEvidenceKind } : item,
                        ),
                      )
                    }
                  >
                    <SelectTrigger className="w-full" size="sm" aria-label={`Тип доказательства ${index + 1}`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {EVIDENCE_KINDS.map((kind) => (
                        <SelectItem key={kind.value} value={kind.value}>
                          {kind.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="grid gap-1.5">
                  <Label className="text-xs">Ссылка, ID или путь</Label>
                  <Input
                    value={ref.ref}
                    disabled={saving}
                    onChange={(event) =>
                      update(
                        "evidence_refs",
                        draft.evidence_refs.map((item, itemIndex) =>
                          itemIndex === index ? { ...item, ref: event.target.value } : item,
                        ),
                      )
                    }
                  />
                </div>
                <div className="grid gap-1.5">
                  <Label className="text-xs">Подпись</Label>
                  <Input
                    value={ref.label ?? ""}
                    disabled={saving}
                    onChange={(event) =>
                      update(
                        "evidence_refs",
                        draft.evidence_refs.map((item, itemIndex) =>
                          itemIndex === index ? { ...item, label: event.target.value } : item,
                        ),
                      )
                    }
                  />
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={`Удалить доказательство ${index + 1}`}
                  disabled={saving}
                  onClick={() =>
                    update(
                      "evidence_refs",
                      draft.evidence_refs.filter((_, itemIndex) => itemIndex !== index),
                    )
                  }
                >
                  <XIcon />
                </Button>
              </div>
            ))}
          </div>
        </div>
        <DialogFooter>
          <Button type="button" variant="outline" disabled={saving} onClick={() => onOpenChange(false)}>
            Отмена
          </Button>
          <Button type="button" disabled={saving} onClick={() => void save()}>
            {saving && <Spinner />} Сохранить
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReasonDialog({
  taskId,
  action,
  onOpenChange,
  onSaved,
}: {
  taskId: string;
  action: { kind: "reopen" | "gap"; check: TaskAuditCheck } | null;
  onOpenChange: (action: { kind: "reopen" | "gap"; check: TaskAuditCheck } | null) => void;
  onSaved: () => void | Promise<void>;
}) {
  const [reason, setReason] = React.useState("");
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    if (action) setReason("");
  }, [action]);
  if (!action) return null;
  const reopen = action.kind === "reopen";

  const submit = async () => {
    if (!reason.trim()) {
      toast.error("Укажите причину");
      return;
    }
    setSaving(true);
    try {
      if (reopen) await api.reopenTaskAuditCheck(taskId, action.check.id, reason);
      else await api.acceptTaskAuditGap(taskId, action.check.id, reason);
      toast.success(reopen ? "Проверка повторно открыта" : "Решение о принятии пробела сохранено");
      onOpenChange(null);
      await onSaved();
    } catch (error) {
      toast.error((error as Error).message);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open onOpenChange={(next) => !next && !saving && onOpenChange(null)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{reopen ? "Повторно открыть проверку" : "Принять пробел"}</DialogTitle>
          <DialogDescription>
            {reopen
              ? `Текущий результат и ссылки будут сняты с проверки «${action.check.title}», а прежнее состояние останется в истории.`
              : `Объясните, почему отсутствие результата по проверке «${action.check.title}» допустимо для завершения аудита.`}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-2">
          <Label htmlFor="audit-action-reason">{reopen ? "Причина повторного открытия" : "Решение оператора"}</Label>
          <Textarea
            id="audit-action-reason"
            rows={4}
            value={reason}
            disabled={saving}
            onChange={(event) => setReason(event.target.value)}
          />
        </div>
        <DialogFooter>
          <Button variant="outline" disabled={saving} onClick={() => onOpenChange(null)}>
            Отмена
          </Button>
          <Button disabled={saving} onClick={() => void submit()}>
            {saving && <Spinner />} {reopen ? "Открыть повторно" : "Принять пробел"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function CheckCard({
  taskId,
  audit,
  check,
  onEdit,
  onReason,
  onChanged,
}: {
  taskId: string;
  audit: TaskAudit;
  check: TaskAuditCheck;
  onEdit: () => void;
  onReason: (action: { kind: "reopen" | "gap"; check: TaskAuditCheck }) => void;
  onChanged: () => void | Promise<void>;
}) {
  const [deleting, setDeleting] = React.useState(false);
  const planning = audit.phase === "planning" && !audit.completed_at;
  const review = audit.phase === "review";
  const locked = check.status === "completed" || check.status === "not_applicable" || !!check.gap_accepted_at;
  const canEdit = !audit.completed_at && !review && !locked;
  const canReopen = review || check.status !== "pending" || !!check.actual_result || !!audit.completed_at;
  const canAcceptGap =
    review &&
    !audit.completed_at &&
    check.status !== "not_applicable" &&
    check.status !== "completed" &&
    !check.gap_accepted_at;

  const remove = async () => {
    setDeleting(true);
    try {
      await api.deleteTaskAuditCheck(taskId, check.id);
      toast.success("Проверка удалена из плана");
      await onChanged();
    } catch (error) {
      toast.error((error as Error).message);
    } finally {
      setDeleting(false);
    }
  };

  return (
    <Card>
      <CardHeader className="gap-3">
        <div className="flex min-w-0 flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <div className="mb-1 flex flex-wrap items-center gap-2">
              {check.wstg_id && <Badge variant="outline">{check.wstg_id}</Badge>}
              <Badge variant={STATUS_META[check.status]?.variant ?? "outline"}>
                {STATUS_META[check.status]?.label ?? check.status}
              </Badge>
            </div>
            <CardTitle className="break-words text-base">{check.title}</CardTitle>
          </div>
          <div className="flex flex-wrap gap-2">
            {canEdit && (
              <Button variant="outline" size="sm" onClick={onEdit}>
                <PencilIcon /> Изменить
              </Button>
            )}
            {canAcceptGap && (
              <Button variant="outline" size="sm" onClick={() => onReason({ kind: "gap", check })}>
                <CheckCircle2Icon /> Принять пробел
              </Button>
            )}
            {canReopen && (
              <Button variant="outline" size="sm" onClick={() => onReason({ kind: "reopen", check })}>
                <RotateCcwIcon /> Открыть повторно
              </Button>
            )}
            {planning && !check.selected_result_id && (
              <AlertDialog>
                <AlertDialogTrigger asChild>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`Удалить проверку ${check.title}`}
                    disabled={deleting}
                  >
                    {deleting ? <Spinner /> : <Trash2Icon />}
                  </Button>
                </AlertDialogTrigger>
                <AlertDialogContent>
                  <AlertDialogHeader>
                    <AlertDialogTitle>Удалить проверку из плана?</AlertDialogTitle>
                    <AlertDialogDescription>
                      Запись об удалении и последнее состояние проверки сохранятся в истории.
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>Отмена</AlertDialogCancel>
                    <AlertDialogAction onClick={() => void remove()}>Удалить</AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            )}
          </div>
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="grid gap-4 md:grid-cols-2">
          <div className="grid content-start gap-1.5">
            <p className="font-medium text-muted-foreground text-xs uppercase">Ожидаемый результат</p>
            <p className="whitespace-pre-wrap break-words text-sm">{check.expected_result || "Не указан"}</p>
          </div>
          <div className="grid content-start gap-1.5">
            <p className="font-medium text-muted-foreground text-xs uppercase">Фактический результат</p>
            <p className="whitespace-pre-wrap break-words text-sm">
              {check.actual_result || "Результат ещё не приложен"}
            </p>
          </div>
        </div>
        {check.status === "blocked" && (
          <Alert className="border-amber-500/50 bg-amber-500/5">
            <AlertTitle>Причина блокировки</AlertTitle>
            <AlertDescription>{check.status_reason}</AlertDescription>
          </Alert>
        )}
        {check.status === "not_applicable" && (
          <Alert>
            <AlertTitle>Проверка признана неприменимой</AlertTitle>
            <AlertDescription>{check.status_reason}</AlertDescription>
          </Alert>
        )}
        {check.gap_accepted_at && (
          <Alert>
            <CheckCircle2Icon />
            <AlertTitle>Пробел принят оператором</AlertTitle>
            <AlertDescription>
              {check.gap_reason}
              <span className="mt-1 block text-muted-foreground text-xs">{formatDate(check.gap_accepted_at)}</span>
            </AlertDescription>
          </Alert>
        )}
        <div className="grid gap-2">
          <p className="font-medium text-muted-foreground text-xs uppercase">Доказательства</p>
          {check.selected_result_id && (
            <a
              className="text-sm text-primary underline"
              href={`/function/tasks/detail?id=${taskId}&tab=graph&trace_result=${check.selected_result_id}`}
            >
              Открыть доказательства результата #{check.selected_result_id}
            </a>
          )}
          <EvidenceList taskId={taskId} refs={check.evidence_refs} />
          {!check.selected_result_id && !check.evidence_refs.length && (
            <span className="text-muted-foreground text-sm">Доказательства пока не добавлены.</span>
          )}
        </div>
      </CardContent>
    </Card>
  );
}

function eventCheckTitle(event: TaskAuditEvent) {
  const afterTitle = event.after?.title;
  const beforeTitle = event.before?.title;
  if (typeof afterTitle === "string") return afterTitle;
  if (typeof beforeTitle === "string") return beforeTitle;
  return event.check_id ? `Проверка #${event.check_id}` : "";
}

export function AuditPlanTab({ taskId, onOpenReport }: { taskId: string; onOpenReport: () => void }) {
  const [data, setData] = React.useState<TaskAuditResponse | null>(null);
  const [error, setError] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [editor, setEditor] = React.useState<{ open: boolean; check?: TaskAuditCheck }>({ open: false });
  const [reasonAction, setReasonAction] = React.useState<{ kind: "reopen" | "gap"; check: TaskAuditCheck } | null>(
    null,
  );
  const [changingPhase, setChangingPhase] = React.useState(false);
  const [completing, setCompleting] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      const response = await api.taskAudit(taskId);
      setData(response);
      setError("");
    } catch (loadError) {
      setError((loadError as Error).message);
    } finally {
      setLoading(false);
    }
  }, [taskId]);

  React.useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  const transition = async (phase: TaskAuditPhase) => {
    setChangingPhase(true);
    try {
      await api.transitionTaskAudit(taskId, phase);
      toast.success(phase === "review" ? "Аудит переведён к проверке выводов" : "Начат сбор доказательств");
      await load();
    } catch (transitionError) {
      toast.error((transitionError as Error).message);
    } finally {
      setChangingPhase(false);
    }
  };

  const complete = async () => {
    setCompleting(true);
    try {
      await api.completeTaskAudit(taskId);
      toast.success("Аудит завершён");
      await load();
    } catch (completeError) {
      toast.error((completeError as Error).message);
      await load();
    } finally {
      setCompleting(false);
    }
  };

  if (loading && !data) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-40 w-full" />
        <Skeleton className="h-56 w-full" />
      </div>
    );
  }
  if (!data) {
    return (
      <Alert variant="destructive">
        <AlertTitle>Не удалось загрузить план проверок</AlertTitle>
        <AlertDescription>
          {error}
          <Button className="ml-2" variant="outline" size="sm" onClick={() => void load()}>
            Повторить
          </Button>
        </AlertDescription>
      </Alert>
    );
  }

  const audit: TaskAudit = data;
  const phaseIndex = PHASES.findIndex((phase) => phase.value === audit.phase);
  let nextPhase: TaskAuditPhase | null = null;
  if (audit.phase === "planning") nextPhase = "evidence_collection";
  if (audit.phase === "evidence_collection") nextPhase = "review";
  const coverage = audit.coverage;

  return (
    <div className="flex flex-col gap-4">
      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      <Card>
        <CardHeader className="gap-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <ClipboardCheckIcon className="size-4" /> Фазы аудита
              </CardTitle>
              <CardDescription>
                Переходы меняют только состояние аудита, не запуская и не останавливая задачу.
              </CardDescription>
            </div>
            <Button variant="outline" size="sm" onClick={onOpenReport}>
              <FileTextIcon /> {audit.completed_at ? "Открыть отчёт" : "Открыть черновик отчёта"}
            </Button>
          </div>
          <div className="grid gap-2 md:grid-cols-3">
            {PHASES.map((phase, index) => (
              <div
                key={phase.value}
                className={`rounded-lg border p-3 ${index === phaseIndex ? "border-primary bg-primary/5" : "bg-muted/20"}`}
              >
                <div className="flex items-center gap-2 font-medium text-sm">
                  <span className="flex size-5 items-center justify-center rounded-full border text-xs">
                    {index + 1}
                  </span>
                  {phase.label}
                  {index === phaseIndex && <Badge variant="secondary">Текущая</Badge>}
                </div>
                <p className="mt-1 text-muted-foreground text-xs">{phase.description}</p>
              </div>
            ))}
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {audit.completed_at && (
            <Alert>
              <CheckCircle2Icon />
              <AlertTitle>Аудит завершён</AlertTitle>
              <AlertDescription>
                {formatDate(audit.completed_at)}. Для изменения повторно откройте нужную проверку.
              </AlertDescription>
            </Alert>
          )}
          {!audit.completed_at && nextPhase && (
            <Button
              className="self-start"
              disabled={changingPhase || (audit.phase === "planning" && audit.checks.length === 0)}
              onClick={() => void transition(nextPhase)}
            >
              {changingPhase ? <Spinner /> : <ArrowRightIcon />}
              {nextPhase === "review" ? "Перейти к проверке выводов" : "Перейти к сбору доказательств"}
            </Button>
          )}
          {!audit.completed_at && !nextPhase && (
            <div className="flex flex-wrap items-center gap-3">
              <AlertDialog>
                <AlertDialogTrigger asChild>
                  <Button disabled={!audit.completion.ready || completing}>
                    {completing ? <Spinner /> : <CheckCircle2Icon />} Завершить аудит
                  </Button>
                </AlertDialogTrigger>
                <AlertDialogContent>
                  <AlertDialogHeader>
                    <AlertDialogTitle>Завершить аудит?</AlertDialogTitle>
                    <AlertDialogDescription>
                      Статус выполнения задачи не изменится. Проверки останутся доступны для повторного открытия с
                      указанием причины.
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>Отмена</AlertDialogCancel>
                    <AlertDialogAction onClick={() => void complete()}>Завершить аудит</AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
              {!audit.completion.ready && (
                <span className="text-muted-foreground text-sm">Сначала закройте или примите оставшиеся пробелы.</span>
              )}
            </div>
          )}
          {audit.phase === "review" && !audit.completed_at && audit.completion.blockers.length > 0 && (
            <Alert variant="destructive">
              <AlertTitle>Завершение пока недоступно</AlertTitle>
              <AlertDescription>
                <ul className="list-disc pl-5">
                  {audit.completion.blockers.map((blocker) => (
                    <li key={blocker}>{blocker}</li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Покрытие проверок</CardTitle>
          <CardDescription>Отдельная метрика плана. Существующее покрытие активов не изменяется.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3">
          <div className="flex flex-wrap items-end justify-between gap-2">
            <p className="font-semibold text-2xl" role="status" aria-label="Покрытие проверок">
              {coverage.completed} из {coverage.applicable} применимых
            </p>
            <p className="text-muted-foreground text-sm">
              {coverage.pct == null ? "Нет применимых проверок" : `${Math.round(coverage.pct * 100)}%`} · неприменимых{" "}
              {coverage.not_applicable} · заблокировано {coverage.blocked}
            </p>
          </div>
          <Progress value={coverage.pct == null ? 0 : Math.round(coverage.pct * 100)} />
        </CardContent>
      </Card>

      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="font-medium">Матрица проверок</h2>
          <p className="text-muted-foreground text-sm">Выбрано: {audit.checks.length}</p>
        </div>
        {audit.phase === "planning" && !audit.completed_at && (
          <Button onClick={() => setEditor({ open: true })}>
            <PlusIcon /> Добавить проверку
          </Button>
        )}
      </div>

      {audit.checks.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyTitle>Проверки ещё не выбраны</EmptyTitle>
            <EmptyDescription>
              Добавьте применимые проверки и при необходимости укажите идентификаторы WSTG.
            </EmptyDescription>
          </EmptyHeader>
          {audit.phase === "planning" && (
            <Button onClick={() => setEditor({ open: true })}>
              <PlusIcon /> Добавить первую проверку
            </Button>
          )}
        </Empty>
      ) : (
        audit.checks.map((check) => (
          <CheckCard
            key={check.id}
            taskId={taskId}
            audit={audit}
            check={check}
            onEdit={() => setEditor({ open: true, check })}
            onReason={setReasonAction}
            onChanged={load}
          />
        ))
      )}

      <Card>
        <CardContent className="pt-4">
          <Accordion type="single" collapsible>
            <AccordionItem value="history" className="border-0">
              <AccordionTrigger>
                <span className="flex items-center gap-2">
                  <HistoryIcon className="size-4" /> История изменений · {data.history.length}
                </span>
              </AccordionTrigger>
              <AccordionContent>
                {data.history.length === 0 ? (
                  <p className="text-muted-foreground text-sm">Изменений ещё не было.</p>
                ) : (
                  <ol className="flex max-h-96 flex-col gap-3 overflow-y-auto pr-2">
                    {data.history.map((event) => {
                      const title = eventCheckTitle(event);
                      return (
                        <li key={event.id} className="border-l-2 pl-3 text-sm">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-medium">{ACTION_LABELS[event.action] ?? event.action}</span>
                            {title && <span className="text-muted-foreground">· {title}</span>}
                          </div>
                          {event.has_report && (
                            <a
                              className="text-primary underline"
                              href={`/function/tasks/detail?id=${taskId}&tab=report&report_revision=${event.id}`}
                            >
                              Открыть сохранённый отчёт
                            </a>
                          )}
                          {event.reason && (
                            <p className="mt-1 whitespace-pre-wrap break-words">Причина: {event.reason}</p>
                          )}
                          <p className="mt-1 text-muted-foreground text-xs">{formatDate(event.created_at)}</p>
                        </li>
                      );
                    })}
                  </ol>
                )}
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        </CardContent>
      </Card>

      <CheckEditor
        taskId={taskId}
        phase={audit.phase}
        check={editor.check}
        open={editor.open}
        onOpenChange={(open) => setEditor(open ? { open: true } : { open: false })}
        onSaved={load}
      />
      <ReasonDialog taskId={taskId} action={reasonAction} onOpenChange={setReasonAction} onSaved={load} />
    </div>
  );
}
