"use client";

import * as React from "react";

import { DownloadIcon, FileInputIcon, GitBranchIcon, PlusIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import { auditOutcomeLabels } from "@/lib/audit-labels";
import type { TaskAuditAttempt, TaskAuditImportInput, TaskAuditJournal, TaskAuditResponse } from "@/lib/types";

function formatDate(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString("ru-RU");
}

function exampleImport(checkID: number, version: string): string {
  const suffix = Date.now();
  const input: TaskAuditImportInput = {
    check_id: checkID,
    source: "manual-json",
    external_result_id: `result-${suffix}`,
    run_id: `run-${suffix}`,
    app_version: version || "1.0.0",
    test_role: "auditor-readonly",
    outcome: "no_deviation",
    conclusion: "Контроль доступа работает, отклонение не обнаружено",
    check_basis: "Результат относится к проверке разграничения доступа",
    run_basis: "Идентификатор запуска сохранён в выгрузке инструмента",
    observations: [
      {
        stance: "supports",
        observation: "Сервер отклонил запрос другого пользователя с кодом 403",
        basis: "Отказ в доступе подтверждает отсутствие отклонения",
        artifact_basis: "Сырой HTTP-ответ является непосредственным источником наблюдения",
        artifact: {
          name: "response.http",
          media_type: "text/plain",
          content_base64: btoa("HTTP/1.1 403 Forbidden\nContent-Length: 0\n"),
        },
      },
    ],
  };
  return JSON.stringify(input, null, 2);
}

function outcomeVariant(outcome: TaskAuditAttempt["outcome"]): "default" | "secondary" | "destructive" | "outline" {
  if (outcome === "deviation_found" || outcome === "execution_failed") return "destructive";
  if (outcome === "no_deviation") return "default";
  return "outline";
}

export function AuditAttemptsTab({ taskId, onOpenTrace }: { taskId: string; onOpenTrace: (resultId: number) => void }) {
  const [journal, setJournal] = React.useState<TaskAuditJournal | null>(null);
  const [audit, setAudit] = React.useState<TaskAuditResponse | null>(null);
  const [version, setVersion] = React.useState("");
  const [filter, setFilter] = React.useState("all");
  const generation = React.useRef(0);
  const [selecting, setSelecting] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [savingVersion, setSavingVersion] = React.useState(false);
  const [importOpen, setImportOpen] = React.useState(false);
  const [importText, setImportText] = React.useState("");
  const [importing, setImporting] = React.useState(false);
  const [error, setError] = React.useState("");

  const pageOptions = React.useMemo(
    () => ({
      limit: filter === "not_performed" ? 1 : 50,
      outcome: ["all", "current", "not_performed"].includes(filter) ? undefined : filter,
      current: filter === "current",
    }),
    [filter],
  );
  const load = React.useCallback(async () => {
    const current = ++generation.current;
    setLoading(true);
    try {
      const [nextJournal, nextAudit] = await Promise.all([
        api.taskAuditJournal(taskId, pageOptions),
        api.taskAudit(taskId),
      ]);
      if (current !== generation.current) return;
      setJournal(nextJournal);
      setAudit(nextAudit);
      setVersion(nextJournal.current_app_version);
      setError("");
    } catch (loadError) {
      if (current === generation.current) setError((loadError as Error).message);
    } finally {
      if (current === generation.current) setLoading(false);
    }
  }, [taskId, pageOptions]);
  React.useEffect(() => {
    void load();
    return () => {
      generation.current++;
    };
  }, [load]);
  async function loadMore() {
    if (!journal?.next_before || loading) return;
    const current = ++generation.current;
    const before = journal.next_before;
    setLoading(true);
    try {
      const page = await api.taskAuditJournal(taskId, { ...pageOptions, before });
      if (current !== generation.current) return;
      if (page.current_app_version !== journal.current_app_version) {
        await load();
        return;
      }
      setJournal({ ...page, attempts: [...journal.attempts, ...page.attempts] });
      setError("");
    } catch (error) {
      if (current === generation.current) setError((error as Error).message);
    } finally {
      if (current === generation.current) setLoading(false);
    }
  }

  const saveVersion = async () => {
    if (!version.trim()) {
      toast.error("Укажите текущую версию приложения");
      return;
    }
    setSavingVersion(true);
    try {
      await api.updateTaskAuditContext(taskId, version, "Указано оператором в журнале запусков");
      toast.success("Текущая версия сохранена");
      await load();
    } catch (saveError) {
      toast.error((saveError as Error).message);
    } finally {
      setSavingVersion(false);
    }
  };

  const openImport = () => {
    const checkID = audit?.checks[0]?.id ?? 0;
    setImportText((current) => current || (checkID ? exampleImport(checkID, version) : ""));
    setImportOpen(true);
  };

  const importResult = async () => {
    let input: TaskAuditImportInput;
    try {
      input = JSON.parse(importText) as TaskAuditImportInput;
    } catch (parseError) {
      toast.error(`Некорректный JSON: ${(parseError as Error).message}`);
      return;
    }
    setImporting(true);
    try {
      const result = await api.importTaskAuditResult(taskId, input);
      toast.success(
        result.idempotent
          ? "Этот результат уже был импортирован; дубликат не создан"
          : `Добавлен запуск ${result.attempt.run_id}; уникальных артефактов: ${result.artifact_sha256.length}`,
      );
      setImportOpen(false);
      await load();
    } catch (importError) {
      toast.error((importError as Error).message);
    } finally {
      setImporting(false);
    }
  };

  const download = async (sha256: string, name: string) => {
    try {
      await api.downloadTaskAuditArtifact(taskId, sha256, name);
    } catch (downloadError) {
      toast.error((downloadError as Error).message);
    }
  };

  if (loading && !journal) return <Skeleton className="h-96 w-full" />;
  if (!journal || !audit) {
    return (
      <Alert variant="destructive">
        <AlertTitle>Не удалось загрузить журнал запусков</AlertTitle>
        <AlertDescription>{error}</AlertDescription>
      </Alert>
    );
  }

  const writable = !audit.completed_at && audit.phase !== "review";
  const checksByID = new Map(audit.checks.map((check) => [check.id, check]));
  async function selectResult(attempt: TaskAuditAttempt) {
    setSelecting(true);
    try {
      await api.selectTaskAuditResult(taskId, attempt.check_id, attempt.result.id);
      await load();
      toast.success("Результат учтён в плане");
    } catch (error) {
      toast.error((error as Error).message);
    } finally {
      setSelecting(false);
    }
  }
  const attempts = journal.attempts;
  const outcomeCount = (outcome: TaskAuditAttempt["outcome"]) => journal.outcome_counts?.[outcome] ?? 0;

  return (
    <div className="flex flex-col gap-4">
      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle>Журнал попыток</CardTitle>
              <CardDescription>
                Запуски неизменяемы. Повторный внешний ID результата возвращает существующую запись, а артефакты
                хранятся по SHA-256.
              </CardDescription>
            </div>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" onClick={() => void load()} disabled={loading}>
                <RefreshCwIcon /> Обновить
              </Button>
              <Button size="sm" onClick={openImport} disabled={!writable || audit.checks.length === 0}>
                <PlusIcon /> Импортировать результат
              </Button>
            </div>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <div className="grid items-end gap-2 sm:grid-cols-[minmax(0,20rem)_auto]">
            <div className="grid gap-2">
              <Label htmlFor="audit-current-version">Текущая версия приложения</Label>
              <Input
                id="audit-current-version"
                disabled={!writable || savingVersion}
                value={version}
                onChange={(event) => setVersion(event.target.value)}
                placeholder="Например, 2.4.1"
              />
            </div>
            <Button variant="outline" disabled={!writable || savingVersion} onClick={() => void saveVersion()}>
              {savingVersion && <Spinner />} Сохранить версию
            </Button>
          </div>
          <div className="flex flex-wrap gap-4 text-sm">
            <span>
              Выполнено без отклонения: <strong>{outcomeCount("no_deviation")}</strong>
            </span>
            <span>
              Не удалось выполнить: <strong>{outcomeCount("execution_failed")}</strong>
            </span>
            <span>
              Не проводилось для текущей версии: <strong>{journal.unperformed_checks.length}</strong>
            </span>
            <span>
              Уникальных артефактов: <strong>{journal.artifact_count}</strong>
            </span>
          </div>
        </CardContent>
      </Card>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-muted-foreground text-sm">
          {filter === "not_performed"
            ? `Применимых проверок без попытки выполнения: ${journal.unperformed_checks.length}`
            : `Показано ${attempts.length} из ${journal.matching} записей`}
        </p>
        <Select
          value={filter}
          onValueChange={(value) => {
            setFilter(value);
          }}
        >
          <SelectTrigger className="w-64" aria-label="Фильтр журнала запусков">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">Все запуски</SelectItem>
            <SelectItem value="current">Только текущая версия</SelectItem>
            <SelectItem value="no_deviation">Выполнено без отклонения</SelectItem>
            <SelectItem value="recorded">Записано оператором</SelectItem>
            <SelectItem value="deviation_found">Выполнено с отклонением</SelectItem>
            <SelectItem value="execution_failed">Не удалось выполнить</SelectItem>
            <SelectItem value="not_performed">Ещё не проводилось</SelectItem>
          </SelectContent>
        </Select>
      </div>

      {filter === "not_performed" ? (
        <Card>
          <CardContent className="pt-4 text-sm">
            {journal.unperformed_checks.length ? (
              <ul className="list-disc space-y-1 pl-5">
                {journal.unperformed_checks.map((check) => (
                  <li key={check.id}>{check.title}</li>
                ))}
              </ul>
            ) : (
              "У каждой применимой проверки есть попытка выполнения для текущей версии."
            )}
          </CardContent>
        </Card>
      ) : attempts.length === 0 ? (
        <Alert>
          <AlertTitle>Запуски не найдены</AlertTitle>
          <AlertDescription>Импортируйте сохранённый JSON результата или измените фильтр.</AlertDescription>
        </Alert>
      ) : (
        attempts.map((attempt) => {
          const check = checksByID.get(attempt.check_id);
          const eligible =
            writable &&
            check &&
            !check.selected_result_id &&
            !check.gap_accepted_at &&
            check.status !== "not_applicable" &&
            attempt.app_version === audit.current_app_version &&
            ["no_deviation", "deviation_found", "recorded"].includes(attempt.outcome);
          const artifacts = new Map(
            attempt.result.observations.flatMap((observation) =>
              observation.artifact ? [[observation.artifact.sha256, observation.artifact] as const] : [],
            ),
          );
          return (
            <Card key={attempt.id}>
              <CardHeader className="gap-3">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0">
                    <div className="mb-2 flex flex-wrap items-center gap-2">
                      <Badge variant={outcomeVariant(attempt.outcome)}>{auditOutcomeLabels[attempt.outcome]}</Badge>
                      <Badge variant={attempt.is_current_version ? "default" : "outline"}>
                        {attempt.app_version
                          ? `${attempt.is_current_version ? "Текущая версия" : "Другая версия"}: ${attempt.app_version}`
                          : "Версия не указана"}
                      </Badge>
                    </div>
                    <CardTitle className="break-words text-base">
                      {attempt.result.selected && (
                        <Badge className="mr-2" variant="outline">
                          Учтён в плане
                        </Badge>
                      )}
                      {attempt.result.conclusion}
                    </CardTitle>
                    <CardDescription>
                      Запуск {attempt.run_id} · {formatDate(attempt.created_at)}
                    </CardDescription>
                  </div>
                  {eligible && (
                    <Button variant="outline" size="sm" disabled={selecting} onClick={() => void selectResult(attempt)}>
                      Учесть в плане
                    </Button>
                  )}
                  <Button variant="outline" size="sm" onClick={() => onOpenTrace(attempt.result.id)}>
                    <GitBranchIcon /> Трассировка
                  </Button>
                </div>
              </CardHeader>
              <CardContent className="flex flex-col gap-3 text-sm">
                <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-4">
                  <div>
                    <span className="text-muted-foreground">Проверка</span>
                    <p>
                      {attempt.result.wstg_id} {attempt.result.check_title}
                    </p>
                  </div>
                  <div>
                    <span className="text-muted-foreground">Тестовая роль</span>
                    <p>{attempt.test_role || "Не указана"}</p>
                  </div>
                  <div>
                    <span className="text-muted-foreground">Источник / внешний ID</span>
                    <p className="break-all">
                      {attempt.source} / {attempt.external_result_id}
                    </p>
                  </div>
                  <div>
                    <span className="text-muted-foreground">Вывод / запуск</span>
                    <p>
                      #{attempt.result.id} / #{attempt.id}
                    </p>
                  </div>
                </div>
                <p className="text-muted-foreground text-xs">
                  Основание связи с проверкой: {attempt.result.check_basis}
                </p>
                <p className="text-muted-foreground text-xs">Основание связи с запуском: {attempt.basis}</p>
                <div className="flex flex-wrap gap-2">
                  {[...artifacts.values()].map((artifact) => (
                    <Button
                      key={artifact.sha256}
                      variant="ghost"
                      size="sm"
                      onClick={() => void download(artifact.sha256, artifact.name)}
                    >
                      <DownloadIcon /> {artifact.name} · {artifact.sha256.slice(0, 12)}…
                    </Button>
                  ))}
                </div>
              </CardContent>
            </Card>
          );
        })
      )}

      {filter !== "not_performed" && !!journal.next_before && (
        <Button variant="outline" disabled={loading} onClick={() => void loadMore()}>
          Показать ещё
        </Button>
      )}
      <Dialog open={importOpen} onOpenChange={(open) => !importing && setImportOpen(open)}>
        <DialogContent className="sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>Импорт результата проверки</DialogTitle>
            <DialogDescription>
              JSON должен содержать check_id, внешний ID, run_id, версию, роль, исход, вывод, основания связей и
              наблюдения с base64-артефактами (до 5 МиБ каждый).
            </DialogDescription>
          </DialogHeader>
          <div className="flex justify-end">
            <Button
              variant="outline"
              size="sm"
              disabled={!audit.checks.length || importing}
              onClick={() => setImportText(exampleImport(audit.checks[0].id, version))}
            >
              <FileInputIcon /> Заполнить пример
            </Button>
          </div>
          <Textarea
            aria-label="JSON результата проверки"
            className="min-h-[45vh] font-mono text-xs"
            value={importText}
            disabled={importing}
            onChange={(event) => setImportText(event.target.value)}
            spellCheck={false}
          />
          <DialogFooter>
            <Button variant="outline" disabled={importing} onClick={() => setImportOpen(false)}>
              Отмена
            </Button>
            <Button disabled={importing || !importText.trim()} onClick={() => void importResult()}>
              {importing && <Spinner />} Импортировать
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
