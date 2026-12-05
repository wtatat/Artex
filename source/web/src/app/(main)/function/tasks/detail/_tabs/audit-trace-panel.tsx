"use client";

import * as React from "react";

import { DownloadIcon, RefreshCwIcon } from "lucide-react";
import { toast } from "sonner";

import { AuditEvidenceLink } from "@/components/audit-evidence-link";
import { AuditTraceGraph } from "@/components/audit-trace-graph";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { api } from "@/lib/api";
import { auditOutcomeLabels, auditStanceLabels } from "@/lib/audit-labels";
import type {
  TaskAuditJournal,
  TaskAuditObservation,
  TaskAuditObservationStance,
  TaskAuditTraceGraph as TaskAuditTraceGraphData,
} from "@/lib/types";

function ObservationGroup({
  taskId,
  title,
  description,
  observations,
}: {
  taskId: string;
  title: string;
  description: string;
  observations: TaskAuditObservation[];
}) {
  const download = async (observation: TaskAuditObservation) => {
    try {
      if (observation.artifact)
        await api.downloadTaskAuditArtifact(taskId, observation.artifact_sha256, observation.artifact.name);
    } catch (error) {
      toast.error((error as Error).message);
    }
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-sm">
          {title} · {observations.length}
        </CardTitle>
        <CardDescription>{description}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {observations.length === 0 ? (
          <p className="text-muted-foreground text-sm">Нет сохранённых сведений.</p>
        ) : (
          observations.map((observation) => (
            <article key={observation.id} className="rounded-md border p-3 text-sm">
              <p className="whitespace-pre-wrap break-words font-medium">{observation.observation}</p>
              <p className="mt-2 text-muted-foreground text-xs">Основание: {observation.basis}</p>
              <p className="mt-1 text-muted-foreground text-xs">Связь с артефактом: {observation.artifact_basis}</p>
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <Badge variant="outline">{auditStanceLabels[observation.stance]}</Badge>
                {observation.evidence_ref && <AuditEvidenceLink taskId={taskId} evidence={observation.evidence_ref} />}
                {observation.artifact && (
                  <Button variant="ghost" size="sm" onClick={() => void download(observation)}>
                    <DownloadIcon /> {observation.artifact.name}
                  </Button>
                )}
              </div>
              <p className="mt-1 break-all font-mono text-[10px] text-muted-foreground">
                {observation.artifact_sha256}
              </p>
            </article>
          ))
        )}
      </CardContent>
    </Card>
  );
}

export function AuditTracePanel({ taskId, requestedResultId }: { taskId: string; requestedResultId?: string }) {
  const [journal, setJournal] = React.useState<TaskAuditJournal | null>(null);
  const [graph, setGraph] = React.useState<TaskAuditTraceGraphData | null>(null);
  const [selectedResultID, setSelectedResultID] = React.useState(0);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");

  const request = React.useRef(0);
  const load = React.useCallback(
    async (preferredID?: number) => {
      const generation = ++request.current;
      setLoading(true);
      setError("");
      setGraph(null);
      try {
        const nextJournal = await api.taskAuditJournal(taskId, { summary: true });
        if (generation !== request.current) return;
        setJournal(nextJournal);
        const raw = preferredID ?? requestedResultId;
        const nextID = raw == null || raw === "" ? (nextJournal.attempts[0]?.result.id ?? 0) : Number(raw);
        setSelectedResultID(nextID);
        if (!Number.isSafeInteger(nextID) || nextID < 0 || (raw != null && raw !== "" && !nextID)) {
          throw new Error("Некорректный идентификатор вывода");
        }
        const nextGraph = nextID ? await api.taskAuditTraceGraph(taskId, nextID) : null;
        if (generation === request.current) setGraph(nextGraph);
      } catch (err) {
        if (generation === request.current) setError((err as Error).message);
      } finally {
        if (generation === request.current) setLoading(false);
      }
    },
    [requestedResultId, taskId],
  );

  React.useEffect(() => {
    void load();
    return () => {
      request.current++;
    };
  }, [load]);

  if (loading && !journal) return <Skeleton className="h-[65vh] w-full" />;
  if (!journal) {
    return (
      <Alert variant="destructive">
        <AlertTitle>Не удалось загрузить трассировку</AlertTitle>
        <AlertDescription>{error}</AlertDescription>
      </Alert>
    );
  }

  const activeAttempt = journal.attempts.find((attempt) => attempt.result.id === selectedResultID);
  const groups: {
    title: string;
    description: string;
    stance: TaskAuditObservationStance;
    rows: TaskAuditObservation[];
  }[] = [
    {
      title: "Подтверждающие сведения",
      description: "Наблюдения, которые обосновывают вывод.",
      stance: "supports",
      rows: graph?.supporting ?? [],
    },
    {
      title: "Противоречащие сведения",
      description: "Данные, которые не согласуются с выводом.",
      stance: "contradicts",
      rows: graph?.contradicting ?? [],
    },
    {
      title: "Гипотезы для оценки",
      description: "Предположения, которые ещё не подтверждены.",
      stance: "hypothesis",
      rows: graph?.hypotheses ?? [],
    },
  ];

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader className="gap-3">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle>Трассировка выводов</CardTitle>
              <CardDescription>
                Граф построен только по сохранённым проверкам, запускам, наблюдениям и артефактам задачи.
              </CardDescription>
            </div>
            <Button
              variant="outline"
              size="sm"
              disabled={loading}
              onClick={() => void load(selectedResultID || undefined)}
            >
              <RefreshCwIcon /> Обновить
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">Текущая версия приложения:</span>
            {journal.current_app_version ? (
              <Badge variant="default">{journal.current_app_version}</Badge>
            ) : (
              <Badge variant="outline">Не задана</Badge>
            )}
            <span className="text-muted-foreground">· уникальных артефактов: {journal.artifact_count}</span>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="grid gap-2">
            <label className="font-medium text-sm" htmlFor="audit-trace-result">
              Вывод из отчёта
            </label>
            <Select
              value={String(selectedResultID)}
              disabled={loading || journal.attempts.length === 0}
              onValueChange={(value) => void load(Number(value))}
            >
              <SelectTrigger id="audit-trace-result" className="w-full">
                <SelectValue placeholder="Выберите вывод" />
              </SelectTrigger>
              <SelectContent>
                {journal.attempts.map((attempt) => (
                  <SelectItem key={attempt.result.id} value={String(attempt.result.id)}>
                    #{attempt.result.id} · {attempt.app_version} · {attempt.run_id} · {attempt.result.conclusion}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {activeAttempt && (
            <div className="flex flex-wrap items-center gap-2 rounded-md border p-3 text-sm">
              <Badge variant={activeAttempt.is_current_version ? "default" : "outline"}>
                {activeAttempt.app_version
                  ? `${activeAttempt.is_current_version ? "Текущая версия" : "Другая версия"}: ${activeAttempt.app_version}`
                  : "Версия не указана"}
              </Badge>
              <Badge variant="secondary">{auditOutcomeLabels[activeAttempt.outcome]}</Badge>
              <span>
                Запуск <code>{activeAttempt.run_id}</code>
              </span>
              <span>Роль: {activeAttempt.test_role || "Не указана"}</span>
            </div>
          )}
        </CardContent>
      </Card>

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {journal.attempts.length === 0 && (
        <Alert>
          <AlertTitle>В журнале пока нет выводов</AlertTitle>
          <AlertDescription>Завершите проверку в плане или импортируйте результат в журнале запусков.</AlertDescription>
        </Alert>
      )}
      {journal.attempts.length > 0 && graph && graph.nodes.length > 0 && (
        <>
          <AuditTraceGraph taskId={taskId} graph={graph} />
          <div className="grid items-start gap-4 xl:grid-cols-3">
            {groups.map((group) => (
              <ObservationGroup
                key={group.stance}
                taskId={taskId}
                title={group.title}
                description={group.description}
                observations={group.rows}
              />
            ))}
          </div>
        </>
      )}
      {loading && !graph && <Skeleton className="h-64 w-full" />}
    </div>
  );
}
