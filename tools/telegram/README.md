# Telegram: тестирование ботов и Mini App

Подсистема даёт агенту канал в Telegram и два инструмента: инвентарь бота через Bot
API и проверку авторизации Mini App (`initData`). Всё, что нужно для
автоматизированного теста бота и его веб-приложения, кроме автоматизации личного
аккаунта — сознательно.

## Что это даёт

- **Подключение бота** по токену от @BotFather («Система» → «Telegram»), с
  проверкой `getMe`, кэшем `@username` и необязательным прокси для
  `api.telegram.org`.
- **`tg_api`** — любой метод Bot API: `getMe`, `getWebhookInfo`, `getMyCommands`,
  `getUpdates`, `getChat`, `getChatMember`, `sendMessage`, `setWebhook`,
  `deleteWebhook`, `getFile`. Ответ — чистый JSON из Telegram.
- **`tg_initdata`** — работа с подписью Mini App:
  - `build` — валидный `initData` для указанного `user_id` плюс готовый фрагмент
    `#tgWebAppData=…` для Playwright;
  - `variants` — валидный набор и битые варианты с объяснением, что каждый из них
    проверяет (подпись, свежесть, привязка к боту, идентичность);
  - `validate` — разбор присланной строки: подпись, срок, пользователь, причина.
- **Навык `telegram-bot-pentest`** — методика: инвентарь, что искать в боте,
  прогон вариантов `initData` по API Mini App, диалог с целевым ботом.

## Как это устроено

| Файл | Что сделано |
|---|---|
| `source/telegram/telegram.go` | Bot API клиент: generic `Call`, `GetMe`, типизированные ошибки, редирект токена из ошибок, проверка имени метода, лимит ответа 8 МБ, прокси http/https/socks5 |
| `source/telegram/initdata.go` | HMAC-SHA256-подпись `initData` по схеме Telegram (`WebAppData` → bot token), проверка подписи/срока, `MintVariants` |
| `source/telegram/telegram_test.go` | 11 тестов: вектор подписи, посчитанный **независимой реализацией (Python)**, тамперинг, срок, варианты, ошибки API, инъекция пути, редирект токена |
| `source/db/telegram.go`, `schema.sql` | таблица `telegram_connections` (токен — секрет, наружу не отдаётся), CRUD, `getMe`-кэш, идемпотентная миграция |
| `source/server/telegram.go` | API `/api/telegram/connections*`, инструменты `tg_api`/`tg_initdata`, сид в `tools` с привязкой к worker/mainagent/auto/pentest |
| `source/web/src/app/(main)/system/telegram/page.tsx` | страница подключений: список, добавление с проверкой, тест, удаление, переключатель |
| `source/navigation/sidebar/sidebar-items.ts` | пункт «Telegram» в разделе «Система» |
| `skills/telegram-bot-pentest/SKILL.md` | методика тестирования бота и Mini App |

Инструменты появляются у агентов только когда есть хотя бы одно подключение.

## Как тестировать Mini App

1. Подключите бота, который владеет Mini App (нужен именно его токен: подпись
   считается от него).
2. `tg_initdata(mode="variants", user_id=<тестовый id>)` → набор вариантов.
3. Прогоняйте их по защищённым эндпоинтам API Mini App, по одному на запрос.
   `200` на `tampered_user`, `no_hash`, `wrong_bot` или `expired` — находка с
   воспроизводимым PoC.
4. `tg_initdata(mode="build", …)` → откройте приложение в Playwright с полученным
   `#tgWebAppData=…` и тестируйте его как обычное веб-приложение: IDOR, CORS,
   секреты в бандле (зашитый bot token = полный контроль над ботом), rate limit.
5. Доказательства — через записанный трафик ARTEX (`traffic_search`/`traffic_get`).

## Как тестировать самого бота

- `tg_api(method="getWebhookInfo")` — открытый webhook, `http://`, чужой домен,
  **отсутствие `secret_token`** (тогда можно подделать апдейт от имени Telegram).
- `tg_api(method="getMyCommands")` — команды с админ-функциями, проверка прав.
- `tg_api(method="getUpdates")` — кто и что пишет боту, утечки в ответах.
- Диалог с ботом — официальный веб-клиент в Playwright с постоянным профилем
  (один ручной вход) или `windows-computer-use` на десктопном клиенте.

## Чего нет и почему

- **Нет MTProto-автоматизации личного аккаунта.** Программное управление
  аккаунтом нарушает ToS Telegram, ведёт к бану и не нужно в отчёте: диалог идёт
  через официальный клиент под управлением агента, а не через поддельный API.
- **Нет брутфорса токенов и перебора чужих ботов.** Токен либо тестовый свой, либо
  найденная утечка (это находка, а не разрешение).
- **Нет внешних сервисов «накрутки» активности** — по тем же причинам.

## Проверено

- `go test ./telegram/` — 11 тестов, включая сверку подписи с независимой
  реализацией (Python `hmac`): `109ca0d4…` для фиксированного вектора.
- `go build` (embedui) — собирается; `go vet ./server/ ./telegram/ ./db/` — чисто.
- `go test ./server -run Captcha`, `go test ./agent` — прежние наборы проходят.
- `tsc --noEmit` — чисто; статический экспорт 31 страницы, маршрут
  `/system/telegram` присутствует; строки `tg_api`, `tg_initdata`,
  `telegram_connections`, `tgWebAppData` есть в собранном бинарнике.
- Запуск с PostgreSQL не проверялся: Docker в этой среде не стартует. Таблица
  создаётся идемпотентно при первом старте.

## Откат

```powershell
Copy-Item tools\telegram\backup\artex.exe.original artex.exe -Force
```

Предыдущий бинарник — сборка с `Read`-изображениями (хэш в `verification.json`).
Таблица `telegram_connections` остаётся, но старым кодом не читается.
