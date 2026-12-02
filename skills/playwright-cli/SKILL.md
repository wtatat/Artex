---
name: playwright-cli
description: Автоматизация браузера, проверка веб-страниц и работа с тестами Playwright.
allowed-tools: Bash(playwright-cli:*) Bash(npx:*) Bash(npm:*)
---

# Автоматизация браузера через playwright-cli

## Быстрый старт

```bash
playwright-cli open
playwright-cli goto https://playwright.dev
playwright-cli click e15
playwright-cli type "page.click"
playwright-cli press Enter
playwright-cli screenshot
playwright-cli close
```

## Команды

### Основные действия

```bash
playwright-cli open
playwright-cli open https://example.com/
playwright-cli goto https://playwright.dev
playwright-cli type "search query"
playwright-cli click e3
playwright-cli dblclick e7
playwright-cli fill e5 "user@example.com"  --submit
playwright-cli drag e2 e8
playwright-cli drop e4 --path=./image.png
playwright-cli drop e4 --data="text/plain=hello world"
playwright-cli hover e4
playwright-cli select e9 "option-value"
playwright-cli upload ./document.pdf
playwright-cli check e12
playwright-cli uncheck e12
playwright-cli snapshot
playwright-cli find "Sign in"
playwright-cli find --regex "Sign (in|up)"
playwright-cli find --regex "/sign (in|up)/i"
playwright-cli eval "document.title"
playwright-cli eval "el => el.textContent" e5
playwright-cli eval "el => el.id" e5
playwright-cli eval "el => el.getAttribute('data-testid')" e5
playwright-cli dialog-accept
playwright-cli dialog-accept "confirmation text"
playwright-cli dialog-dismiss
playwright-cli resize 1920 1080
playwright-cli close
```

### Навигация

```bash
playwright-cli go-back
playwright-cli go-forward
playwright-cli reload
```

### Клавиатура

```bash
playwright-cli press Enter
playwright-cli press ArrowDown
playwright-cli keydown Shift
playwright-cli keyup Shift
```

### Мышь

```bash
playwright-cli mousemove 150 300
playwright-cli mousedown
playwright-cli mousedown right
playwright-cli mouseup
playwright-cli mouseup right
playwright-cli mousewheel 0 100
```

### Сохранение

```bash
playwright-cli screenshot
playwright-cli screenshot e5
playwright-cli screenshot --filename=page.png
playwright-cli screenshot --hires
playwright-cli pdf --filename=page.pdf
```

### Вкладки

```bash
playwright-cli tab-list
playwright-cli tab-new
playwright-cli tab-new https://example.com/page
playwright-cli tab-close
playwright-cli tab-close 2
playwright-cli tab-select 0
```

### Хранилище

```bash
playwright-cli state-save
playwright-cli state-save auth.json
playwright-cli state-load auth.json

playwright-cli cookie-list
playwright-cli cookie-list --domain=example.com
playwright-cli cookie-get session_id
playwright-cli cookie-set session_id abc123
playwright-cli cookie-set session_id abc123 --domain=example.com --httpOnly --secure
playwright-cli cookie-delete session_id
playwright-cli cookie-clear

playwright-cli localstorage-list
playwright-cli localstorage-get theme
playwright-cli localstorage-set theme dark
playwright-cli localstorage-delete theme
playwright-cli localstorage-clear

playwright-cli sessionstorage-list
playwright-cli sessionstorage-get step
playwright-cli sessionstorage-set step 3
playwright-cli sessionstorage-delete step
playwright-cli sessionstorage-clear
```

### Сеть

```bash
playwright-cli route "**/*.jpg" --status=404
playwright-cli route "https://api.example.com/**" --body='{"mock": true}'
playwright-cli route-list
playwright-cli unroute "**/*.jpg"
playwright-cli unroute
```

### DevTools

```bash
playwright-cli console
playwright-cli console warning
playwright-cli requests
playwright-cli request 5
playwright-cli run-code "async page => await page.context().grantPermissions(['geolocation'])"
playwright-cli run-code --filename=script.js
playwright-cli tracing-start
playwright-cli tracing-stop
playwright-cli video-start video.webm
playwright-cli video-chapter "Chapter Title" --description="Details" --duration=2000
playwright-cli video-stop

playwright-cli video-show-actions --duration=600 --position=top-right
playwright-cli video-hide-actions

playwright-cli show --annotate

playwright-cli generate-locator e5 --raw

playwright-cli highlight e5
playwright-cli highlight e5 --style="outline: 3px dashed red"
playwright-cli highlight e5 --hide
playwright-cli highlight --hide
```

## Вывод результата

Параметр --raw возвращает только результат, без статуса страницы, сгенерированного кода и снимка. Используй для передачи вывода другим инструментам. Команды без результата ничего не возвращают.

```bash
playwright-cli --raw eval "JSON.stringify(performance.timing)" | jq '.loadEventEnd - .navigationStart'
playwright-cli --raw eval "JSON.stringify([...document.querySelectorAll('a')].map(a => a.href))" > links.json
playwright-cli --raw snapshot > before.yml
playwright-cli click e5
playwright-cli --raw snapshot > after.yml
diff before.yml after.yml
TOKEN=$(playwright-cli --raw cookie-get session_id)
playwright-cli --raw localstorage-get theme
```

Для ответа в формате JSON передай --json.
```bash
playwright-cli list --json
```

## Параметры запуска
```bash
playwright-cli open --browser=chrome
playwright-cli open --browser=firefox
playwright-cli open --browser=webkit
playwright-cli open --browser=msedge

playwright-cli open --mobile
playwright-cli open --device="iPhone 15"

playwright-cli open --persistent
playwright-cli open --profile=/path/to/profile

playwright-cli attach --extension=chrome

playwright-cli attach --cdp=chrome
playwright-cli attach --cdp=msedge

playwright-cli attach --cdp=http://localhost:9222

playwright-cli open --config=my-config.json

playwright-cli close
playwright-cli -s=msedge detach
playwright-cli delete-data
```

## URL с `&` в Windows

В Windows cmd.exe и PowerShell используют & как разделитель команд. Экранируй его через ^& в cmd.exe или используй --% в PowerShell, чтобы передать URL целиком:

```batch
playwright-cli goto "https://example.com/?a=1^&b=2"
```

```powershell
playwright-cli --% goto "https://example.com/?a=1&b=2"
```

## Снимки состояния

После каждой команды playwright-cli показывает снимок текущего состояния браузера.

```bash
> playwright-cli goto https://example.com
- Page URL: https://example.com/
- Page Title: Example Domain
[Snapshot](.playwright-cli/page-2026-02-14T19-22-42-679Z.yml)
```

Снимок можно получить командой playwright-cli snapshot. Параметры ниже можно сочетать.

```bash
playwright-cli snapshot

playwright-cli snapshot --filename=after-click.yaml

playwright-cli snapshot "#main"

playwright-cli snapshot --depth=4
playwright-cli snapshot e34

playwright-cli snapshot --boxes

playwright-cli find "Add to cart"
playwright-cli find --regex "\\$[0-9]+\\.[0-9]{2}"
```

## Выбор элементов

Для действий используй ссылки на элементы из свежего снимка.

```bash
playwright-cli snapshot

playwright-cli click e15
```

Также поддерживаются CSS-селекторы и локаторы Playwright.

```bash
playwright-cli click "#main > button.submit"

playwright-cli click "getByRole('button', { name: 'Submit' })"

playwright-cli click "getByTestId('submit-button')"
```

## Сессии браузера

```bash
playwright-cli -s=mysession open example.com --persistent
playwright-cli -s=mysession open example.com --profile=/path/to/profile
playwright-cli -s=mysession click e6
playwright-cli -s=mysession close  # stop a named browser
playwright-cli -s=mysession delete-data  # delete user data for persistent session

playwright-cli list
playwright-cli close-all
playwright-cli kill-all
```

## Установка

Если глобальная команда playwright-cli недоступна, проверь локальную версию через npx playwright cli:

```bash
npx --no-install playwright --version
```

При наличии локальной версии используй npx playwright cli во всех командах. Иначе установи глобальную команду:

```bash
npm install -g @playwright/cli@latest
```

## Пример: отправка формы

```bash
playwright-cli open https://example.com/form
playwright-cli snapshot

playwright-cli fill e1 "user@example.com"
playwright-cli fill e2 "password123"
playwright-cli click e3
playwright-cli snapshot
playwright-cli close
```

## Пример: несколько вкладок

```bash
playwright-cli open https://example.com
playwright-cli tab-new https://example.com/other
playwright-cli tab-list
playwright-cli tab-select 0
playwright-cli snapshot
playwright-cli close
```

## Пример: отладка DevTools

```bash
playwright-cli open https://example.com
playwright-cli click e4
playwright-cli fill e7 "test"
playwright-cli console
playwright-cli requests
playwright-cli close
```

```bash
playwright-cli open https://example.com
playwright-cli tracing-start
playwright-cli click e4
playwright-cli fill e7 "test"
playwright-cli tracing-stop
playwright-cli close
```

## Пример: интерактивная проверка

Для запрошенной пользователем проверки интерфейса открой режим аннотаций. Пользователь выделит область и напишет комментарий; ты получишь снимок с разметкой, состояние области и заметки:

```bash
playwright-cli open https://example.com
playwright-cli show --annotate
```

## Дополнительные задачи

* **Запуск и отладка тестов Playwright** [references/playwright-tests.md](references/playwright-tests.md)
* **Подмена запросов** [references/request-mocking.md](references/request-mocking.md)
* **Выполнение кода Playwright** [references/running-code.md](references/running-code.md)
* **Управление сессиями** [references/session-management.md](references/session-management.md)
* **Состояние cookies/localХранилище** [references/storage-state.md](references/storage-state.md)
* **Создание и исправление тестов** [references/test-generation.md](references/test-generation.md)
* **Трассировка** [references/tracing.md](references/tracing.md)
* **Запись видео** [references/video-recording.md](references/video-recording.md)
* **Атрибуты элементов** [references/element-attributes.md](references/element-attributes.md)
