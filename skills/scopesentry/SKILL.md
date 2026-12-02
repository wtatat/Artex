---
name: scopesentry-mcp
description: Управляй развёрнутой платформой ScopeSentry через MCP: проекты, задачи сканирования, шаблоны, активы и узлы.
---

# ScopeSentry MCP

Для пользователей развёрнутого экземпляра ScopeSentry. Подключение через Cursor или другой MCP-клиент не требует локального исходного кода.

## Подготовка

Проверь доступность веб-интерфейса `http://<host>` и MCP `http://<host>/mcp`. За обратным прокси используй фактический адрес. Войди в веб-интерфейс, создай ключ на странице API Key или через интерфейс администратора и сохрани `ssk_...`: ключ показывается один раз.

В Cursor открой Settings → MCP и добавь сервер:

```json
{
  "mcpServers": {
    "scopesentry": {
      "url": "http://<host>:8082/mcp",
      "headers": {"X-API-Key": "ssk_<key>"}
    }
  }
}
```

Можно использовать `Authorization: Bearer ssk_<key>`. Перезапусти MCP или перезагрузи Cursor и проверь наличие list_projects, list_assets и остальных инструментов.

## Инструменты

| Инструмент | Назначение |
|---|---|
| list_projects | Дерево проектов по тегам, включая ID |
| list_projects_data | Список проектов с пагинацией и поиском по имени |
| get_project / create_project | Подробности / создание проекта |
| list_tasks / get_task | Задачи сканирования / подробности задачи |
| list_scan_templates / get_scan_template | Шаблоны / подробности шаблона |
| list_plugin_modules | Имена модулей конвейера |
| list_plugins | Плагины, hash и параметры по умолчанию |
| create_scan_template / create_scan_task | Создание шаблона / задачи |
| list_assets | Активы с пагинацией |
| count_assets | Число активов; соответствует /api/assets/common/total |
| get_asset_detail | Подробности актива или уязвимости |
| add_asset_tag | Добавление тега |
| list_nodes | Узлы сканирования |

Параметры определяются схемой MCP. У list_assets и count_assets одинаковый синтаксис search/filter; прочитай описание перед запросом. Для общего количества используй count_assets, не перебирай страницы.

## Рабочие процессы

Если пользователь или контекст указывает проект, сначала получи его ObjectID через list_projects/list_projects_data (id или children[].value). Передай ID в filter.project для сокращения объёма. Имя проекта вместо ID не подходит. Если проект не задан, фильтр не обязателен.

```json
{
  "asset_type": "asset",
  "pageIndex": 1,
  "pageSize": 20,
  "search": "domain=^example.com",
  "filter": {"project": ["<project ObjectID>"]}
}
```

Для задачи получи имена работающих узлов через list_nodes и ObjectID шаблона через list_scan_templates/create_scan_template. В create_scan_task обязательны name и node; template принимает ID.

| targetSource | Источник и параметры |
|---|---|
| general | Прямой ввод в target |
| project | Проекты из массива project с ObjectID |
| asset | Библиотека активов: search; project/filter/targetNumber необязательны |
| RootDomain | Корневые домены: search; project/filter/targetNumber необязательны |
| subdomain | Поддомены: search; project/filter/targetNumber необязательны |
| UrlScan | Результаты URL: search; project/filter/targetNumber необязательны |
| *Source, например subdomainSource | Выбор в интерфейсе: targetTp=search с search либо targetTp=select с targetIds |

```json
{
  "name": "example — сбор поддоменов",
  "node": ["node-1"],
  "template": "<template ObjectID>",
  "targetSource": "general",
  "target": "example.com\nfoo.com",
  "project": ["<project ObjectID>"]
}
```

Полный сбор корневых доменов предпочтительно разделить на два этапа. Иначе один корневой домен распределяется как одна цель, а найденные поддомены остаются на том же узле, вызывая неравномерную нагрузку.

1. Сбор поддоменов: general, все корневые домены по строкам, шаблон только SubdomainScan/SubdomainSecurity. Дождись завершения через get_task.
2. Последующие модули: subdomain, `search: task=="<имя первой задачи>"`, при необходимости project. Шаблон содержит порты, активы и уязвимости, без SubdomainScan. Поддомены распределяются независимо.

То же можно сделать в веб-интерфейсе: отфильтровать поддомены по имени первой задачи и создать задачу из результатов.

```json
{
  "name": "example — порты и уязвимости",
  "node": ["node-1"],
  "template": "<template ObjectID>",
  "targetSource": "subdomain",
  "search": "task==\"example — сбор поддоменов\"",
  "project": ["<project ObjectID>"]
}
```

Для шаблона: list_plugin_modules → list_plugins с фильтром module → create_scan_template. В modules передай hash плагинов с нужными parameter.

## Запросы активов

count_assets принимает те же asset_type/search/filter и возвращает `{ "total": N }`.

Типы: asset, RootDomain, subdomain, app, mp, UrlScan, SensitiveResult, DirScanResult, crawler, vulnerability, PageMonitoring, IPAsset, SubdomainTakerResult. Псевдонимы: web→asset, vuln→vulnerability, ip→IPAsset, url→UrlScan.

pageIndex/pageSize по умолчанию 1/20. search — выражение поиска; filter — точный JSON-фильтр. Их можно сочетать. sid относится только к SensitiveResult и обозначает имя правила. sort поддерживают только UrlScan/DirScanResult, поле length.

### Синтаксис search

Это собственный DSL.

| Оператор | Смысл | Пример |
|---|---|---|
| = | Регулярное выражение, обычно без индекса | domain=example |
| == | Полное совпадение, использует индекс | port==443 |
| != | Исключение | port!="80" |
| && / \|\| | И / ИЛИ | domain==example.com && port==443 |
| ^ | Префикс, может использовать индекс | domain=^example.com |

Поля tag, task (имя задачи), rootDomain общие. project задаётся в filter.project, не в search. Для известных значений предпочитай ==, для префиксов ^. Широкие запросы = могут быть медленными: сузь область проектом, если он известен.

| asset_type | Поля search |
|---|---|
| asset | domain, ip, port, service, app, title, statuscode, icon, banner, type, body, header |
| RootDomain | domain, icp, company |
| subdomain | domain, ip, type, value |
| app | name, icp, company, category, description, url, apk |
| mp | name, icp, company, category, description, url |
| UrlScan | url, input, source, resultId, type |
| SensitiveResult | url, sname, body, info, md5 |
| DirScanResult | url, statuscode, redirect, length |
| vulnerability | url, vulname, matched, request, response, level |
| crawler | url, method, body, resultId |
| PageMonitoring | url, hash, diff, response |
| IPAsset | ip, domain, port, service, webServer, app |
| SubdomainTakerResult | domain, value, type, response |

Примеры: `domain==www.example.com && port==443`, `ip==192.168.1.1`, `task=="Имя задачи"`, `level==high` для vulnerability, `statuscode==200` для DirScanResult. Для подстроки используй title=admin с ограничением области.

### Точный filter

Несколько значений одного ключа объединяются через OR; разные ключи — через AND. project содержит ObjectID, task — имя задачи. port: "443", service: "https", app: "Nginx", icon: hash, statuscode: HTTP-код, status: HTTP-код для URL/каталогов или статус обработки, level: critical/high/medium/low/info, type: тип записи, color/sname: правило SensitiveResult, tags: теги.

| asset_type | Ключи filter |
|---|---|
| asset | project, port, service, app, icon, statuscode, type, task, tags |
| RootDomain | project, tags |
| subdomain | project, type, task, tags |
| app / mp | project, tags |
| UrlScan / DirScanResult | status, tags |
| SensitiveResult | status, color, sname, tags |
| crawler | project, task, tags |
| vulnerability | project, level, status, task, tags |
| PageMonitoring / SubdomainTakerResult | tags |
| IPAsset | project, port, service, app |

```json
{
  "asset_type": "asset",
  "search": "domain=^example && port==443",
  "filter": {"project": ["<project ObjectID>"], "port": ["443"]},
  "pageIndex": 1,
  "pageSize": 10
}
```

UrlScan использует filter.status для HTTP-кода; DirScanResult — search statuscode==200. SensitiveResult можно искать через sname=имя или filter.sname. Сортировка только UrlScan/DirScanResult: `{"length":"ascending"}`. Другие типы игнорируют sort и используют порядок времени по умолчанию.

## Модули шаблонов

TargetHandler, SubdomainScan, SubdomainSecurity, PortScanPreparation, PortScan, PortFingerprint, AssetMapping, AssetHandle, URLScan, WebCrawler, URLSecurity, DirScan, VulnerabilityScan, PassiveScan.

## Диагностика

| Проблема | Проверка |
|---|---|
| Нет инструментов MCP | Адрес, API Key, работа ScopeSentry |
| 401/403 | Пересоздать или заменить ключ |
| Нет активов | project — ObjectID в filter, отсутствует в search |
| Не создаётся задача/шаблон | template — ObjectID; node — имя работающего узла |
| Медленные запросы | filter.project, индексируемые ==/^, меньший pageSize, меньше широких = |
