#!/usr/bin/env bash
# Обновление ARTEX: образ Docker либо пересборка текущего исходного кода.
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){  local p="$1" d="${2:-}" a; read -rp "$p${d:+ [$d]}: " a; echo "${a:-$d}"; }

sync_repo(){
  [ -d .git ] && command -v git >/dev/null 2>&1 || { warn "Нет Git-репозитория; git pull пропущен"; return; }
  [ "$(ask 'Выберите последний код (git pull --ff-only)? (y/n)' y)" = y ] || return
  if ! git pull --ff-only; then
    warn "git pull не выполнил fast-forward: есть местные изменения или расхождение веток. Разреши их вручную; сейчас используется текущий код"
  fi
}

update_docker(){
  command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1 \
    || die "Не найдены docker/docker compose，Запусти ./install.sh для развёртывания"
  [ -f .env ] || die "Нет .env. Сначала выполни начальное развёртывание через ./install.sh"

  local tag; tag="$(ask 'Тег образа (Enter — .env/latest)' '')"
  if [ -n "$tag" ]; then
    if grep -q '^ARTEX_TAG=' .env; then
      sed -i.bak "s|^ARTEX_TAG=.*|ARTEX_TAG=${tag}|" .env && rm -f .env.bak
    else
      printf '\nARTEX_TAG=%s\n' "$tag" >> .env
    fi
    ok "ARTEX_TAG изменён на ${tag}"
  fi

  info "Загрузка нового образа artex…"
  docker compose pull artex
  info "Пересоздание и запуск artex (схема обновится при запуске)…"
  docker compose up -d artex
  ok "Обновление завершено → http://localhost:8787"
  info "Журнал: docker compose logs -f artex"
  info "Удаление старых образов (необязательно): docker image prune -f"
}

update_local(){
  command -v go >/dev/null 2>&1 || die "Не найден Go >=1.26: https://go.dev/dl/"
  [ -f config.json ] || warn "Нет config.json. Начальная настройка: ./install.sh"
  ok "Go: $(go version)"

  if command -v npm >/dev/null 2>&1; then
    info "Пересборка статического интерфейса…"
    ( cd web && npm ci && npm run build:static )
    rm -rf server/webui/dist && cp -r web/out server/webui/dist
    info "Сборка программы со встроенным интерфейсом…"
    CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
  else
    warn "npm не найден: собирается сервер без встроенного интерфейса. Интерфейс запускается отдельно через npm run dev"
    CGO_ENABLED=0 go build -o artex ./cmd/artex
  fi
  ok "Собрано → ./artex"
  warn "Перезапусти artex, чтобы применить новую программу и миграции схемы"
}

echo "=============================="
echo "  Обновление ARTEX"
echo "  1) Обновить Docker-образ и контейнер"
echo "  2) Локально пересобрать через Go"
echo "=============================="
case "$(ask 'Выбор' 1)" in
  1) sync_repo; update_docker ;;
  2) sync_repo; update_local ;;
  *) die "Неверный выбор" ;;
esac
