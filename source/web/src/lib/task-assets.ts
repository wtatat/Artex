import type { NewAssetType } from "@/lib/types";

const ASSET_TYPE_LABELS: Record<NewAssetType, string> = {
  app: "Приложение",
  endpoint: "Эндпоинт",
  ip: "IP",
  root_domain: "Корневой домен",
  service: "Сервис",
  subdomain: "Поддомен",
};

const TASK_ASSET_SOURCE_LABELS: Record<string, string> = {
  agent: "Обнаружено агентом",
  anchor: "Опорные записи",
  api: "Актив API",
  company: "Связь с компанией",
  legacy: "История связей",
  manual: "Добавлено вручную",
  system: "Связано системой",
  task: "Инициализация задачи",
};

export function taskAssetTypeLabel(type: NewAssetType): string {
  return ASSET_TYPE_LABELS[type];
}

export function taskAssetSourceLabel(source: string): string {
  return TASK_ASSET_SOURCE_LABELS[source] ?? source;
}
