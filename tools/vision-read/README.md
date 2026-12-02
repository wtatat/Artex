# Изображения для агентов: Read отдаёт картинку модели

Почему: `Read` отвечал на любой бинарный файл строкой `[binary file … not shown]`.
Изображения — тоже бинарные, поэтому **модель с поддержкой зрения никогда не
получала картинку**: в истории оставались имя и размер файла, и агент шёл в OCR
(`captcha_solve`), хотя мог просто посмотреть. По логам это видно так: 8 сессий с
обращением к OCR без изображения, в 10 вызовах OCR перед ним стоял ответ `Read`
про двоичный файл.

Теперь `Read` на PNG/JPEG/WEBP/GIF возвращает саму картинку блоком `image` — и
воркер, и планировщик, и основной агент, и чат видят скриншот.

## Что изменено

| Файл | Что сделано |
|---|---|
| `source/third_party/norma/tool/files.go` | `Read` распознаёт изображения по magic bytes, отдаёт `image`-блок + заголовок с форматом, размерами и весом; лимит 5 МБ с понятным сообщением; для профиля без зрения — текстовая заглушка с подсказкой про `captcha_solve` |
| `source/third_party/norma/tool/tool.go` | `ToolContext.Vision` — способность модели принимать изображения, доходит до каждого инструмента |
| `source/third_party/norma/harness/query.go`, `harness/tools.go` | `Input.Vision` → `ToolContext.Vision` (единственное место сборки контекста) |
| `source/third_party/norma/agentcore/agentcore.go` | `Options.Vision` → `Input.Vision` |
| `source/agent/vision.go` | новый: `ModelSeesImages` (эвристика по id модели) и `Config.VisionEnabled()` (явный режим профиля важнее эвристики) |
| `source/agent/provider.go` | `Config.Vision` — режим `""`/`on`/`off` из профиля |
| `source/agent/{worker,planner,mainagent,chat}.go` | `SetVision(fn)` + `Vision:` в `agentcore.Options`, по образцу `SetNonStreaming` |
| `source/db/schema.sql` | `llm_profiles.vision TEXT NOT NULL DEFAULT ''` + CHECK `('','on','off')`, идемпотентно |
| `source/db/config.go` | поле `Vision` в `LLMProfile`, в `profileCols`/`profileColsKey`, `scanProfile`, INSERT и оба UPDATE |
| `source/server/server.go`, `task_llm.go` | `cfg.Vision = p.Vision`; `visionResolver(cfg)` для чат-агентов; `taskLLMRuntime.vision()` — читает профиль, активный **сейчас** (при переключении цепочки способность меняется) |
| `source/server/server_mgmt.go` | нормализация `vision` перед записью (иначе CHECK дал бы 500) |
| `source/web/src/lib/{types,api}.ts` | `vision?: string` в `LLMProfile` и в payload сохранения |
| `source/web/src/app/(main)/system/llm/page.tsx` | в карточке профиля — «Изображения · зрение»: Авто / Включено / Выключено |
| `source/third_party/norma/tool/image_test.go` | новый: 7 тестов на изображения (блок, заглушка, лимит, бинарник, сигнатуры, размеры) |
| `source/agent/vision_test.go` | новый: эвристика по моделям и приоритет явного режима |
| `skills/captcha-handling/SKILL.md` (+ копия в `source/skills/`) | правило «сначала посмотри сам через Read, OCR — только для текстового профиля» |
| `README.md`, `source/README.md` | раздел «Изображения и зрение» |

## Как это работает

1. Профиль LLM: «Система» → «LLM» → профиль → «Изображения · зрение».
   - **Авто** (по умолчанию) — по идентификатору модели. Текстовыми считаются
     `deepseek-chat/reasoner/coder`, `deepseek-v3/r1`, `gpt-3.5`, `o1-mini`,
     `o1-preview`, `o3-mini`, `qwen*coder`, `codellama`, `llama-2`, `mixtral`,
     `gemma-2`, `phi-3`, `command-r`, `grok-beta` и подобные. Всё остальное —
     «видит», потому что задача фичи — дать модели смотреть.
   - **Включено** — принудительно, даже если id похож на текстовый (частый случай:
     шлюз отдаёт `deepseek-*`, но принимает изображения).
   - **Выключено** — для настоящих текстовых эндпоинтов.
2. `Read` на картинке: с «зрением» — `image`-блок; без — заглушка
   «Модель этого профиля не принимает изображения… вызови `captcha_solve`».
3. Размер: до 5 МБ (лимит Anthropic; base64 добавляет треть). Больше — сообщение с
   советом уменьшить файл или обрезать через `captcha_solve` с `crop`.
4. `captcha_solve` остался как резервный путь для текстовых профилей и для
   кроп-вырезки; в описании инструмента и в навыке это теперь первый шаг.

## Проверено

- `go build` (embedui) — собирается; `go vet ./server/ ./agent/ ./db/` — чисто.
- `go test ./third_party/norma/tool -run 'TestRead|TestImage'` — 10 тестов, включая
  7 новых (блок изображения, отсутствие блока без зрения, лимит, бинарник,
  сигнатуры, размеры).
- `go test ./harness ./agentcore` — без изменений в поведении.
- `go test ./agent -run TestVision` — эвристика и приоритет явного режима.
- `go test ./server -run Captcha` — 10 тестов предыдущей доработки проходят
  (описание `captcha_solve` обновлено, поведение то же).
- `npx tsc --noEmit`, статический экспорт (31 страница), строка «Изображения ·
  зрение» присутствует в собранном UI и в бинарнике.
- Запуск сервера с PostgreSQL не проверялся: Docker в этой среде не стартует.
  Миграция колонки идемпотентна (`ADD COLUMN IF NOT EXISTS`) и выполнится при
  первом запуске.

## Ограничения и что осталось

- Скриншоты из MCP (`windows-computer-use`) по-прежнему уходят модели всегда:
  для текстового профиля такой вызов вернёт 400 от API. Это поведение было и до
  правки; при необходимости его можно привязать к тому же `ToolContext.Vision`.
- Картинка попадает в историю сессии (JSONL-транскрипт) как base64 — так же, как
  скриншоты MCP. 10 МБ на сессию с несколькими снимками — нормальная цена.
- Автопонижения размера нет: уменьшать/обрезать должен агент (или `crop`).

## Откат

```powershell
Copy-Item tools\vision-read\backup\artex.exe.original artex.exe -Force
```

Предыдущий бинарник — сборка с распознаванием капчи (хэш в `verification.json`).
Колонка `vision` в базе остаётся, но без нового кода не читается и ничему не мешает.
