"use client";

import * as React from "react";
import { toast } from "sonner";

import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { FindingRegressionTemplate, FindingRegressionTest, FindingReportDetails } from "@/lib/types";

const textFields = [
  ["expected", "Ожидаемое поведение"],
  ["observed", "Наблюдаемое поведение"],
  ["evidence", "Пояснение к доказательству"],
  ["impact", "Влияние"],
  ["remediation", "Рекомендация по исправлению"],
] as const;

const emptyCVSS = { version: "", vector: "", score: null };
const selectClass = "h-9 w-full rounded-md border border-input bg-background px-2.5 text-sm disabled:opacity-50";

function FixtureField({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <label className="grid gap-1.5 text-sm">
      Обезличенная фикстура JSON
      <Textarea
        rows={5}
        spellCheck={false}
        className="font-mono text-xs"
        placeholder={'{ "http_status": 200, "private_field_visible": true }'}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
      <span className="text-xs text-muted-foreground">
        ARTEX удалит поля с секретами и заменит исходные идентификаторы и текстовые значения.
      </span>
    </label>
  );
}

function ReviewTemplate({
  test,
  onClose,
  onSaved,
}: {
  test: FindingRegressionTest;
  onClose: () => void;
  onSaved: (template: FindingRegressionTemplate) => void;
}) {
  const [name, setName] = React.useState("");
  const [review, setReview] = React.useState<FindingRegressionTemplate | null>(null);
  const [busy, setBusy] = React.useState(false);
  async function submit(event: React.FormEvent) {
    event.preventDefault();
    setBusy(true);
    try {
      if (review) {
        onSaved(await api.saveFindingRegressionTemplate(review));
      } else {
        setReview(await api.saveFindingRegressionTemplate({ ...test, name }, true));
      }
    } catch (error) {
      toast.error((error as Error).message);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Шаблон повторной проверки</DialogTitle>
          <DialogDescription>Просмотрите поля перед сохранением шаблона в библиотеку.</DialogDescription>
        </DialogHeader>
        <form className="grid gap-4" onSubmit={submit}>
          {review ? (
            <dl className="grid max-h-[45vh] gap-3 overflow-auto break-words rounded-md border bg-muted/20 p-3 text-sm">
              <div>
                <dt className="font-medium">Название</dt>
                <dd>{review.name}</dd>
              </div>
              <div>
                <dt className="font-medium">Как проверить исправление</dt>
                <dd>{review.verification}</dd>
              </div>
              {review.test_url && (
                <div>
                  <dt className="font-medium">Ссылка на тест</dt>
                  <dd>{review.test_url}</dd>
                </div>
              )}
              {review.code_version && (
                <div>
                  <dt className="font-medium">Версия кода</dt>
                  <dd>{review.code_version}</dd>
                </div>
              )}
            </dl>
          ) : (
            <label className="grid gap-1.5 text-sm">
              Название шаблона
              <Input value={name} onChange={(event) => setName(event.target.value)} maxLength={120} required />
            </label>
          )}
          <DialogFooter>
            {review && (
              <Button type="button" variant="outline" disabled={busy} onClick={() => setReview(null)}>
                Назад
              </Button>
            )}
            <Button type="submit" disabled={busy}>
              {review ? "Сохранить в библиотеку" : "Просмотреть шаблон"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function FindingReportPanel({
  findingId,
  contextTask,
  evidenceVersion,
  readOnly,
}: {
  findingId: string;
  contextTask?: string;
  evidenceVersion: number;
  readOnly?: boolean;
}) {
  const [details, setDetails] = React.useState<FindingReportDetails | null>(null);
  const [fixture, setFixture] = React.useState("");
  const [templates, setTemplates] = React.useState<FindingRegressionTemplate[]>([]);
  const [chosen, setChosen] = React.useState("");
  const [reviewOpen, setReviewOpen] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    let active = true;
    api
      .findingReportDetails(findingId, contextTask)
      .then((value) => {
        if (!active) return;
        setDetails(value);
        setFixture(value.fixture ? JSON.stringify(value.fixture, null, 2) : "");
      })
      .catch((reason: Error) => {
        if (active) setError(reason.message);
      });
    if (!readOnly) {
      api
        .findingRegressionTemplates()
        .then((rows) => {
          if (active) setTemplates(rows);
        })
        .catch((reason: Error) => {
          if (active) toast.error(reason.message);
        });
    }
    return () => {
      active = false;
    };
  }, [contextTask, findingId, readOnly]);

  if (!details) {
    return <p className="text-sm text-muted-foreground">{error || "Загрузка данных отчёта…"}</p>;
  }
  const cvss = details.cvss ?? emptyCVSS;
  const cvssComplete = cvss.version && cvss.vector.trim() && cvss.score !== null;
  const stale = details.evidence_version !== undefined && details.evidence_version !== evidenceVersion;
  const editable = !readOnly && !saving;
  function setText(field: keyof FindingReportDetails, value: string) {
    setDetails((current) => current && { ...current, [field]: value });
  }
  function applyTemplate() {
    const selected = templates.find((item) => String(item.id) === chosen);
    if (!selected) return;
    const { verification, test_url, code_version } = selected;
    setDetails((current) => current && { ...current, verification, test_url, code_version });
  }
  async function save(event: React.FormEvent) {
    event.preventDefault();
    if (!details || !editable) return;
    setSaving(true);
    try {
      let data: unknown;
      try {
        data = fixture.trim() ? JSON.parse(fixture) : undefined;
      } catch {
        throw new Error("Проверьте синтаксис фикстуры JSON");
      }
      const updated = await api.saveFindingReportDetails(
        findingId,
        { ...details, fixture: data },
        evidenceVersion,
        contextTask,
      );
      setDetails(updated);
      setFixture(updated.fixture ? JSON.stringify(updated.fixture, null, 2) : "");
      toast.success("Данные отчёта сохранены");
    } catch (reason) {
      toast.error((reason as Error).message);
    } finally {
      setSaving(false);
    }
  }
  return (
    <Card className="max-w-5xl">
      <CardHeader>
        <CardTitle className="text-sm">Данные для Markdown и ZIP</CardTitle>
      </CardHeader>
      <CardContent className="grid gap-4">
        {stale && (
          <Alert>
            <AlertDescription>
              Доказательства изменились. Проверьте описание перед повторным сохранением.
            </AlertDescription>
          </Alert>
        )}
        <form className="grid gap-5" onSubmit={save}>
          <fieldset className="grid min-w-0 gap-4" disabled={!editable}>
            <label className="grid gap-1.5 text-sm">
              Затронутая версия
              <Input
                value={details.affected_version}
                onChange={(event) => setText("affected_version", event.target.value)}
              />
            </label>
            <div className="grid gap-4 md:grid-cols-2">
              {textFields.map(([field, label]) => (
                <label key={field} className="grid gap-1.5 text-sm">
                  {label}
                  <Textarea
                    rows={2}
                    maxLength={4000}
                    value={details[field]}
                    onChange={(event) => setText(field, event.target.value)}
                  />
                </label>
              ))}
            </div>
            <fieldset className="grid min-w-0 gap-3 rounded-md border p-3">
              <legend className="px-1 text-sm font-medium">CVSS</legend>
              <div className="grid gap-3 sm:grid-cols-[7rem_7rem_minmax(0,1fr)]">
                <label className="grid gap-1.5 text-sm">
                  Версия CVSS
                  <select
                    className={selectClass}
                    value={cvss.version}
                    onChange={(event) => setDetails({ ...details, cvss: { ...cvss, version: event.target.value } })}
                  >
                    <option value="">Не указана</option>
                    {["2.0", "3.0", "3.1", "4.0"].map((version) => (
                      <option key={version}>{version}</option>
                    ))}
                  </select>
                </label>
                <label className="grid gap-1.5 text-sm">
                  Оценка
                  <Input
                    type="number"
                    min={0}
                    max={10}
                    step="0.1"
                    value={cvss.score ?? ""}
                    onChange={(event) =>
                      setDetails({
                        ...details,
                        cvss: { ...cvss, score: event.target.value === "" ? null : event.target.valueAsNumber },
                      })
                    }
                  />
                </label>
                <label className="grid gap-1.5 text-sm">
                  Вектор
                  <Input
                    value={cvss.vector}
                    onChange={(event) => setDetails({ ...details, cvss: { ...cvss, vector: event.target.value } })}
                  />
                </label>
              </div>
              {!cvssComplete && (
                <label className="grid gap-1.5 text-sm">
                  Причина отсутствия оценки
                  <Input
                    placeholder="Например, неизвестно влияние на другие роли"
                    value={details.cvss_reason}
                    onChange={(event) => setText("cvss_reason", event.target.value)}
                  />
                </label>
              )}
            </fieldset>
            <fieldset className="grid min-w-0 gap-3 rounded-md border p-3">
              <legend className="px-1 text-sm font-medium">Повторная проверка</legend>
              <label className="grid gap-1.5 text-sm">
                Как проверить исправление
                <Textarea
                  rows={2}
                  value={details.verification}
                  onChange={(event) => setText("verification", event.target.value)}
                />
              </label>
              <div className="grid gap-4 md:grid-cols-2">
                <label className="grid gap-1.5 text-sm">
                  Ссылка на регрессионный тест
                  <Input
                    type="url"
                    value={details.test_url}
                    onChange={(event) => setText("test_url", event.target.value)}
                  />
                </label>
                <label className="grid gap-1.5 text-sm">
                  Версия кода
                  <Input
                    value={details.code_version}
                    onChange={(event) => setText("code_version", event.target.value)}
                  />
                </label>
              </div>
              {!readOnly && (
                <div className="flex flex-wrap items-end gap-2">
                  <label className="grid min-w-44 flex-1 gap-1.5 text-sm">
                    Библиотека шаблонов
                    <select className={selectClass} value={chosen} onChange={(event) => setChosen(event.target.value)}>
                      <option value="">{templates.length ? "Выберите шаблон" : "Библиотека пуста"}</option>
                      {templates.map((item) => (
                        <option key={item.id} value={item.id}>
                          {item.name}
                        </option>
                      ))}
                    </select>
                  </label>
                  <Button type="button" variant="outline" disabled={!chosen} onClick={applyTemplate}>
                    Заполнить из шаблона
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    disabled={!details.verification.trim()}
                    onClick={() => setReviewOpen(true)}
                  >
                    Новый шаблон
                  </Button>
                </div>
              )}
              <FixtureField value={fixture} onChange={setFixture} />
            </fieldset>
          </fieldset>
          {!readOnly && (
            <Button type="submit" disabled={saving} className="justify-self-start">
              {saving ? "Сохранение…" : "Сохранить данные отчёта"}
            </Button>
          )}
        </form>
        {reviewOpen && (
          <ReviewTemplate
            test={{
              verification: details.verification,
              test_url: details.test_url,
              code_version: details.code_version,
            }}
            onClose={() => setReviewOpen(false)}
            onSaved={(template) => {
              setTemplates((current) => [...current.filter((item) => item.id !== template.id), template]);
              setChosen(String(template.id));
              setReviewOpen(false);
              toast.success("Шаблон сохранён");
            }}
          />
        )}
      </CardContent>
    </Card>
  );
}
