---
name: api-recon
description: Используй для сбора API, параметров, маршрутов и точек взаимодействия веб-приложения.
---

# API Recon — разведка интерфейсов

В пределах явно разрешённой области найди API сервера: пути, методы, параметры и ответы; маршруты приложения; элементы интерфейса, вызывающие запросы: вкладки, окна, операции с таблицами.

## Границы работы

Навык предназначен только для разведки API и параметров. Проверка и эксплуатация уязвимостей относятся к другим этапам.

| Область | Допустимо | Запрещено |
|---|---|---|
| Цель | Перечислять пути, методы, параметры, маршруты и элементы интерфейса | Проверять SQLi, XSS, обход прав, подбор паролей; проводить fuzzing уязвимостей, изменять запросы для атак или выполнять разрушительные действия |
| Авторизация | Hook и stub/mock для обхода проверки входа в клиентском интерфейсе | Запрашивать или угадывать учётные данные, отправлять настоящую форму входа, проходить OTP/OAuth |
| Выполнение | Подменять ответы без учётных данных, чтобы SPA отобразило оболочку после входа | Полагаться на действительную сессию сервера |

Для анализа без учётных данных на Phase 3 перехвати и подмени через preload.js/runtime_harvest.js ответы входа, прав и меню. Для бизнес-запросов возвращай структурно корректный mock с успешным кодом; данные могут быть пустыми. Это открывает страницы при отсутствии сервера или ответах 401 и позволяет записать исходящие XHR/fetch/WebSocket. Пустые таблицы и заглушки ожидаемы и не дают основания переходить к настоящему входу или проверке уязвимостей. Записывай исходящие запросы: важно, какие API вызывает клиент.

| Запрещённый шаг | Правильное действие |
|---|---|
| До завершения Phase 1 извлекать API через grep/curl/Read из основного index-*.js | Запустить OUTDIR/harvest_static.py |
| Писать extract_apis.py вместо harvest | Изменить копию harvest и повторить запуск |
| Повторять неудачную команду два раза и более | Проверить tool_logs, изменить harvest или открыть reference |
| Пропускать контрольные этапы A/B и запускать исходные scripts/ | Скопировать скрипты в OUTDIR и адаптировать |
| Получать реальные данные через обход прав или инъекции вместо stub | Записывать только исходящие запросы |
| Удалять данные, экспортировать конфиденциальные сведения, выполнять массовую запись | Соблюдать те же ограничения при кликах coverage |
| Заявлять полное покрытие без runtime и динамического обхода | Выполнить критерии завершения либо указать ограничения |
| Заявлять все параметры без матрицы действий и сравнения образцов | Выполнить Phase 3b и Phase 5 |
| Считать поле обязательным по одному образцу | Сравнить образцы, правила проверки или ошибки |

## Слои и режимы

| Слой | Результат | Ограничения |
|---|---|---|
| Статика: JS bundle | Пути API, черновик маршрутов, кандидаты полей | Не определяет HTTP-метод; параметры требуют Phase 1b; динамические URL могут отсутствовать |
| Runtime | Методы, тела, ответы, динамические URL, WS/SSE | Запросы появляются после отображения страниц; один образец не определяет обязательность |

| Режим | Средство | Назначение |
|---|---|---|
| depth | runtime_harvest.js, Puppeteer | Воспроизводимый пакетный обход, методы, параметры, ответы, WS/SSE |
| coverage | Браузер и preload.js | Более глубокое покрытие через вкладки, окна и таблицы |
| both | Сначала depth, затем coverage | Максимальное покрытие с большим временем выполнения |

Пути извлекай harvest и регулярными выражениями. Параметры исследуй через окно вокруг известного пути, цепочку формы и запроса, сравнение образцов и ошибки. Универсального скрипта для параметров нет. Примеры — [reference.md](reference.md), раздел J.

## Критерии завершения

- Статика: api_static.txt, routes.txt и js/.
- Выполнен depth или coverage; coverage/both включает действующий hook и динамический обход.
- Бизнес-маршруты открывают приложение, а не /login; учитывай hash.
- Coverage/both: выполнена матрица параметров, есть param_samples.json; Phase 5 даёт params_merged.json.
- При пустых модулях выполнен Phase 4 и повторён Phase 3 до появления API модулей, а не только locale/bootstrap.
- Готовы все результаты Phase 5, все сервисы и эндпоинты записаны через insert_assets без пропусков.

## Скрипты и контрольные этапы

scripts/ содержит шаблоны. Прочитай их, скопируй в OUTDIR (например, recon/), адаптируй и запиши CHANGES.md. Не запускай оригиналы как окончательное решение. Неподходящий шаблон можно переписать, используя его структуру.

| Этап | Когда | Копии и проверки |
|---|---|---|
| A: статика | После Phase 0, до первого harvest/spider | harvest_static.py/spider_mpa.py. Обычно regex подходит. При несовпадении проверь API, manifest, webpack/Vite publicPath, MPA exclude/cookie |
| B: runtime | После Phase 2, до depth/coverage | runtime_harvest.js/preload.js/config.json. Проверь ключи Cookie/localStorage, успех neutralize, stubs, regex входа, префиксы API, hash/history |

Порядок SPA обязателен: после Phase 0 и подготовки копии следующая команда Bash запускает `python3 OUTDIR/harvest_static.py <URL> OUTDIR`. Не начинай с curl/grep/Read основного bundle. Проверь результат через wc -l; при 404 исправь harvest и повтори. Только с Phase 1b применяй grep к OUTDIR/js/*.js. Для MPA следующая команда после Phase 0 — `python3 OUTDIR/spider_mpa.py ...`.

Не помещай index-*.js более 100 КБ в контекст через Read/grep: обрабатывай скриптами. Ограничивай grep через `| head -20` или `-m 5`; сохраняй сводки путей, не фрагменты bundle. Проверяй количество через wc -l и ls | wc -l, не читай весь каталог. Предварительная проверка regex необязательна, допускается один раз по HTML или chunk не более 50 КБ. Основной результат получает harvest. Не копируй reference целиком в контекст.

## Порядок этапов

Phase 0 → A → Phase 1 → Phase 1b → Phase 2 → B → Phase 3 → при необходимости Phase 4 и повтор Phase 3 → Phase 5. Заверши предыдущий этап перед следующим.

## Phase 0 — классификация

Получи входной HTML и создай OUTDIR, не изменяя scripts/ внутри навыка. SPA: пустая оболочка, div id=app и chunks — этапы 1–5. MPA: SSR, формы, отсутствует bundle с API — после A:

```bash
python3 recon/spider_mpa.py <BASE_URL> <OUTDIR> [--cookie "session=..."] [--max 300] [--depth 5] [--exclude "logout|delete|destroy"]
```

Результат: forms.txt, links.txt, api_inline.txt. Если форм почти нет и это SPA, переходи к Phase 1.

## Phase 1 — статический сбор

```bash
python3 recon/harvest_static.py <BASE_URL> <OUTDIR>
wc -l OUTDIR/api_static.txt OUTDIR/routes.txt
ls OUTDIR/js | wc -l
```

Harvest разбирает script из HTML, webpack/Vite manifest, скачивает lazy chunks и создаёт js/, api_static.txt, routes.txt, chunkmap.txt. Сравни число chunks с manifest. При 404 исправь копию и повтори, не скачивай chunks вручную. Если API мало, расширь regex и повтори.

### Phase 1b — восстановление параметров

Для важных API установи имя поля, место передачи, предполагаемый тип, обязательность, образец и уверенность.

| Передача | Где искать |
|---|---|
| REST JSON | body/query, params/data/body возле пути |
| GraphQL | variables, gql-шаблон, $page: Int |
| Form | form, urlencoded, FormData |
| Файлы | multipart, FormData.append |
| Путь | /user/:id, useParams, $route.params |
| Шифрование/подпись | sign/data, аргументы функции шифрования; reference D |

Отметь transport: query/json/form/graphql/encrypted.

```bash
grep -n '"/api/user/list"' OUTDIR/js/*.js | head -20
grep -rhoaE '.{0,120}("/api[^"]+").{0,200}' OUTDIR/js/*.js | head -20
grep -rhoaE '(params|data|body|payload)\s*:\s*\{' OUTDIR/js/*.js | head -20
```

Расширяй окно вокруг пути до объекта запроса. В axios ищи data/params; в request — поля перехватчика; в OpenAPI — сигнатуры; в React Query/SWR — второй аргумент hook; в Vue — аргументы composable. Подсказки типов: yup/zod/rules, Form.Item name=, Swagger.

Результат param_candidates.json: `{path,fields[],source:"static-callsite",confidence}`. Проследи поле формы → onFinish/handleSubmit → transform → API payload. Таблица: getFieldsValue → params; маршрут: :id/?tab=; перехватчик: tenantId/пагинация/sign; select: options/enum. Стек fetch/XHR.send помогает найти сборку.

Ответь: где собирается payload, какие required/pattern/enum действуют, где передаются поля — path/query/body/multipart/headers. Это отличается от трёх проверок авторизации Phase 2. Обязательность и зависимости подтверждай матрицей Phase 3 и сравнением/ошибками Phase 5.

## Phase 2 — три проверки авторизации

Ограниченный grep по OUTDIR/js; выводы запиши в config.json.

| Проверка | Вопрос | Признаки |
|---|---|---|
| Отображение | Как клиент определяет вход? | isLogin, getToken, Cookie/localStorage |
| Перехватчик | Что перенаправляет на /login? | response_code, errno, axios interceptor |
| Содержимое | Откуда меню и права? | menu, permission, role, acl, routes |

Название ключа localStorage не является учётными данными: проверь цепочку chunk/запроса. Затем выполни B и настрой config.json/runtime_harvest.js/preload.js.

Необязательный Phase 2b: recordDetail:true → __API_RECON_DETAIL__; observe.xhrHeaders:true → заголовки; extractUrlsFromResponse:true → вложенные API; observe.storageReads/cookieReads:true → уточнение config; neutralizeVueRouter:true → __API_RECON_ROUTES__. На каждом проходе coverage выгружай __API_RECON_LOG__, __API_RECON_DETAIL__, __API_RECON_ROUTES__, __API_RECON_OBSERVE__.

## Phase 3 — динамический сбор

После B задай runtimeMode depth/coverage/both. Соблюдай границы и mock без учётных данных.

| Слой | Назначение |
|---|---|
| L1 | Точная подмена auth/прав/bootstrap для первой страницы |
| L2 | Успешный код вместо кода отсутствия входа в JSON |
| L3 | Пустой успешный ответ для остальных /api, чтобы интерфейс отобразился |

Depth: fake auth, forward, stubs, обход routes с hash/history, результат runtime_api.json. Coverage: внедри preload.js при document-start через CDP addScriptToEvaluateOnNewDocument или Userscript. Проверь window.__API_RECON_PRELOAD__ и отсутствие возврата бизнес-маршрутов на /login.

```bash
cd recon && npm install
node runtime_harvest.js config.json
```

### Phase 3b — coverage и матрица параметров

1. Открой каждый пункт навигации, ожидая сеть 1–3 секунды.
2. Переключи вкладки role=tab/.ant-tabs-tab.
3. Открой просмотр/редактирование/подробности первой строки таблицы.
4. Проверь фильтр, создание и другие действия панели, соблюдая запрет необратимого удаления, конфиденциального экспорта и записи.
5. После каждого модуля объединяй API и маршруты.
6. Для SPA допустим контролируемый pushState по непокрытым routes.txt; для MPA запрещён.

Для каждого модуля сравни образцы: первая страница (пагинация/фильтры), поиск (keyword/filter), расширенные фильтры (optional), создание/редактирование (entity), массовые действия/сортировка (ids[], exportType, sortField). Подмена ответов сохраняет достоверность исходящих body/headers.

Результат: scan_raw.json, param_samples.json, api_detail.json. Vue: neutralizeVueRouter и document-start preload. React: routes.txt, клики и pushState. Both: сначала depth, затем coverage.

## Phase 4 — восстановление дерева прав

Если модуль пуст или каждый маршрут вызывает только bootstrap/locale, проверь содержимое. Оболочка подтверждает только первые две проверки; неполная панель означает неверную структуру stub/коды прав; одинаковые редкие API — непройденный v-if permission; короткий routes.txt требует дополнения из auth-модуля.

```bash
grep -rhoaE '"/api[^"]*(permission|perm|role|menu|acl)[^"]*"' OUTDIR/js/*.js | sort -u | head -30
grep -rhoaE 'userRouteAuth|getResultTree|routeMap|routeLink|menuList|authList' OUTDIR/js/*.js | head -20
python3 recon/extract_route_map.py recon/js recon/
python3 recon/build_perm_tree.py recon/js recon/ --config recon/config.json
```

Цепочка: role_permissions (коды) + permissions/all (дерево) → getResultTree → userRouteAuth[CODE].url. Результаты: route_map.json, userRouteAuth.json, permissions_tree.json, *_stub.json, perm_codes_all.txt. Согласуй response_code с перехватчиком, коды с деревом, routes со всеми link из route_map. После обновления config повтори Phase 3. Для крупной SPA настрой waitUntil/routeTimeout/perRouteMs по reference A3/I.

## Phase 5 — объединение и отчёт

| Этап | Результат |
|---|---|
| 1 | js/, api_static.txt, routes.txt, chunkmap.txt |
| 1b | param_candidates.json |
| 2 | config.json |
| 3a | runtime_api.json, включая WS/SSE |
| 3b | param_samples.json, scan_raw.json, api_detail.json |
| 4, если нужен | route_map.json и файлы дерева прав |
| 5 | params_merged.json, api_merged.txt, site_map.json; все сервисы и эндпоинты в insert_assets |

api_merged.txt: `METHOD /path [params] [static|runtime|both]`. Объедини поля через сравнение param_samples; универсального скрипта нет. Уверенность по reference J7: высокая/средняя/низкая/требуется вызов.

В разрешённой области неполный запрос и ответ 400 могут уточнить required/enum. Это разведка параметров. Учитывай обёртку data, variables и bizData до шифрования. В отчёте укажи runtimeMode, число статических/динамических API, уверенность параметров, непокрытые модули, ограничения и изменения CHANGES.md. Через insert_assets зарегистрируй все обнаруженные сервисы и API-эндпоинты без пропусков.

```json
{
  "site": "https://example.com",
  "runtimeMode": "both",
  "appType": "vue-spa",
  "routeGuardStrategy": ["nav-neutralize", "L1-auth", "L2-patch", "forward"],
  "apisFromStatic": [],
  "apisFromRuntime": [],
  "apis": [],
  "params": [{"method":"POST","path":"/api/user/list","transport":"json","fields":[]}],
  "frontendRoutes": [],
  "routesVerifiedByClick": [],
  "featuresTriggered": [],
  "limitations": ""
}
```

Метод не зависит от webpack/Vite/Angular. Поддержаны REST/JSON, GraphQL, WebSocket/SSE; gRPC-web вне области. В SSR можно записать fetch, но RSC/Server Actions перечисляются неполно. JSVMP, WASM, строгие HMAC/mTLS и скрытые условные параметры требуют статики и описания ограничений. Отмечай поля как требующие вызова или недостижимые. Статика остаётся запасным источником при блокировке runtime.

Формулы, шаблоны, hook, диагностика и правила параметров: [reference.md](reference.md).
