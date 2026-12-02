#!/usr/bin/env bash
# Начальное развёртывание ARTEX: Docker либо локальная сборка.
set -euo pipefail
cd "$(cd "$(dirname "$0")" && pwd)"

info(){ printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok(){   printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn(){ printf '\033[33m[!]\033[0m %s\n' "$*"; }
die(){  printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }
ask(){  local p="$1" d="${2:-}" a; read -rp "$p${d:+ [$d]}: " a; echo "${a:-$d}"; }
rand(){ head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24; }

ensure_docker(){
  if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    ok "Найдены docker и docker compose"; return
  fi
  warn "Не найдены docker/docker compose"
  case "$(uname -s)" in
    Linux)
      if [ "$(ask 'Автоматическая установка Docker? (y/n)' y)" = y ]; then
        curl -fsSL https://get.docker.com | sh
        sudo usermod -aG docker "$USER" || true
        ok "Docker установлен. Для применения групп выйди и войди снова либо используй sudo"
      else
        die "Установи Docker и повтори запуск"
      fi ;;
    Darwin) die "Для macOS установи Docker Desktop: https://www.docker.com/products/docker-desktop/" ;;
    *)      die "Установи Docker и повтори запуск" ;;
  esac
}

install_docker(){
  ensure_docker
  if [ ! -f .env ]; then
    cp .env.example .env 2>/dev/null || true
    local pw key
    pw="$(ask 'Пароль PostgreSQL (Enter — случайный)' "$(rand)")"
    key="$(ask 'ANTHROPIC_API_KEY (можно настроить позже в интерфейсе)' '')"
    sed -i.bak "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=${pw}|" .env
    sed -i.bak "s|^ANTHROPIC_API_KEY=.*|ANTHROPIC_API_KEY=${key}|" .env
    rm -f .env.bak
    ok "Создан .env с паролем PostgreSQL"
  else
    info "Используется существующий .env"
  fi
  info "Загрузка и запуск образов…"
  docker compose pull || true
  docker compose up -d
  ok "Приложение запущено → http://localhost:8787"
  info "Журнал: docker compose logs -f artex"
}

install_local(){
  echo "Установка базы данных:"
  echo "  1) Подключиться к существующему PostgreSQL"
  echo "  2) Запустить PostgreSQL в Docker"
  case "$(ask 'Выбор' 1)" in
    2)
      ensure_docker
      local pw; pw="$(ask 'Пароль PostgreSQL (Enter — случайный)' "$(rand)")"
      docker run -d --name artex-pg -p 5432:5432 \
        -e POSTGRES_USER=artex -e POSTGRES_PASSWORD="$pw" -e POSTGRES_DB=artex \
        -v artex-pg:/var/lib/postgresql/data postgres:16-alpine
      DB_HOST=127.0.0.1 DB_PORT=5432 DB_USER=artex DB_PASS="$pw" DB_NAME=artex DB_SSL=disable ;;
    *)
      DB_HOST="$(ask 'Адрес базы данных' 127.0.0.1)"
      DB_PORT="$(ask 'Порт' 5432)"
      DB_USER="$(ask 'Учётная запись' artex)"
      DB_PASS="$(ask 'Пароль' '')"
      DB_NAME="$(ask 'Имя базы данных' artex)"
      DB_SSL="$(ask 'sslmode (disable/require)' disable)" ;;
  esac

  cat > config.json <<JSON
{
  "database": {
    "host": "${DB_HOST}",
    "port": ${DB_PORT},
    "user": "${DB_USER}",
    "password": "${DB_PASS}",
    "dbname": "${DB_NAME}",
    "sslmode": "${DB_SSL}"
  }
}
JSON
  ok "Создан config.json"

  command -v go >/dev/null 2>&1 || die "Не найден Go. Установи Go >=1.26: https://go.dev/dl/"
  ok "Go: $(go version)"

  if command -v npm >/dev/null 2>&1; then
    info "Сборка статического интерфейса…"
    ( cd web && npm ci && npm run build:static )
    rm -rf server/webui/dist && cp -r web/out server/webui/dist
    info "Сборка программы со встроенным интерфейсом…"
    CGO_ENABLED=0 go build -tags embedui -trimpath -o artex ./cmd/artex
  else
    warn "npm не найден: собирается сервер без встроенного интерфейса. Интерфейс запускается отдельно через npm run dev"
    CGO_ENABLED=0 go build -o artex ./cmd/artex
  fi
  ok "Собрано → ./artex"

  info "Запуск… (Ctrl-C — остановка)"
  ./artex
}

echo "=============================="
echo "  Установка ARTEX"
echo "  1) Развёртывание в Docker"
echo "  2) Локальная сборка и запуск через Go"
echo "=============================="
case "$(ask 'Выбор' 1)" in
  1) install_docker ;;
  2) install_local ;;
  *) die "Неверный выбор" ;;
esac
