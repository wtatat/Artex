"use client";

import * as React from "react";
import { toast } from "sonner";

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { api } from "@/lib/api";
import type { LLMProfile, TaskLLMResolution } from "@/lib/types";

export function TaskSessionModelSelect({
  taskId,
  session,
  resolution,
  onChange,
}: {
  taskId: string;
  session: string;
  resolution?: TaskLLMResolution;
  onChange: (resolution: TaskLLMResolution, inherit: boolean) => void;
}) {
  const [profiles, setProfiles] = React.useState<LLMProfile[]>([]);
  const [saving, setSaving] = React.useState(false);
  const [loading, setLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState(false);
  const alive = React.useRef(true);

  React.useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);

  const loadProfiles = async () => {
    setLoading(true);
    setLoadError(false);
    try {
      const value = await api.llmProfiles();
      if (alive.current) setProfiles(value);
    } catch {
      if (alive.current) setLoadError(true);
    } finally {
      if (alive.current) setLoading(false);
    }
  };

  const value = resolution?.source === "chat" && resolution.profile_id ? String(resolution.profile_id) : "inherit";
  const label = resolution?.model || resolution?.name || "Выбрать модель";
  const save = async (next: string | null) => {
    if (!next || next === value) return;
    setSaving(true);
    try {
      const result = await api.setTaskSessionModel(taskId, session, next === "inherit" ? null : next);
      if (alive.current) {
        onChange(result, next === "inherit");
        toast.success("Модель чата сохранена. Применится со следующего сообщения или запуска.");
      }
    } catch (error) {
      if (alive.current) toast.error(error instanceof Error ? error.message : "Не удалось изменить модель чата");
    } finally {
      if (alive.current) setSaving(false);
    }
  };

  return (
    <Select value={value} onValueChange={save} disabled={saving} onOpenChange={(open) => { if (open) void loadProfiles(); }}>
      <SelectTrigger
        size="sm"
        className="h-7 w-auto min-w-32 max-w-full sm:max-w-72 text-xs"
        aria-label="Модель этого чата"
        title="Модель только этого чата. Изменение применяется со следующего сообщения или запуска."
      >
        <SelectValue>{saving ? "Сохранение…" : `${value === "inherit" ? "Авто · " : ""}${label}`}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value="inherit">Авто — настройки задачи и агента</SelectItem>
        {profiles.map((profile) => (
          <SelectItem key={profile.id} value={profile.id}>
            {profile.name} · {profile.model}
          </SelectItem>
        ))}
        {loading && <div className="px-2 py-1.5 text-xs text-muted-foreground" role="status">Загрузка моделей…</div>}
        {loadError && <div className="px-2 py-1.5 text-xs text-destructive" role="alert">Не удалось загрузить модели. Откройте список повторно.</div>}
        {!loading && !loadError && profiles.length === 0 && (
          <div className="max-w-72 px-2 py-1.5 text-xs text-muted-foreground">Добавьте LLM-профиль в Система → LLM.</div>
        )}
      </SelectContent>
    </Select>
  );
}
