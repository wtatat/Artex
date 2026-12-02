"use client";

import * as React from "react";

import {
  CpuIcon,
  FlaskConicalIcon,
  KeyboardIcon,
  RadioTowerIcon,
  ScanTextIcon,
  SearchIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { api } from "@/lib/api";
import { CHAT_SEND_MODE_OPTIONS, type ChatSendMode, setChatSendMode, useChatSendMode } from "@/lib/chat-send-mode";
import type { LLMProfile, Settings } from "@/lib/types";

import { UpdateCard } from "./_components/update-card";

export default function SystemSettingsPage() {
  const [trafficCapture, setTrafficCapture] = React.useState(false);
  const [agentTrafficBinding, setAgentTrafficBinding] = React.useState(false);
  const [webSearch, setWebSearch] = React.useState(false);
  const [backend, setBackend] = React.useState("ddgs");
  const [searxngURL, setSearXNGURL] = React.useState("http://127.0.0.1:8080");
  const [savingSearXNGURL, setSavingSearXNGURL] = React.useState(false);
  const [braveKeySet, setBraveKeySet] = React.useState(false);
  const [braveKeyInput, setBraveKeyInput] = React.useState("");
  const [tavilyKeySet, setTavilyKeySet] = React.useState(false);
  const [tavilyKeyInput, setTavilyKeyInput] = React.useState("");
  const [savingTavilyKey, setSavingTavilyKey] = React.useState(false);
  const [proxyInput, setProxyInput] = React.useState("");
  const [savingProxy, setSavingProxy] = React.useState(false);
  const [globalProxyInput, setGlobalProxyInput] = React.useState("");
  const [savingGlobalProxy, setSavingGlobalProxy] = React.useState(false);
  const [testing, setTesting] = React.useState(false);
  const [loaded, setLoaded] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [savingKey, setSavingKey] = React.useState(false);
  const [pyInterp, setPyInterp] = React.useState("");
  const [workers, setWorkers] = React.useState("3");
  const [savingWorkers, setSavingWorkers] = React.useState(false);
  // Распознавание капчи по изображению: инструмент captcha_solve у агентов и профиль
  // LLM, который его выполняет (0 = глобально активный профиль).
  const [captchaSolver, setCaptchaSolver] = React.useState(true);
  const [captchaProfile, setCaptchaProfile] = React.useState(0);
  const [captchaProfiles, setCaptchaProfiles] = React.useState<LLMProfile[]>([]);
  const [savingCaptcha, setSavingCaptcha] = React.useState(false);
  // 操作约束注入范围(默认都开)。
  const [injectPlanner, setInjectPlanner] = React.useState(true);
  const [injectWorker, setInjectWorker] = React.useState(true);
  // 实验功能:noa 上下文压缩(默认关)。
  const [noaCompaction, setNoaCompaction] = React.useState(false);
  // 纯前端偏好：不走 /api/settings，直接读写 localStorage。
  const sendMode = useChatSendMode();

  const apply = React.useCallback((s: Settings) => {
    setTrafficCapture(!!s.traffic_capture);
    setAgentTrafficBinding(!!s.agent_traffic_binding);
    setWebSearch(!!s.web_search_enabled);
    setBackend(s.web_search_backend || "ddgs");
    setSearXNGURL(s.web_search_searxng_url ?? "http://127.0.0.1:8080");
    setBraveKeySet(!!s.brave_key_set);
    setTavilyKeySet(!!s.tavily_key_set);
    setProxyInput(s.web_search_proxy ?? "");
    setGlobalProxyInput(s.global_proxy ?? "");
    setPyInterp(s.python_interpreter ?? "");
    setWorkers(String(s.workers ?? 3));
    setInjectPlanner(s.constraints_inject_planner !== false);
    setInjectWorker(s.constraints_inject_worker !== false);
    setNoaCompaction(!!s.noa_compaction);
    setCaptchaSolver(s.captcha_solver_enabled !== false);
    setCaptchaProfile(Number(s.captcha_vision_profile_id ?? 0));
  }, []);

  const saveWorkers = () => {
    const n = Number(workers);
    if (!Number.isInteger(n) || n <= 0) {
      toast.error("Число исполнителей должно быть целым и больше 0");
      return;
    }
    setSavingWorkers(true);
    api
      .setSettings({ workers: n })
      .then((s) => {
        apply(s);
        toast.success("Число параллельных исполнителей сохранено; применяется к новым задачам");
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSavingWorkers(false));
  };

  const savePython = () => {
    setSaving(true);
    api
      .setSettings({ python_interpreter: pyInterp.trim() })
      .then((s) => {
        apply(s);
        toast.success("Настройка интерпретатора Python сохранена");
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSaving(false));
  };
  const detectPython = () => {
    setSaving(true);
    api
      .detectPython()
      .then((r) => setPyInterp(r.python_interpreter))
      .catch(() => undefined)
      .finally(() => setSaving(false));
  };

  React.useEffect(() => {
    api
      .settings()
      .then(apply)
      .catch(() => undefined)
      .finally(() => setLoaded(true));
    // Список профилей нужен для выбора модели распознавания изображений. Ошибку
    // глотаем: без списка страница работает, останется только «Активный профиль».
    api
      .llmProfiles()
      .then(setCaptchaProfiles)
      .catch(() => undefined);
  }, [apply]);

  const toggleCaptcha = (v: boolean) => {
    setCaptchaSolver(v); // optimistic
    setSavingCaptcha(true);
    api
      .setSettings({ captcha_solver_enabled: v })
      .then(apply)
      .catch(() => setCaptchaSolver(!v)) // revert on failure
      .finally(() => setSavingCaptcha(false));
  };

  const saveCaptchaProfile = (id: number) => {
    const prev = captchaProfile;
    setCaptchaProfile(id); // optimistic
    setSavingCaptcha(true);
    api
      .setSettings({ captcha_vision_profile_id: id })
      .then((s) => {
        apply(s);
        toast.success("Профиль для распознавания изображений сохранён");
      })
      .catch((e) => {
        setCaptchaProfile(prev);
        toast.error(`Не удалось сохранить: ${(e as Error).message}`);
      })
      .finally(() => setSavingCaptcha(false));
  };

  const toggleTraffic = (v: boolean) => {
    setTrafficCapture(v); // optimistic
    setSaving(true);
    api
      .setSettings({ traffic_capture: v })
      .then(apply)
      .catch(() => setTrafficCapture(!v)) // revert on failure
      .finally(() => setSaving(false));
  };

  const toggleInjectPlanner = (v: boolean) => {
    setInjectPlanner(v); // optimistic
    api
      .setSettings({ constraints_inject_planner: v })
      .then(apply)
      .catch(() => setInjectPlanner(!v)); // revert on failure
  };

  const toggleAgentTrafficBinding = (v: boolean) => {
    setAgentTrafficBinding(v);
    setSaving(true);
    api
      .setSettings({ agent_traffic_binding: v })
      .then((s) => {
        apply(s);
        toast.success(
          v ? "Автоматическая привязка трафика агентом включена" : "Автоматическая привязка трафика агентом выключена",
        );
      })
      .catch((e) => {
        setAgentTrafficBinding(!v);
        toast.error(`Не удалось сохранить: ${(e as Error).message}`);
      })
      .finally(() => setSaving(false));
  };

  const toggleInjectWorker = (v: boolean) => {
    setInjectWorker(v); // optimistic
    api
      .setSettings({ constraints_inject_worker: v })
      .then(apply)
      .catch(() => setInjectWorker(!v)); // revert on failure
  };

  const toggleNoaCompaction = (v: boolean) => {
    setNoaCompaction(v); // optimistic
    api
      .setSettings({ noa_compaction: v })
      .then((s) => {
        apply(s);
        toast.success(
          v
            ? "Сжатие контекста noa включено для новых запусков"
            : "Сжатие noa выключено; восстановлено встроенное сжатие",
        );
      })
      .catch((e) => {
        setNoaCompaction(!v); // revert on failure
        toast.error(`Не удалось сохранить: ${(e as Error).message}`);
      });
  };

  // Persist a web-search patch (enable and/or backend). Optimistic with refetch.
  const saveWebSearch = (patch: Partial<Settings>) => {
    setSaving(true);
    api
      .setSettings(patch)
      .then((s) => {
        apply(s);
        toast.success("Настройки поиска сохранены");
      })
      .catch((e) => {
        toast.error("Не удалось сохранить: " + (e as Error).message);
        api
          .settings()
          .then(apply)
          .catch(() => undefined);
      })
      .finally(() => setSaving(false));
  };

  const saveBraveKey = () => {
    setSavingKey(true);
    api
      .setSettings({ brave_search_api_key: braveKeyInput })
      .then((s) => {
        apply(s);
        setBraveKeyInput("");
        toast.success("Ключ API Brave сохранён");
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSavingKey(false));
  };

  const saveTavilyKey = () => {
    setSavingTavilyKey(true);
    api
      .setSettings({ tavily_search_api_key: tavilyKeyInput })
      .then((s) => {
        apply(s);
        setTavilyKeyInput("");
        toast.success("Ключ API Tavily сохранён");
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSavingTavilyKey(false));
  };

  const saveSearXNGURL = () => {
    setSavingSearXNGURL(true);
    api
      .setSettings({ web_search_searxng_url: searxngURL.trim() })
      .then((s) => {
        apply(s);
        toast.success("Адрес SearXNG сохранён");
      })
      .catch((e) => toast.error(`Не удалось сохранить: ${(e as Error).message}`))
      .finally(() => setSavingSearXNGURL(false));
  };

  const saveProxy = () => {
    setSavingProxy(true);
    api
      .setSettings({ web_search_proxy: proxyInput.trim() })
      .then((s) => {
        apply(s);
        toast.success(
          proxyInput.trim()
            ? "Прокси исходящих запросов сохранён"
            : "Исходящий прокси удалён; используется прямое соединение",
        );
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSavingProxy(false));
  };

  const saveGlobalProxy = () => {
    setSavingGlobalProxy(true);
    api
      .setSettings({ global_proxy: globalProxyInput.trim() })
      .then((s) => {
        apply(s);
        toast.success(
          globalProxyInput.trim()
            ? "Глобальный прокси сохранён"
            : "Глобальный прокси удалён; используется прямое соединение",
        );
      })
      .catch((e) => toast.error("Не удалось сохранить: " + (e as Error).message))
      .finally(() => setSavingGlobalProxy(false));
  };

  // Run a real "test" search ("test") against the CURRENT form values (backend +
  // proxy + entered key), falling back to saved values server-side. Toasts result.
  const runTest = () => {
    setTesting(true);
    api
      .testWebSearch({
        web_search_backend: backend,
        web_search_proxy: proxyInput.trim(),
        web_search_searxng_url: searxngURL.trim(),
        brave_search_api_key: braveKeyInput,
        tavily_search_api_key: tavilyKeyInput,
      })
      .then((r) => {
        if (r.ok) toast.success(`Проверка поиска успешна · ${r.backend} Назад ${r.count} результатов`);
        else toast.error("Ошибка проверки поиска: " + (r.error || "Неизвестная ошибка"));
      })
      .catch((e) => toast.error("Ошибка проверки поиска: " + (e as Error).message))
      .finally(() => setTesting(false));
  };

  // brave-free selected but no key stored and none being entered → tool stays off.
  const braveNeedsKey = webSearch && backend === "brave-free" && !braveKeySet;

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">Настройки системы</h1>
        <p className="text-muted-foreground text-sm">Общие переключатели выполнения</p>
      </div>

      {/* 多列而非 grid：网络搜索卡片比其余高数倍，且高度随所选后端变化（brave/tavily
          的 key 输入是条件渲染）。grid 会按最高的一张撑满整行、在旁边留下大片空白，
          多列则自动按内容高度平衡填充。卡片间距靠 mb 而非 gap——多列布局下
          column-gap 只管列间距，行间距要由子元素自己给。 */}
      <div className="columns-1 gap-4 md:gap-6 lg:columns-2">
        <UpdateCard />

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <RadioTowerIcon className="size-4" />
              Запись трафика
            </CardTitle>
            <CardDescription>
              HTTP-трафик агентов проходит через записывающий прокси и сохраняется в базе. Агент получает инструменты
              traffic_search/traffic_get и настройки прокси.
              <br />
              По умолчанию запись выключена: трафик не сохраняется, инструменты и настройки записывающего прокси не
              передаются агентам. Переключение сразу пересоздаёт агентов.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex items-center justify-between gap-4">
            <Label htmlFor="traffic-capture" className="text-sm font-normal text-muted-foreground">
              {trafficCapture
                ? "Включено · трафик записывается, прокси доступен агентам"
                : "Выключено · без записи и записывающего прокси"}
            </Label>
            <Switch
              id="traffic-capture"
              checked={trafficCapture}
              disabled={!loaded || saving}
              onCheckedChange={toggleTraffic}
            />
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <RadioTowerIcon className="size-4" />
              Автоматическая привязка трафика
            </CardTitle>
            <CardDescription id="agent-traffic-binding-description">
              По умолчанию выключено. Агент отчётов проверяет сохранённые HTTP-запросы и ответы и связывает подходящий
              трафик перед составлением отчёта.
              <b>Просмотр пакетов и дополнительные вызовы инструментов увеличивают расход токенов.</b>
              <br />
              TCP, отсутствие записи или подходящего трафика не мешают регистрации уязвимости. Захват трафика, ручная
              привязка и сохранённые доказательства не меняются. Включение применяется со следующего запуска агента,
              отключение сразу запрещает новые автоматические привязки.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex items-center justify-between gap-4">
            <Label htmlFor="agent-traffic-binding" className="text-sm font-normal text-muted-foreground">
              {agentTrafficBinding ? "Включено · расход токенов увеличится" : "Выключено · ручная привязка доступна"}
            </Label>
            <Switch
              id="agent-traffic-binding"
              aria-describedby="agent-traffic-binding-description"
              checked={agentTrafficBinding}
              disabled={!loaded || saving}
              onCheckedChange={toggleAgentTrafficBinding}
            />
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <RadioTowerIcon className="size-4" />
              Глобальный прокси
            </CardTitle>
            <CardDescription>
              Трафик к целям проходит через этот прокси. Поддерживаются http, https и socks5, включая авторизацию
              user:pass. Пустое поле означает прямое подключение.
              <br />
              При включённой записи трафика прокси используется после сохранения запроса. Без записи настройки
              передаются непосредственно bash/WebFetch. Прокси поиска и LLM настраиваются отдельно.
              <br />
              Без записи socks5 зависит от поддержки ALL_PROXY каждым инструментом. При включённой записи соединение
              устанавливает сам прокси захвата.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-2">
            <Label htmlFor="global-proxy" className="text-sm font-normal text-muted-foreground">
              Адрес прокси
            </Label>
            <div className="flex items-center gap-2">
              <Input
                id="global-proxy"
                autoComplete="off"
                placeholder="socks5://user:pass@host:1080 или http://host:port (пусто — напрямую)"
                value={globalProxyInput}
                disabled={!loaded || savingGlobalProxy}
                onChange={(e) => setGlobalProxyInput(e.target.value)}
              />
              <Button type="button" onClick={saveGlobalProxy} disabled={!loaded || savingGlobalProxy}>
                Сохранить
              </Button>
            </div>
            <p className="text-muted-foreground text-xs">
              {globalProxyInput.trim()
                ? "Настроено · весь целевой трафик проходит через прокси"
                : "Не настроено · прямое соединение с целями"}
            </p>
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldAlertIcon className="size-4" />
              Передавать ограничения операций
            </CardTitle>
            <CardDescription>
              Ограничения allow/deny из настроек задачи включаются в системные инструкции агента: например, проверять
              только заданный порт или запретить перебор.
              <br />
              Передачу можно отдельно включить для планировщика (planner) и исполнителя (worker); по умолчанию включены
              оба. Изменения применяются со следующего цикла без пересоздания агента. При отключении соответствующий
              агент не получает эти ограничения.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="inject-planner" className="text-sm font-normal text-muted-foreground">
                Передавать планировщику (planner){injectPlanner ? " · Включено" : " · Отключено"}
              </Label>
              <Switch
                id="inject-planner"
                checked={injectPlanner}
                disabled={!loaded}
                onCheckedChange={toggleInjectPlanner}
              />
            </div>
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="inject-worker" className="text-sm font-normal text-muted-foreground">
                Передавать исполнителю (worker){injectWorker ? " · Включено" : " · Отключено"}
              </Label>
              <Switch
                id="inject-worker"
                checked={injectWorker}
                disabled={!loaded}
                onCheckedChange={toggleInjectWorker}
              />
            </div>
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <FlaskConicalIcon className="size-4" />
              Экспериментальная функция
            </CardTitle>
            <CardDescription>
              Экспериментальный механизм, по умолчанию выключен. Может изменить поведение агента или стабильность.
              <br />
              <b>Сжатие контекста noa</b>: модель сама сжимает длинную историю (norma v0.4.0). Четыре типа агентов (
              <b>планировщик / исполнитель / основной агент / чат</b>) передают управление контекстом noa вместо
              встроенного сжатия. Оригиналы сохраняются в рабочем каталоге задачи. Применяется к новым запускам без
              пересоздания агентов; отключение возвращает встроенное сжатие.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex items-center justify-between gap-4">
            <Label htmlFor="noa-compaction" className="text-sm font-normal text-muted-foreground">
              Сжатие контекста noa{noaCompaction ? " · Включено" : " · Отключено"}
            </Label>
            <Switch
              id="noa-compaction"
              checked={noaCompaction}
              disabled={!loaded}
              onCheckedChange={toggleNoaCompaction}
            />
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <SearchIcon className="size-4" />
              Поиск в интернете
            </CardTitle>
            <CardDescription>
              Поиск управляется общим переключателем и настройками источника. После включения разреши web_search в
              настройках нужного агента. Инструмент возвращает заголовки, ссылки и краткие описания; содержимое страниц
              получает WebFetch. Поиск не зависит от записи трафика и использует отдельный прокси.
              <br />
              Источники: DuckDuckGo (ddgs) без ключа, Brave или Tavily с ключом API, SearXNG через JSON API вашего
              экземпляра, DeepSeek с текущей конфигурацией LLM. Общий выключатель запрещает поиск всем агентам.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="web-search" className="text-sm font-normal text-muted-foreground">
                {webSearch
                  ? "Включено глобально · можно включать у отдельных агентов"
                  : "Выключено · поиск недоступен агентам"}
              </Label>
              <Switch
                id="web-search"
                checked={webSearch}
                disabled={!loaded || saving}
                onCheckedChange={(v) => {
                  setWebSearch(v); // optimistic
                  saveWebSearch({ web_search_enabled: v });
                }}
              />
            </div>

            {webSearch && (
              <div className="flex items-center justify-between gap-4">
                <Label className="text-sm font-normal text-muted-foreground">Источник поиска</Label>
                <Select
                  value={backend}
                  disabled={!loaded || saving}
                  onValueChange={(v) => {
                    setBackend(v); // optimistic
                    saveWebSearch({ web_search_backend: v });
                  }}
                >
                  <SelectTrigger className="w-48 shrink-0">
                    <SelectValue placeholder="Выбрать источник" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="ddgs">DuckDuckGo (ddgs · бесплатно, без ключа)</SelectItem>
                    <SelectItem value="brave-free">Brave (бесплатный тариф · нужен ключ)</SelectItem>
                    <SelectItem value="tavily">Tavily (нужен ключ)</SelectItem>
                    <SelectItem value="searxng">SearXNG (свой сервер · без ключа)</SelectItem>
                    <SelectItem value="deepseek">DeepSeek (официальный)</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            )}

            {webSearch && backend === "searxng" && (
              <div className="flex flex-col gap-2">
                <Label htmlFor="searxng-url" className="text-sm font-normal text-muted-foreground">
                  URL экземпляра SearXNG
                </Label>
                <div className="flex items-center gap-2">
                  <Input
                    id="searxng-url"
                    type="url"
                    autoComplete="url"
                    placeholder="http://127.0.0.1:8080"
                    value={searxngURL}
                    disabled={!loaded || savingSearXNGURL}
                    onChange={(e) => setSearXNGURL(e.target.value)}
                  />
                  <Button type="button" onClick={saveSearXNGURL} disabled={!loaded || savingSearXNGURL}>
                    Сохранить
                  </Button>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Укажите корень экземпляра или полный адрес /search. Пустое значение восстанавливает
                  http://127.0.0.1:8080. В настройках SearXNG разрешите JSON: search.formats должен включать html и
                  json.
                </p>
              </div>
            )}

            {webSearch && backend === "deepseek" && (
              <div className="border-border/60 bg-muted/30 flex flex-col gap-2 rounded-md border p-3">
                <p className="text-sm font-medium">Поиск официального API DeepSeek</p>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Источник используется напрямую<b>Текущая конфигурация Active LLM</b>. Поэтому
                  <b>Только официальные модели DeepSeek</b>, и эта конфигурация <b>Требуется протокол anthropic</b>—
                  OpenAI-совместимый API DeepSeek не поддерживает серверный поиск. После смены конфигурации LLM источник
                  может стать недоступен.
                </p>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  В отличие от других источников поиск выполняет <b>Выполняется на сервере DeepSeek</b>: поиск требует
                  дополнительного вызова модели и расхода токенов; запрос<b>Без указанного выше исходящего прокси</b>,
                  также <b>Не записывается в журнал трафика</b>; результат<b>Только заголовок и ссылка</b>
                  (без описания). Содержимое при необходимости получает WebFetch.
                </p>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Проверьте соответствие условиям самостоятельно; система не блокирует выбор. «Проверить поиск»
                  выполняет пробный запрос.
                </p>
              </div>
            )}

            {webSearch && backend === "brave-free" && (
              <div className="flex flex-col gap-2">
                <Label htmlFor="brave-key" className="text-sm font-normal text-muted-foreground">
                  Brave Search API Key
                  {braveKeySet && <span className="ml-2 text-xs text-emerald-500">Настроено</span>}
                </Label>
                <div className="flex items-center gap-2">
                  <Input
                    id="brave-key"
                    type="password"
                    autoComplete="off"
                    placeholder={
                      braveKeySet ? "Настроено (оставьте пустым, чтобы сохранить)" : "Введите ключ API Brave"
                    }
                    value={braveKeyInput}
                    disabled={!loaded || savingKey}
                    onChange={(e) => setBraveKeyInput(e.target.value)}
                  />
                  <Button
                    type="button"
                    onClick={saveBraveKey}
                    disabled={!loaded || savingKey || braveKeyInput.trim() === ""}
                  >
                    Сохранить
                  </Button>
                </div>
                {braveNeedsKey && (
                  <p className="text-xs text-amber-500">
                    Brave выбран, но ключ не задан. Поиск включится после сохранения ключа.
                  </p>
                )}
                <p className="text-muted-foreground text-xs">
                  Указанный лимит бесплатного тарифа — около 2000 запросов в месяц. Ключ: https://brave.com/search/api/.
                </p>
              </div>
            )}

            {webSearch && backend === "tavily" && (
              <div className="flex flex-col gap-2">
                <Label htmlFor="tavily-key" className="text-sm font-normal text-muted-foreground">
                  Tavily Search API Key
                  {tavilyKeySet && <span className="ml-2 text-xs text-emerald-500">Настроено</span>}
                </Label>
                <div className="flex items-center gap-2">
                  <Input
                    id="tavily-key"
                    type="password"
                    autoComplete="off"
                    placeholder={
                      tavilyKeySet ? "Настроено (оставьте пустым, чтобы сохранить)" : "Введите ключ API Tavily (tvly-…)"
                    }
                    value={tavilyKeyInput}
                    disabled={!loaded || savingTavilyKey}
                    onChange={(e) => setTavilyKeyInput(e.target.value)}
                  />
                  <Button
                    type="button"
                    onClick={saveTavilyKey}
                    disabled={!loaded || savingTavilyKey || tavilyKeyInput.trim() === ""}
                  >
                    Сохранить
                  </Button>
                </div>
                {webSearch && backend === "tavily" && !tavilyKeySet && (
                  <p className="text-xs text-amber-500">
                    Tavily выбран, но ключ не задан. Поиск включится после сохранения ключа.
                  </p>
                )}
                <p className="text-muted-foreground text-xs">
                  Получите ключ API при регистрации на https://tavily.com.
                </p>
              </div>
            )}

            {webSearch && (
              <div className="flex flex-col gap-2">
                <Label htmlFor="ws-proxy" className="text-sm font-normal text-muted-foreground">
                  Исходящий прокси (необязательно)
                </Label>
                <div className="flex items-center gap-2">
                  <Input
                    id="ws-proxy"
                    autoComplete="off"
                    placeholder="http://host:port или socks5://host:port (пусто — напрямую)"
                    value={proxyInput}
                    disabled={!loaded || savingProxy}
                    onChange={(e) => setProxyInput(e.target.value)}
                  />
                  <Button type="button" onClick={saveProxy} disabled={!loaded || savingProxy}>
                    Сохранить
                  </Button>
                </div>
                <p className="text-muted-foreground text-xs">
                  Отдельный прокси только для сервиса поиска (VPN/SOCKS). Независим от записывающего MITM-прокси;
                  помогает при сетевой недоступности.
                </p>
              </div>
            )}

            {webSearch && (
              <div className="flex items-center justify-between gap-4 border-t pt-4">
                <p className="text-muted-foreground text-xs">
                  Выполнить поиск «test» с текущим источником, прокси и ключом для проверки доступности.
                </p>
                <Button
                  type="button"
                  variant="outline"
                  onClick={runTest}
                  disabled={!loaded || testing}
                  className="shrink-0"
                >
                  {testing ? "Проверка…" : "Проверить поиск"}
                </Button>
              </div>
            )}
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <RadioTowerIcon className="size-4" />
              Скриптовые инструменты · интерпретатор Python
            </CardTitle>
            <CardDescription>
              Пользовательский <b>script</b> использует этот Python. При запуске он определяется автоматически (сначала
              python3). Можно задать абсолютный путь к venv или нужной версии; пусто — автоопределение.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex items-center gap-2">
              <Input
                className="font-mono text-sm"
                placeholder="/usr/bin/python3 (пусто — автоопределение)"
                value={pyInterp}
                disabled={!loaded || saving}
                onChange={(e) => setPyInterp(e.target.value)}
              />
              <Button variant="outline" onClick={detectPython} disabled={!loaded || saving}>
                Проверить повторно
              </Button>
              <Button onClick={savePython} disabled={!loaded || saving}>
                Сохранить
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <CpuIcon className="size-4" />
              Параллельность · число исполнителей
            </CardTitle>
            <CardDescription>
              Число параллельных исполнителей на задачу, по умолчанию 3. Большее значение увеличивает число проверок и
              расход ресурсов. Изменение применяется к новым запускам; текущие задачи сохраняют прежнее значение.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex items-center gap-2">
              <Input
                type="number"
                min={1}
                className="w-32 font-mono text-sm"
                placeholder="3"
                value={workers}
                disabled={!loaded || savingWorkers}
                onChange={(e) => setWorkers(e.target.value)}
              />
              <Button onClick={saveWorkers} disabled={!loaded || savingWorkers}>
                Сохранить
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <ScanTextIcon className="size-4" />
              Распознавание капчи по изображению
            </CardTitle>
            <CardDescription>
              Даёт агентам инструмент <code className="font-mono">captcha_solve</code>: скриншот капчи уходит в
              мультимодальную модель, ответ возвращается текстом, агент сам подставляет его в форму. Нужен профиль LLM с
              поддержкой изображений — текстовые модели (например, DeepSeek Chat) вернут ошибку. Интерактивные челленджи
              (слайдер, «выберите все картинки», Turnstile) так не проходятся: для них нужен человек и
              windows-computer-use.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="captcha-solver-enabled" className="text-sm font-normal text-muted-foreground">
                Разрешить агентам распознавать капчу
              </Label>
              <Switch
                id="captcha-solver-enabled"
                checked={captchaSolver}
                disabled={!loaded || savingCaptcha}
                onCheckedChange={toggleCaptcha}
              />
            </div>
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="captcha-vision-profile" className="text-sm font-normal text-muted-foreground">
                Профиль LLM для изображений
              </Label>
              <Select
                value={String(captchaProfile)}
                onValueChange={(v) => saveCaptchaProfile(Number(v))}
                disabled={!loaded || savingCaptcha || !captchaSolver}
              >
                <SelectTrigger id="captcha-vision-profile" className="w-72">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">Активный профиль</SelectItem>
                  {captchaProfiles.map((p) => (
                    <SelectItem key={p.id} value={String(p.id)}>
                      {p.name} · {p.model}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <p className="text-xs text-muted-foreground">
              Распознавание идёт отдельным вызовом и расходует токены выбранного профиля; результат и ошибки видны в
              «Система» → «Журнал». Инструмент ничего не вводит и не нажимает: агент подставляет распознанный текст сам
              и проверяет, что капча принята.
            </p>
          </CardContent>
        </Card>
        <Card className="mb-4 break-inside-avoid md:mb-6">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <KeyboardIcon className="size-4" />
              Клавиши отправки сообщения
            </CardTitle>
            <CardDescription>
              Общая настройка поля ввода в чатах и сеансах основного агента. Применяется сразу и хранится только в этом
              браузере. После смены браузера или очистки данных сайта её нужно настроить заново.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex items-center justify-between gap-4">
            <Label htmlFor="chat-send-mode" className="text-sm font-normal text-muted-foreground">
              Способ отправки
            </Label>
            <Select value={sendMode} onValueChange={(v) => setChatSendMode(v as ChatSendMode)}>
              <SelectTrigger id="chat-send-mode" className="w-72">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {CHAT_SEND_MODE_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
