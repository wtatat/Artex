"use client";

import * as React from "react";
import { Loader2Icon, PlusIcon, SendIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import type { TgConnection } from "@/lib/types";

type BotInfo = { id: number; username?: string; first_name?: string };

export default function TelegramPage() {
  const [conns, setConns] = React.useState<TgConnection[]>([]);
  const [loaded, setLoaded] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  // Форма нового подключения. Токен показываем только здесь: сервер хранит его
  // и наружу отдаёт лишь хвост, поэтому «редактирование» токена = замена целиком.
  const [name, setName] = React.useState("");
  const [token, setToken] = React.useState("");
  const [proxy, setProxy] = React.useState("");
  const [removeId, setRemoveId] = React.useState<number | null>(null);

  const load = React.useCallback(() => {
    api
      .tgConnections()
      .then(setConns)
      .catch((e) => toast.error("Не удалось загрузить подключения: " + (e as Error).message))
      .finally(() => setLoaded(true));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  const add = () => {
    if (!name.trim() || !token.trim()) {
      toast.error("Укажите название и токен бота");
      return;
    }
    setBusy(true);
    api
      .saveTgConnection({ name: name.trim(), token: token.trim(), proxy: proxy.trim() })
      .then((r) => {
        const bot = (r.bot as BotInfo | undefined) ?? undefined;
        if (r.bot_ok && bot?.username) toast.success(`Подключено: @${bot.username}`);
        else if (r.bot_ok) toast.success("Подключено, бот подтверждён");
        else toast.warning("Сохранено, но getMe не прошёл: " + (r.bot_error ?? "неизвестная ошибка"));
        setName("");
        setToken("");
        setProxy("");
        load();
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setBusy(false));
  };

  const test = (id: number) => {
    setBusy(true);
    api
      .testTgConnection(id)
      .then((r) => {
        if (r.ok) toast.success(`getMe: @${r.bot?.username ?? "?"} за ${r.latency_ms ?? "?"} ms`);
        else toast.error("Проверка не прошла: " + (r.error ?? "неизвестная ошибка"));
        load();
      })
      .catch((e) => toast.error("Ошибка проверки: " + (e as Error).message))
      .finally(() => setBusy(false));
  };

  const toggle = (c: TgConnection, enabled: boolean) => {
    api
      .saveTgConnection({ id: c.id, name: c.name, proxy: c.proxy, enabled, token: "" })
      .then(() => load())
      .catch((e) => toast.error("Не удалось переключить: " + (e as Error).message));
  };

  const remove = (id: number) => {
    api
      .deleteTgConnection(id)
      .then(() => {
        toast.success("Подключение удалено");
        load();
      })
      .catch((e) => toast.error("Не удалось удалить: " + (e as Error).message))
      .finally(() => setRemoveId(null));
  };

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">Telegram</h1>
          <p className="text-muted-foreground text-sm">
            Подключённые боты для тестирования ботов и их Mini App. Агенты получают инструменты{" "}
            <code className="text-xs">tg_api</code> (любой метод Bot API) и{" "}
            <code className="text-xs">tg_initdata</code> (подпись и проверка initData Mini App). Токен
            хранится на сервере и наружу не отдаётся.
          </p>
        </div>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <SendIcon className="size-4" />
            Подключения
          </CardTitle>
          <CardDescription>
            Токен выдаёт @BotFather. Для теста Mini App нужен токен именно того бота, чей Mini App
            проверяется: подпись initData считается от него.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {!loaded && <p className="text-muted-foreground text-sm">Загрузка…</p>}
          {loaded && conns.length === 0 && (
            <p className="text-muted-foreground text-sm">
              Пока нет ни одного подключения. Добавьте бота ниже — инструменты появятся у агентов при
              следующем запуске.
            </p>
          )}
          {conns.map((c) => (
            <div key={c.id} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border p-3">
              <div className="grid gap-0.5">
                <div className="flex items-center gap-2">
                  <span className="text-sm font-medium">{c.name}</span>
                  {c.bot_username ? (
                    <Badge variant="secondary">@{c.bot_username}</Badge>
                  ) : (
                    <Badge variant="outline">бот не подтверждён</Badge>
                  )}
                  {c.proxy ? <Badge variant="outline">через прокси</Badge> : null}
                </div>
                <span className="text-muted-foreground font-mono text-xs">
                  токен {c.token_hint || "—"}
                  {c.bot_name ? ` · ${c.bot_name}` : ""}
                </span>
              </div>
              <div className="flex items-center gap-2">
                <Switch
                  checked={c.enabled}
                  onCheckedChange={(v) => toggle(c, v)}
                  aria-label={`Подключение ${c.name} включено`}
                />
                <Button variant="outline" size="sm" disabled={busy} onClick={() => test(c.id)}>
                  {busy ? <Loader2Icon className="size-4 animate-spin" /> : "Проверить"}
                </Button>
                <Button variant="ghost" size="icon" aria-label="Удалить" onClick={() => setRemoveId(c.id)}>
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            </div>
          ))}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">
            <PlusIcon className="size-4" />
            Новое подключение
          </CardTitle>
          <CardDescription>
            Прокси нужен, если api.telegram.org недоступен напрямую: http, https или socks5. Для
            тестирования бота используйте отдельного тестового бота и тестовый аккаунт, а не рабочие.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="grid gap-3 md:grid-cols-2">
            <div className="grid gap-1.5">
              <Label htmlFor="tg-name" className="text-sm">
                Название
              </Label>
              <Input
                id="tg-name"
                placeholder="target-shop-bot"
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={busy}
              />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="tg-proxy" className="text-sm">
                Прокси (необязательно)
              </Label>
              <Input
                id="tg-proxy"
                placeholder="socks5://127.0.0.1:1080"
                value={proxy}
                onChange={(e) => setProxy(e.target.value)}
                disabled={busy}
              />
            </div>
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="tg-token" className="text-sm">
              Токен бота
            </Label>
            <Input
              id="tg-token"
              type="password"
              autoComplete="new-password"
              placeholder="123456789:AA…"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              disabled={busy}
              className="font-mono text-sm"
            />
          </div>
          <div>
            <Button onClick={add} disabled={busy}>
              {busy ? <Loader2Icon className="mr-2 size-4 animate-spin" /> : null}
              Добавить и проверить
            </Button>
          </div>
        </CardContent>
      </Card>

      <AlertDialog open={removeId !== null} onOpenChange={(v) => !v && setRemoveId(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Удалить подключение?</AlertDialogTitle>
            <AlertDialogDescription>
              Токен будет удалён из базы. Инструменты tg_api/tg_initdata исчезнут у агентов, если это
              было последнее подключение. Задачи с прежними результатами не меняются.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Отмена</AlertDialogCancel>
            <AlertDialogAction onClick={() => removeId !== null && remove(removeId)}>Удалить</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
