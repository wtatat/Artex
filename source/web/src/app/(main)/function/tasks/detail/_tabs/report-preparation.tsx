"use client";

import { CopyIcon, DownloadIcon, ExternalLinkIcon } from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { api } from "@/lib/api";
import type {
  LLMProfile,
  TaskLLMResolution,
  TaskReportCall,
  TaskReportFile,
  TaskReportMode,
  TaskReportPreparation,
  TaskReportPreparationResult,
  TaskReportProfiles,
} from "@/lib/types";
import { copyText } from "@/lib/utils";

const formatTokens = new Intl.NumberFormat("ru-RU");

function profileLabel(profile: TaskLLMResolution) {
  if (!profile.available) return profile.reason ?? "Профиль недоступен";
  if (profile.name && profile.name !== profile.model) return `${profile.name} · ${profile.model}`;
  return profile.model || "Общий профиль";
}

function ReportProfileSelect({
  label,
  value,
  profiles,
  actual,
  disabled,
  onChange,
}: {
  label: string;
  value: number | null;
  profiles: LLMProfile[];
  actual: TaskLLMResolution;
  disabled: boolean;
  onChange: (value: number | null) => void;
}) {
  const id = React.useId();
  return (
    <div className="grid gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Select
        value={value === null ? "inherit" : String(value)}
        onValueChange={(next) => {
          if (next) onChange(next === "inherit" ? null : Number(next));
        }}
        disabled={disabled}
      >
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="inherit">Настройки задачи</SelectItem>
          {profiles.map((profile) => (
            <SelectItem key={profile.id} value={String(profile.id)}>
              {profile.name} · {profile.model}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <p className="text-muted-foreground text-xs">{profileLabel(actual)}</p>
    </div>
  );
}

function ReportUsage({ label, call }: { label: string; call: TaskReportCall }) {
  const u = call.usage;
  return (
    <div className="rounded-md border px-3 py-2 text-sm">
      <p className="font-medium">
        {label} · {profileLabel(call.profile)}
      </p>
      <p className="text-muted-foreground">
        {call.usage_reported
          ? `${formatTokens.format(u.input_tokens)} входных · ${formatTokens.format(u.output_tokens)} выходных токенов`
          : `Оценка входа ${formatTokens.format(call.input_estimate)} токенов. Провайдер не вернул расход.`}
        {u.cache_read_tokens > 0 && ` · чтение кеша ${formatTokens.format(u.cache_read_tokens)}`}
        {u.cache_write_tokens > 0 && ` · запись кеша ${formatTokens.format(u.cache_write_tokens)}`}
      </p>
    </div>
  );
}

function ReportFile({ file }: { file: TaskReportFile }) {
  const summary = file.summary;
  const warnings = new Map<string, { level: string; text: string; count: number }>();
  for (const warning of summary.warnings ?? []) {
    const key = `${warning.level}:${warning.text}`;
    warnings.set(key, { ...warning, count: (warnings.get(key)?.count ?? 0) + 1 });
  }
  async function download() {
    try {
      await api.downloadTaskAuditArtifact(String(file.source.task_id), file.source.sha256, file.source.name);
    } catch (reason) {
      toast.error((reason as Error).message);
    }
  }
  return (
    <article className="grid gap-3 rounded-lg border p-3 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <h3 className="min-w-0 break-all font-medium">
          {file.source.name} <Badge variant="outline">{file.source.format}</Badge>
        </h3>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" asChild>
            <a href={file.source.trace_url} target="_blank" rel="noreferrer">
              <ExternalLinkIcon /> Доказательство
            </a>
          </Button>
          <Button size="sm" variant="ghost" onClick={() => void download()}>
            <DownloadIcon /> Исходный файл
          </Button>
        </div>
      </div>
      {summary.parse_error ? (
        <Alert variant="destructive">
          <AlertTitle>Файл не разобран</AlertTitle>
          <AlertDescription>{summary.parse_error}</AlertDescription>
        </Alert>
      ) : (
        <>
          <div className="flex flex-wrap gap-x-4 gap-y-1 text-muted-foreground">
            <span>{summary.result_type}</span>
            <span>
              В сводке {formatTokens.format(summary.included_records)} из {formatTokens.format(summary.total_records)}{" "}
              записей
            </span>
            <span>Пропущено {formatTokens.format(summary.omitted_records)}</span>
          </div>
          {file.draft && (
            <p>
              <strong>Вывод.</strong> {file.draft}
            </p>
          )}
          {file.model_summary && (
            <p>
              <strong>Сводка модели.</strong> {file.model_summary}
            </p>
          )}
          {file.summary_error && (
            <p className="text-destructive" role="status">
              {file.summary_error}
            </p>
          )}
          {warnings.size > 0 && (
            <div className="grid gap-1 rounded-md border p-3">
              <h4 className="font-medium">Предупреждения</h4>
              <ul className="list-disc space-y-1 pl-4">
                {Array.from(warnings, ([key, warning]) => (
                  <li key={key}>
                    {warning.level === "critical" && <strong>Критическое. </strong>}
                    {warning.level === "error" && <strong>Ошибка. </strong>}
                    {warning.text}
                    {warning.count > 1 && <span className="text-muted-foreground"> · {warning.count} раз(а)</span>}
                  </li>
                ))}
              </ul>
              {summary.omitted_warnings > 0 && (
                <p className="text-muted-foreground">
                  Пропущено предупреждений {formatTokens.format(summary.omitted_warnings)}
                </p>
              )}
            </div>
          )}
          {!!summary.records?.length && (
            <details>
              <summary className="w-fit cursor-pointer font-medium">Записи в сводке</summary>
              <ol className="mt-2 grid gap-2">
                {summary.records.map((record) => (
                  <li key={record.record} className="break-words">
                    <span className="font-medium">Запись {record.record}.</span>{" "}
                    {Object.values(record.fields).join(" · ")}
                  </li>
                ))}
              </ol>
            </details>
          )}
          {file.summary_call && <ReportUsage label="Разбор" call={file.summary_call} />}
        </>
      )}
    </article>
  );
}

const emptyProfiles: TaskReportProfiles = { summary_profile_id: null, draft_profile_id: null };

export function ReportPreparation({
  taskId,
  session,
  profiles,
}: {
  taskId: string;
  session?: string;
  profiles: LLMProfile[];
}) {
  const [context, setContext] = React.useState<TaskReportPreparation>();
  const [preferences, setPreferences] = React.useState(emptyProfiles);
  const [selected, setSelected] = React.useState<string[]>([]);
  const [result, setResult] = React.useState<TaskReportPreparationResult>();
  const [busy, setBusy] = React.useState<TaskReportMode | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState("");
  const life = React.useRef<AbortController>(null);
  const preparation = React.useRef<AbortController>(null);

  React.useEffect(() => {
    const controller = new AbortController();
    life.current = controller;
    setLoading(true);
    api
      .taskReportPreparation(taskId, session, controller.signal)
      .then((value) => {
        if (controller.signal.aborted) return;
        setContext(value);
        setPreferences(value.profiles);
        setSelected(value.artifacts.length <= value.max_files ? value.artifacts.map((file) => file.sha256) : []);
      })
      .catch((reason: Error) => {
        if (!controller.signal.aborted) setError(reason.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => {
      controller.abort();
      preparation.current?.abort();
    };
  }, [taskId, session]);

  async function saveProfiles() {
    const signal = life.current?.signal;
    setSaving(true);
    setError("");
    try {
      await api.setTaskReportProfiles(taskId, preferences, signal);
      const value = await api.taskReportPreparation(taskId, session, signal);
      if (signal?.aborted) return;
      setContext(value);
      setPreferences(value.profiles);
      toast.success("Профили сохранены");
    } catch (reason) {
      if (!signal?.aborted) setError((reason as Error).message);
    } finally {
      if (!signal?.aborted) setSaving(false);
    }
  }

  async function prepare(mode: TaskReportMode) {
    if (busy) return;
    const controller = new AbortController();
    preparation.current = controller;
    setBusy(mode);
    setError("");
    setResult(undefined);
    try {
      const prepared = await api.prepareTaskReport(taskId, mode, selected, session, controller.signal);
      if (!controller.signal.aborted) setResult(prepared);
    } catch (reason) {
      if (!controller.signal.aborted) setError((reason as Error).message);
    } finally {
      if (preparation.current === controller) {
        preparation.current = null;
        if (!life.current?.signal.aborted) setBusy(null);
      }
    }
  }

  function toggle(hash: string) {
    setSelected((current) => (current.includes(hash) ? current.filter((value) => value !== hash) : [...current, hash]));
    setResult(undefined);
  }

  async function copyDraft() {
    if (result?.markdown && (await copyText(result.markdown))) toast.success("Черновик скопирован");
    else toast.error("Не удалось скопировать черновик");
  }

  const dirty =
    context &&
    (preferences.summary_profile_id !== context.profiles.summary_profile_id ||
      preferences.draft_profile_id !== context.profiles.draft_profile_id);
  const canRun = selected.length > 0 && !busy && !saving;
  return (
    <Card>
      <CardHeader>
        <CardTitle>Сводки и черновик по артефактам</CardTitle>
        <CardDescription>Выберите сохранённые JSON и XML из журнала аудита.</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4">
        {loading && (
          <p className="flex items-center gap-2 text-muted-foreground text-sm" role="status">
            <Spinner /> Загрузка артефактов…
          </p>
        )}
        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {context && (
          <>
            {context.summary.source === "chat" && (
              <Alert>
                <AlertTitle>Используется выбранная модель чата</AlertTitle>
                <AlertDescription>{profileLabel(context.summary)} · сводки и черновик</AlertDescription>
              </Alert>
            )}
            <div className="grid items-start gap-3 sm:grid-cols-[1fr_1fr_auto]">
              <ReportProfileSelect
                label="Профиль сводок"
                value={preferences.summary_profile_id}
                profiles={profiles}
                actual={context.summary}
                disabled={!!busy || saving}
                onChange={(value) => setPreferences((current) => ({ ...current, summary_profile_id: value }))}
              />
              <ReportProfileSelect
                label="Профиль черновика"
                value={preferences.draft_profile_id}
                profiles={profiles}
                actual={context.draft}
                disabled={!!busy || saving}
                onChange={(value) => setPreferences((current) => ({ ...current, draft_profile_id: value }))}
              />
              <Button
                className="sm:mt-5"
                variant="outline"
                disabled={!dirty || saving || !!busy}
                onClick={() => void saveProfiles()}
              >
                {saving && <Spinner />} Сохранить профили
              </Button>
            </div>
            {context.artifacts.length > 0 ? (
              <>
                <fieldset className="min-w-0">
                  <legend className="mb-2 font-medium text-sm">
                    Источники · {selected.length} из {context.artifacts.length}
                  </legend>
                  <div className="grid max-h-48 gap-1 overflow-y-auto rounded-md border p-2">
                    {context.artifacts.map((file) => (
                      <label
                        key={file.sha256}
                        className="flex items-center gap-2 rounded px-2 py-1 text-sm hover:bg-muted/50"
                      >
                        <input
                          type="checkbox"
                          checked={selected.includes(file.sha256)}
                          disabled={
                            !!busy ||
                            saving ||
                            (!selected.includes(file.sha256) && selected.length >= context.max_files)
                          }
                          onChange={() => toggle(file.sha256)}
                        />
                        <Badge variant="outline">{file.format}</Badge>
                        <span className="break-all">{file.name}</span>
                      </label>
                    ))}
                  </div>
                  {context.artifacts.length > context.max_files && (
                    <p className="mt-1 text-muted-foreground text-xs">До {context.max_files} файлов за один запуск.</p>
                  )}
                </fieldset>
                <div className="flex flex-wrap gap-2">
                  <Button variant="outline" disabled={!canRun} onClick={() => void prepare("preview")}>
                    {busy === "preview" && <Spinner />} Посмотреть сводки
                  </Button>
                  <Button
                    variant="outline"
                    disabled={!canRun || !context.summary.available || !!dirty}
                    onClick={() => void prepare("summaries")}
                  >
                    {busy === "summaries" && <Spinner />} Сводки с моделью
                  </Button>
                  <Button
                    disabled={!canRun || !context.summary.available || !context.draft.available || !!dirty}
                    onClick={() => void prepare("draft")}
                  >
                    {busy === "draft" && <Spinner />} Подготовить черновик
                  </Button>
                  {busy && (
                    <Button variant="ghost" onClick={() => preparation.current?.abort()}>
                      Отменить
                    </Button>
                  )}
                </div>
              </>
            ) : (
              <p className="text-muted-foreground text-sm">
                Добавьте сохранённый JSON или XML во вкладке «Журнал запусков».
              </p>
            )}
          </>
        )}
        {result && (
          <section aria-label="Результаты подготовки" className="grid gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <p className="font-medium text-sm">Оценка входных токенов для разбираемых файлов</p>
                <p className="text-muted-foreground text-sm">
                  Полные файлы {formatTokens.format(result.raw_input_estimate)} · компактные сводки{" "}
                  {formatTokens.format(result.compact_input_estimate)}
                </p>
              </div>
              {result.markdown && (
                <Button size="sm" variant="outline" onClick={() => void copyDraft()}>
                  <CopyIcon /> Копировать черновик
                </Button>
              )}
            </div>
            {result.draft_error && (
              <Alert variant="destructive">
                <AlertDescription>{result.draft_error}</AlertDescription>
              </Alert>
            )}
            {result.draft_call && <ReportUsage label="Черновик" call={result.draft_call} />}
            {result.files.map((file) => (
              <ReportFile key={file.source.sha256} file={file} />
            ))}
          </section>
        )}
      </CardContent>
    </Card>
  );
}
