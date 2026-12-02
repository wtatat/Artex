# api-recon — справочник

Формулы grep, шаблоны config.json и диагностика. Выполняй grep по js/. Однострочный bundle можно форматировать через js-beautify или sed; обычно достаточно ограниченного окна вокруг совпадения.

## Адаптация скриптов

Все файлы scripts/ — шаблоны. Перед выполнением адаптируй их к сайту и сохрани копии в рабочей папке, например recon/. Запиши изменения в отчёте.

| Файл | Проверки |
|---|---|
| harvest_static.py | Regex API, webpack/Vite manifest, publicPath микрофронтенда, повторы и параллелизм |
| runtime_harvest.js | Поля и успех neutralize, сопоставление/структура stub, источники routes, WS, waitUntil/routeTimeout/proxy |
| preload.js | loginPathRe, L1 stubs, neutralize.fields, apiPattern, L3, recordDetail, observe.*, neutralizeVueRouter |
| spider_mpa.py | exclude для разрушительных ссылок, cookie, depth/max, граница домена |
| extract_route_map.py | Regex routeMap/routeLink, имена KEY |
| build_perm_tree.py | userRouteAuth, ROOTS/PREFIX_PARENT, поля обёртки stub |
| config.json | Общая точка всех настроек сайта |

## A. Три проверки авторизации

### A1. Отображение: определение входа

```bash
grep -rhoaE '.{0,40}(isLogin|isAuthenticated|loggedIn|hasLogin|requireAuth)\b.{0,80}' js | head
grep -rhoaE 'function (getUser|getToken|getAuth)[0-9]?\([^)]*\)\{.{0,200}' js | head
grep -rhoaE '(localStorage|sessionStorage)\.getItem\("[^"]+"\)' js | sort -u
grep -rhoaE '(Cookies?|cookie)\.(get|load)\("[^"]+"\)' js | sort -u
grep -rhoaE '\batob\(|JSON\.parse\(|jwt|decode' js | head
```

Проследи `isLogin = f(getUser())` → `getUser = decode(storage.read(KEY))`. Определи ключ, контейнер Cookie/localStorage и кодировку.

| Кодировка | Значение в config |
|---|---|
| Строка, "1", token | anything-truthy |
| JSON.parse(x) | json:{"id":1,"username":"admin"} |
| JSON.parse(atob(x)) | b64json:{"id":1,"username":"admin"} |
| JWT | Неподписанный JWT/alg:none либо подпись ключом из bundle |
| SM2/AES/RSA | Найди встроенный ключ; подмена возможна, если клиенту достаточно декодируемого blob, иначе используй статику |

Запиши cookies/localStorage.

### A2. Перехватчик: перенаправление на /login

```bash
grep -rhoaE '.{0,60}(interceptors\.response|axios|request\.use).{0,120}' js | head
grep -rhoaE '.{0,40}(response_code|errcode|errno|\bcode\b|\bret\b|\bstatus\b)\s*[=!]==?\s*[\-0-9]{1,4}.{0,60}' js | head -20
grep -rhoaE '.{0,40}(未登录|请重新登录|登录已过期|unauthorized|登录失效|授权|token.{0,10}invalid).{0,40}' js | head
grep -rhoaE '.{0,30}(location\.href|router\.(push|replace)|navigate)\([^)]*login[^)]*\)' js | head
```

Определи имя поля, успешное значение (обычно 0/200) и ошибку, вызывающую перенаправление. Проверка с заведомо фиктивной сессией:

```bash
curl -sk -X POST -H 'Cookie: <fakekey>=junk' https://target/api/<protected> -d '{}' -H 'Content-Type: application/json'
```

Запиши neutralize.fields и neutralize.success.

### A3. Содержимое: меню и права

```bash
grep -rhoaE '"/api[^"]*(permission|perm|role|menu|acl|resource|nav)[^"]*"' js | sort -u
grep -rhoaE '.{0,30}(menus|permissions|menuList|routeList|authList|role_permissions)\b.{0,120}' js | head
grep -rhoaE 'userRouteAuth|getResultTree|routeMap|routeLink|hasPermission|checkAuth' js | head
grep -rhoaE '([A-Z_][A-Z0-9_]*):\{name:"[^"]*",link:"/[^"]+"\}' js | head
```

| Источник | Структура | Потребитель |
|---|---|---|
| role_permissions | permissions: string[], role_type | Маршруты и ACL кнопок |
| permissions/all | Дерево code, position, children | Боковая панель |
| userRouteAuth в bundle | CODE: {url,name?} | Код → маршрут |
| routeMap в bundle | KEY: {name,link} | Псевдонимы webpack, например o.DASHBOARD |

Проверь фильтрацию getResultTree(tree,permissions) и поля v-if/hasAuth(code). Для небольшого сайта создай подходящие stubs вручную. Если панель или модули пусты, восстанови полное дерево по разделу I.

## B. Шаблон config.json

```json
{
  "baseUrl": "https://target/",
  "runtimeMode": "both",
  "chromium": "/usr/bin/chromium",

  "cookies": [
    { "name": "auth", "value": "b64json:{\"id\":1,\"username\":\"admin\",\"role\":\"admin\",\"func\":{},\"permissions\":[\"*\"]}" }
  ],
  "localStorage": { "token": "faketoken", "isLogin": "1" },

  "neutralize": {
    "fields": ["response_code", "code", "errno", "ret", "status"],
    "success": 0,
    "flags": { "success": true, "message": "ok" }
  },
  "forward": true,
  "loginUrlPattern": "/login",
  "apiPattern": "/api/|/rest/|/graphql",

  "mockTier": "L1+L2",
  "recordDetail": true,
  "observe": {
    "storageReads": false,
    "cookieReads": false,
    "xhrHeaders": true
  },
  "neutralizeVueRouter": true,
  "stubs": [
    {
      "match": "permissions/all|/menu|role_permissions",
      "body": {
        "response_code": 0, "code": 0,
        "data": {
          "permissions": ["*"],
          "menus": [
            { "name": "dashboard", "path": "/dashboard", "show": true, "children": [] },
            { "name": "alert", "path": "/alert", "show": true, "children": [] }
          ]
        }
      }
    }
  ],

  "explore": {
    "clickTabs": true,
    "clickTables": true,
    "pushStateFallback": true,
    "maxMenuItems": 50
  },

  "routes": ["/dashboard", "/alert", "/asset", "/device", "/report", "/config", "/system"],
  "waitMs": 1500, "perRouteMs": 900, "headless": true,
  "waitUntil": "domcontentloaded",
  "routeTimeout": 12000,
  "proxy": "",

  "captureResponses": true, "recordWs": true, "respMax": 600
}
```

- runtimeMode: depth (Puppeteer), coverage (browser MCP), both.
- Префиксы cookies[].value: b64json — base64(JSON), json — исходный JSON, без префикса — буквальное значение.
- forward=true передаёт настоящие запросы и меняет коды ответов; false использует полностью локальные stubs.
- mockTier задаёт слои preload в coverage: L1+L2 или L1+L2+L3.
- routes берутся из routes.txt; после подмены меню harness добавляет ссылки a href.
- captureResponses/recordWs действуют только в depth.
- waitUntil: для большой SPA domcontentloaded, поскольку networkidle2 может зависнуть.
- routeTimeout: предел page.goto в миллисекундах.
- proxy: --proxy-server Puppeteer; возможны HTTP_PROXY/HTTPS_PROXY.

### B1. Две подмены: role_permissions и permissions/all

```json
"stubs": [
  {
    "match": "role_permissions",
    "body": {
      "response_code": 0,
      "data": {
        "permissions": ["MONITOR", "MONITOR_ALERT", "THREAT", "ASSETS_RISK"],
        "role_type": "SUPER_ADMIN"
      }
    }
  },
  {
    "match": "permissions/all",
    "body": {
      "response_code": 0,
      "data": [
        {
          "code": "MONITOR",
          "position": 1,
          "children": [
            { "code": "MONITOR_ALERT", "position": 1, "children": [] }
          ]
        }
      ]
    }
  }
]
```

Поля response_code/code/data должны соответствовать A2. permissions должны включать все конечные коды дерева.

## C. Настройка preload для coverage

Измени CONFIG в копии preload.js либо подставь его перед внедрением через CDP.

```javascript
const CONFIG = {
  loginPathRe: /\/(login|signin)(\/|$|\?)/i,
  mockTier: 'L1+L2',
  forward: true,
  recordDetail: true,
  extractUrlsFromResponse: true,
  neutralizeVueRouter: true,
  observe: { storageReads: false, cookieReads: false, xhrHeaders: true },
  neutralize: { fields: ['response_code', 'code'], success: 0 },
  stubs: [ /* как stubs в config.json */ ],
  apiPattern: /\/(api|apis|v\d+|dev|internal|graphql)\//i,
};
```

Проверь `window.__API_RECON_PRELOAD__ === true` и стабильный pathname. Выгрузка результатов:

```javascript
JSON.stringify({
  apis: [...window.__API_RECON_LOG__],
  detail: window.__API_RECON_DETAIL__,
  routes: [...(window.__API_RECON_ROUTES__ || [])],
  observe: window.__API_RECON_OBSERVE__,
}, null, 2)
```

## D. Возможности hook

| Возможность | Результат и поддержка |
|---|---|
| fetch/XHR.open | URL и метод; recordDetail, __API_RECON_LOG__ |
| XHR.setRequestHeader | Заголовки авторизации; observe.xhrHeaders |
| Чтение storage/cookie | Ключи сессии; необязательные observe.storageReads/cookieReads |
| Маршруты Vue | Загруженные маршруты __API_RECON_ROUTES__ |
| Проверки маршрутов Vue | Открытие модулей; neutralizeVueRouter и блокировка перехода на вход |
| React | Статика и клики; отдельного hook маршрутов нет |
| Переход страницы | Блокируется только путь входа, не бизнес-навигация |
| CryptoJS/SM | Автоматической поддержки нет: вручную перехвати аргументы шифрования |
| Защита от отладки | Требует ручной обработки; статический сбор доступен |

## E. Regex API при малом статическом результате

Расширь extract_endpoints в harvest_static.py либо примени:

```bash
grep -rhoaE '"/[a-z][A-Za-z0-9_/\-]{3,}"' js | sort -u
grep -rhoaE '/api/[a-zA-Z0-9_./-]+' js | sort -u
```

## F. Диагностика

| Признак | Действие |
|---|---|
| Мало статических API | Расширь regex из E |
| Chunks намного меньше manifest | Проверь CSS-only, отсутствующие chunks и повторы 404 |
| Runtime показывает вход | A1: ключ, контейнер, кодировка, domain |
| Оболочка есть, модуль пуст | A3: меню и точность routes |
| Только bootstrap/locale | I: полное дерево, обе подмены прав |
| Панель есть, дочерние страницы пусты | Промежуточные узлы дерева, соответствие userRouteAuth |
| Все API ведут на вход | Neutralize; для вложенных полей расширь walk |
| Нет WS-кадров | Подписка может требовать взаимодействия; увеличь perRouteMs |
| Ответы пусты | Реальные ответы доступны только при forward=true |
| Нет Chromium | Установи его либо задай config.chromium/CHROMIUM |
| Mock не предотвращает вход | Hook внедрён поздно или нет location.href setter; document-start |
| Все списки пусты | Для L3 это ожидаемо; продолжай вкладки/настройки/подробности |
| Redux action принят за маршрут | Исключи внутренние get/set/change/clear/toggle/upload |
| Vue возвращается на вход | Document-start; при neutralizeVueRouter=false проверь guards вручную |
| URL в ответе отсутствует в журнале | extractUrlsFromResponse либо извлечение из DETAIL |
| Неизвестен заголовок авторизации | observe.xhrHeaders или DevTools |
| Медленный runtime/тайм-аут | domcontentloaded, меньший routeTimeout, избегай networkidle2 |
| Ошибка прокси | proxy/окружение и одинаковые порты для Puppeteer/curl |

## G. Цели со строгими проверками

Подписанные сервером cookie или неподменяемое серверное меню могут блокировать runtime в оболочке. Статика всё ещё перечисляет пути. Если разрешённая область включает использование предоставленной настоящей сессии, тот же harness с forward=true и без neutralize записывает реальные методы, параметры и ответы. Соблюдай ограничения основного SKILL.md; не запрашивай и не подбирай учётные данные.

## H. Список действий

1. Подтверди разрешённую область.
2. Прочитай, адаптируй и запусти harvest; проверь api_static/routes.
3. Phase 1b: окно вокруг пути и цепочка формы → param_candidates.
4. Исследуй A1–A3 и запиши config.
5. Прочитай и адаптируй runtime_harvest/preload.
6. Depth: npm install и запуск адаптированного harness.
7. Coverage/both: document-start, динамический обход и матрица параметров.
8. При пустых модулях: I, исправление stubs, повтор.
9. Сравнение образцов и ошибок → params_merged.
10. Объедини site_map/api_merged, опиши покрытие, пробелы и изменения.

## I. Восстановление дерева прав

Используй, когда простая подмена menus:[{path,show:true}] не монтирует дочерние модули.

### I1. Найди auth-модуль

```bash
grep -l 'userRouteAuth' js/*.js
grep -l 'routeMap\|routeLink' js/*.js
grep -rhoaE 'getResultTree|role_permissions|permissions/all' js | head
```

Запиши путь API прав, поля ответа и имя chunk-потребителя.

### I2. Извлеки routeMap

```bash
python3 scripts/extract_route_map.py recon/js recon/
```

Если нет шаблона routeMap, расширь regex extract_route_map.py или используй:

```bash
grep -rhoaE '([A-Z_][A-Z0-9_]*):\{name:"[^"]*",link:"/[^"]+"\}' js | head -20
```

### I3. Построй дерево и stubs

```bash
python3 scripts/build_perm_tree.py recon/js recon/ --config recon/config.json
```

Скрипт разбирает userRouteAuth, включая псевдонимы webpack вроде He=o.DASHBOARD, разрешает их через route_map, определяет родителей по префиксам MONITOR_ALERT→MONITOR, создаёт permissions_tree/permissions_all_stub/role_permissions_stub. С --config обновляет stubs и routes.

Настрой DEFAULT_ROOTS (верхние модули), DEFAULT_PREFIX_PARENT (префикс→родитель), DEFAULT_EXTRA_PARENT (связи без общего префикса).

### I4. Проверь согласованность

```bash
wc -l recon/perm_codes_all.txt
python3 -c "import json; m=json.load(open('recon/route_map.json')); r=set(json.load(open('recon/config.json'))['routes']); print('missing', [v['link'] for v in m.values() if v['link'] not in r])"
```

### I5. Повтори runtime и сравни

```bash
node recon/runtime_harvest.js recon/config.json
```

До восстановления: одни и те же 3–5 bootstrap-запросов, только locale, несколько маршрутов. После: разные API модулей, пути /api/web/..., полный набор routes из route_map (на крупных сайтах 80–110 и больше).

### I6. Если не помогло

В coverage проверь панель и вкладки: права могут проверяться после взаимодействия. Сверь вложенность stub с доступными реальными ответами в разрешённой сессии. Найди дополнительные hasPermission/checkRole/func и расширь permissions. Запасной результат: api_static с путями, param_candidates и записанные образцы; runtime дополняет методы и тела.

## J. Исследование параметров

Методика для Phase 1b/5b/5c: окно вокруг пути, связь с формой, несколько образцов и ошибки. Универсального скрипта нет.

### J1. Путь → сборка запроса

```bash
grep -n '"/api/user/list"' js/*.js
grep -rhoaE '.{0,120}("/api[^"]+").{0,200}' js | head
grep -rhoaE '(params|data|body|payload)\s*:\s*\{' js | head
grep -rhoaE '(get|post|put|delete|patch)\([^,]+,\s*\{' js | head
```

### J2. Обёртки и способы передачи

```bash
grep -rhoaE '(axios|request)\.(get|post|put|delete|patch)\(' js | head
grep -rhoaE 'interceptors\.(request|response)' js | head

grep -rhoaE '(query|mutation)\s+\w+|gql`|graphql\(' js | head
grep -rhoaE '\$[a-zA-Z_]+\s*:\s*(Int|String|Boolean|\[)' js | head

grep -rhoaE 'FormData|\.append\(' js | head

grep -rhoaE 'path:\s*"/[^"]*:[^"]+"' js | head
grep -rhoaE 'useParams|route\.params|\$route\.params' js | head
```

### J3. Обязательность, формат, enum

```bash
grep -rhoaE '(required|message|pattern|enum|validator)\s*:' js | head
grep -rhoaE 'yup\.|zod\.|async-validator|Form\.Item|a-form-item|el-form-item' js | head
grep -rhoaE 'rules\s*:\s*\[|name:\s*["\'][a-zA-Z_]+["\']' js | head
grep -rhoaE 'label.*value|options\s*:\s*\[' js | head
```

### J4. Форма → API

```bash
grep -rhoaE 'onFinish|handleSubmit|getFieldsValue|validateFields' js | head
grep -rhoaE '(pick|omit|transform|dayjs|moment)\(' js | head
```

В DevTools открой Network → запрос → Initiator и проследи стек от fetch/send до сборки запроса.

### J5. Шифрование

```bash
grep -rhoaE 'encrypt|decrypt|sign|CryptoJS|sm2|sm3|sm4|RSA|AES' js | head
```

Не угадывай поля по шифротексту. Перехватывай входные аргументы функции и записывай payload до шифрования. Выводы внеси в config/param_candidates.

### J6. Матрица действий, обязательная для Phase 3

В каждом модуле сравни body/query: первая страница (пагинация), поиск (keyword/filters), расширенные фильтры (optional), создание/редактирование (entity), массовые действия (ids/exportType), сортировка/страницы (sortField/order). Соблюдай ограничения на запись и экспорт из SKILL.md.

param_samples.json содержит path, method, action, body, query, headers.

### J7. Уверенность

| Уровень | Основание |
|---|---|
| Высокая | Статический callsite и минимум два согласованных runtime-образца |
| Средняя | Только статика или один runtime-образец |
| Низкая | Вывод из ответа/ошибки без повторной проверки |
| Требуется вызов | Поле известно статически, но UI/права не позволили его вызвать |

### J8. Типовые сценарии

REST-список: J1 → четыре сравнения J6 → J3. Форма: J3 name → J4 submit → разрешённый runtime и ошибка 400 при незаполненном поле. GraphQL: J2 variables → образцы каждой operation. Шифрованное тело: J5 → поля до шифрования.

### J9. Связь этапов

Phase 1 → J1; Phase 2/A2 → глобальные tenantId/sign; Phase 3 → J6/param_samples; Phase 4 → доступность форм разных модулей; Phase 5 → params_merged и уверенность. Один образец не определяет обязательность.

### J10. Диагностика параметров

| Проблема | Действие |
|---|---|
| Поле есть статически, но не в runtime | Отметь «требуется вызов»; проверь права, расширенные фильтры и варианты select |
| Один путь, разные формы body | Сохрани по action; не объединяй насильно в одну схему |
| Mock-ответ вымышленный | Используй исходящие body/headers, не выводи поля из stub |
| Ошибка вложенного поля | Проверь обёртки data/bizData/variables |
| GraphQL показывает только operation | Раскрой variables JSON и найди $var: Type статически |
