"use client";

import * as React from "react";

import { CheckIcon, CopyIcon, DownloadIcon, FileTextIcon } from "lucide-react";
import { toast } from "sonner";

import { Markdown } from "@/components/markdown";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { api } from "@/lib/api";
import { MOCK } from "@/lib/mock/enabled";
import type { LLMProfile } from "@/lib/types";
import { ReportPreparation } from "./report-preparation";
import { copyText } from "@/lib/utils";

export function ReportTab({
  taskId,
  revision,
  session,
  profiles,
}: {
  taskId: string;
  revision?: string;
  session?: string;
  profiles: LLMProfile[];
}) {
  const [error, setError] = React.useState("");
  const [report, setReport] = React.useState<string>("");
  const [auditCompleted, setAuditCompleted] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [copied, setCopied] = React.useState(false);
  const [exporting, setExporting] = React.useState(false);

  React.useEffect(() => {
    let active = true;
    setLoading(true);
    setAuditCompleted(false);
    setError("");
    api
      .taskAudit(taskId)
      .then((audit) => {
        if (active) setAuditCompleted(!!audit.completed_at);
      })
      .catch(() => {
        if (active) setAuditCompleted(false);
      });
    api
      .report(taskId, revision)
      .then((text) => {
        if (active) setReport(text);
      })
      .catch((reason: Error) => {
        if (active) {
          setReport("");
          setError(reason.message);
        }
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [taskId, revision]);

  async function exportReport(format: "md" | "zip" | "copy") {
    setExporting(true);
    try {
      if (format === "copy") {
        const text = MOCK ? report : await (await api.exportTaskReport(taskId, "md", revision)).text();
        if (!(await copyText(text))) throw new Error("Не удалось скопировать отчёт");
        setCopied(true);
        toast.success("Отчёт скопирован");
        setTimeout(() => setCopied(false), 1500);
      } else {
        await api.downloadTaskReport(taskId, format, revision);
      }
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setExporting(false);
    }
  }

  let content: React.ReactNode;
  if (loading) {
    content = (
      <div className="flex flex-col items-center justify-center gap-2 rounded-md border border-dashed py-16 text-muted-foreground text-sm">
        <FileTextIcon className="size-8 opacity-40" />
        Загрузка…
      </div>
    );
  } else if (report) {
    content = (
      <div className="max-h-[60vh] overflow-auto rounded-md border bg-muted/20 p-4">
        <Markdown text={report} />
      </div>
    );
  } else {
    content = (
      <div className="flex flex-col items-center justify-center gap-2 rounded-md border border-dashed py-16 text-muted-foreground text-sm">
        <FileTextIcon className="size-8 opacity-40" />
        {error ? `Не удалось открыть отчёт. ${error}` : "Отчёта пока нет"}
      </div>
    );
  }

  let title = auditCompleted ? "Отчёт" : "Черновик отчёта";
  if (revision) title = "Сохранённый отчёт";

  return (
    <div className="flex flex-col gap-4">
      {!MOCK && !revision && (
        <ReportPreparation key={`${taskId}:${session ?? ""}`} taskId={taskId} session={session} profiles={profiles} />
      )}
      <Card>
        <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
          <CardTitle className="flex items-center gap-2 text-sm">
            <FileTextIcon className="size-4" /> {title} о тестировании на проникновение (Markdown)
          </CardTitle>
          {report && !loading && (
            <div className="flex flex-wrap gap-2">
              <Button size="sm" variant="outline" disabled={exporting} onClick={() => exportReport("copy")}>
                {copied ? <CheckIcon /> : <CopyIcon />} Копировать
              </Button>
              {!MOCK && (
                <>
                  <Button size="sm" variant="outline" disabled={exporting} onClick={() => exportReport("md")}>
                    <DownloadIcon /> Скачать Markdown
                  </Button>
                  <Button size="sm" variant="outline" disabled={exporting} onClick={() => exportReport("zip")}>
                    <DownloadIcon /> Скачать ZIP
                  </Button>
                </>
              )}
            </div>
          )}
        </CardHeader>
        <CardContent>{content}</CardContent>
      </Card>
    </div>
  );
}
