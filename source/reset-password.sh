#!/usr/bin/env bash
# Сброс пароля пользователя ARTEX в settings.auth.password_hash через pgcrypto/bcrypt.
# Режим local: psql, параметры > DSN/ARTEX_PG_DSN > config.json.
# Режим docker: docker compose exec либо docker exec внутри PostgreSQL.
# ./reset-password.sh -p NEW_PASSWORD; -m docker; --dsn DSN; -H HOST -P PORT -U USER -d DB.
# Пароль передаётся через окружение и psql getenv, не через argv.
# -h — справка, -y — без подтверждения.
set -euo pipefail

PASS_KEY="auth.password_hash"
BCRYPT_COST=10

MODE=""            # local | docker（пустой=(Авто-решение)
DSN=""
HOST="" PORT="" USER="" DBPASS="" DBNAME="" SSLMODE=""
CONFIG=""
CONTAINER=""       # docker Режим postgres Сервис/Название контейнера (по умолчанию) postgres）
EXEC_KIND=""       # compose | docker（docker Какая модель? exec；пустой=Авто?
NEWPASS=""
ASSUME_YES=0

die() { echo "Ошибка:$*" >&2; exit 1; }
info() { echo "· $*" >&2; }

usage() {
  cat <<'HELP'
Сброс пароля администратора ARTEX
Использование: ./reset-password.sh [параметры]
  -m, --mode local|docker        Режим подключения
  --dsn DSN                     Полный адрес PostgreSQL
  -H, --host HOST               Адрес БД
  -P, --port PORT               Порт БД
  -U, --user USER               Пользователь БД
  -W, --db-password PASSWORD    Пароль БД
  -d, --dbname NAME             Имя БД
  --sslmode MODE                Режим SSL
  --config PATH                 Файл config.json
  -c, --container NAME          Сервис или контейнер PostgreSQL
  --exec compose|docker         Способ выполнения в контейнере
  -p, --new-password PASSWORD   Новый пароль ARTEX
  -y, --yes                     Без подтверждения
  -h, --help                    Справка
Без -p пароль запрашивается интерактивно.
HELP
  exit 0
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -m|--mode)        MODE="${2:-}"; shift 2 ;;
    --dsn)            DSN="${2:-}"; shift 2 ;;
    -H|--host)        HOST="${2:-}"; shift 2 ;;
    -P|--port)        PORT="${2:-}"; shift 2 ;;
    -U|--user)        USER="${2:-}"; shift 2 ;;
    -W|--db-password) DBPASS="${2:-}"; shift 2 ;;
    -d|--dbname)      DBNAME="${2:-}"; shift 2 ;;
    --sslmode)        SSLMODE="${2:-}"; shift 2 ;;
    --config)         CONFIG="${2:-}"; shift 2 ;;
    -c|--container)   CONTAINER="${2:-}"; shift 2 ;;
    --exec)           EXEC_KIND="${2:-}"; shift 2 ;;
    -p|--new-password) NEWPASS="${2:-}"; shift 2 ;;
    -y|--yes)         ASSUME_YES=1; shift ;;
    -h|--help)        usage ;;
    *) die "Неизвестный параметр: $1 (справка: -h)" ;;
  esac
done

read_config_json() {
  local path="$1"
  [[ -f "$path" ]] || return 1
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$path" <<'PY'
import json, sys
try:
    d = json.load(open(sys.argv[1])).get("database", {})
except Exception:
    sys.exit(1)
if d.get("dsn"):
    print("DSN\t" + d["dsn"]); sys.exit(0)
for k in ("host","port","user","password","dbname","sslmode"):
    if d.get(k) is not None:
        print(k.upper() + "\t" + str(d[k]))
PY
  else
    local k
    for k in host port user password dbname sslmode; do
      local v
      v=$(grep -oE "\"$k\"[[:space:]]*:[[:space:]]*(\"[^\"]*\"|[0-9]+)" "$path" 2>/dev/null \
            | head -1 | sed -E "s/.*:[[:space:]]*//; s/^\"//; s/\"$//") || true
      [[ -n "$v" ]] && echo -e "${k^^}\t$v"
    done
  fi
}

apply_config_fields() {
  local line key val
  while IFS=$'\t' read -r key val; do
    [[ -z "$key" ]] && continue
    case "$key" in
      DSN)      [[ -z "$DSN" ]] && DSN="$val" ;;
      HOST)     [[ -z "$HOST" ]] && HOST="$val" ;;
      PORT)     [[ -z "$PORT" ]] && PORT="$val" ;;
      USER)     [[ -z "$USER" ]] && USER="$val" ;;
      PASSWORD) [[ -z "$DBPASS" ]] && DBPASS="$val" ;;
      DBNAME)   [[ -z "$DBNAME" ]] && DBNAME="$val" ;;
      SSLMODE)  [[ -z "$SSLMODE" ]] && SSLMODE="$val" ;;
    esac
  done
}

if [[ -z "$MODE" ]]; then
  if [[ -n "$DSN$HOST$USER$DBNAME" || -n "${ARTEX_PG_DSN:-}" || -f "${CONFIG:-config.json}" ]]; then
    MODE="local"
  elif command -v docker >/dev/null 2>&1 && [[ -f docker-compose.yml ]]; then
    MODE="docker"
  else
    MODE="local"
  fi
fi
info "Режим развёртывания: $MODE"

if [[ -z "$NEWPASS" ]]; then
  read -r -s -p "Новый пароль (имя пользователя: ARTEX): " NEWPASS; echo >&2
  [[ -n "$NEWPASS" ]] || die "Пароль не может быть пустым"
  read -r -s -p "Введите еще раз, чтобы подтвердить:" NEWPASS2; echo >&2
  [[ "$NEWPASS" == "$NEWPASS2" ]] || die "Пароли не совпадают"
fi
[[ -n "$NEWPASS" ]] || die "Пароль не может быть пустым"

export ARTEX_RESET_NEWPASS="$NEWPASS"

SQL=$(cat <<SQL
\\set ON_ERROR_STOP on
\\getenv newpw ARTEX_RESET_NEWPASS
CREATE EXTENSION IF NOT EXISTS pgcrypto;
INSERT INTO settings(key, value)
VALUES ('$PASS_KEY', crypt(:'newpw', gen_salt('bf', $BCRYPT_COST)))
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();
SQL
)

if [[ "$MODE" == "local" ]]; then
  if [[ -z "$DSN" && -z "$HOST$USER$DBNAME" ]]; then
    [[ -n "${ARTEX_PG_DSN:-}" ]] && DSN="$ARTEX_PG_DSN"
  fi
  if [[ -z "$DSN" && -z "$HOST$USER$DBNAME" ]]; then
    cfg="${CONFIG:-config.json}"
    if [[ -f "$cfg" ]]; then
      info "Чтение подключения к базе данных из $cfg"
      apply_config_fields < <(read_config_json "$cfg")
    fi
  fi

  command -v psql >/dev/null 2>&1 || die "Не найден psql. Установи postgresql-client либо используй -m docker"

  declare -a PSQL_ARGS=()
  if [[ -n "$DSN" ]]; then
    PSQL_ARGS=("$DSN")
    target="$DSN"
  else
    [[ -n "$USER"   ]] || die "Не задан пользователь БД: укажи -U, config.json или DSN"
    [[ -n "$DBNAME" ]] || die "Не задано имя БД: укажи -d, config.json или DSN"
    HOST="${HOST:-127.0.0.1}"; PORT="${PORT:-5432}"; SSLMODE="${SSLMODE:-disable}"
    PSQL_ARGS=(-h "$HOST" -p "$PORT" -U "$USER" -d "$DBNAME")
    [[ -n "$SSLMODE" ]] && export PGSSLMODE="$SSLMODE"
    [[ -n "$DBPASS" ]] && export PGPASSWORD="$DBPASS"
    target="$USER@$HOST:$PORT/$DBNAME"
  fi

  info "Целевая база данных:$target"
  if [[ "$ASSUME_YES" -ne 1 ]]; then
    read -r -p "Сбросить пароль ARTEX в этой базе данных? [y/N] " ans
    [[ "$ans" == "y" || "$ans" == "Y" ]] || die "Отменено"
  fi

  if ! printf '%s\n' "$SQL" | psql "${PSQL_ARGS[@]}" -v ON_ERROR_STOP=1 -q >/dev/null; then
    die "Ошибка записи. Проверь права на pgcrypto; используй роль с правом создания расширений или выполни CREATE EXTENSION pgcrypto вручную"
  fi

else
  command -v docker >/dev/null 2>&1 || die "Не найдено docker"
  CONTAINER="${CONTAINER:-postgres}"

  if [[ -z "$EXEC_KIND" ]]; then
    if docker compose version >/dev/null 2>&1 && [[ -f docker-compose.yml ]]; then
      EXEC_KIND="compose"
    else
      EXEC_KIND="docker"
    fi
  fi

  if [[ -f .env ]]; then
    # shellcheck disable=SC1091
    set -a; . ./.env; set +a
  fi
  DUSER="${USER:-${POSTGRES_USER:-artex}}"
  DNAME="${DBNAME:-${POSTGRES_DB:-artex}}"
  [[ -n "$DBPASS" ]] && export PGPASSWORD="$DBPASS"
  [[ -z "${PGPASSWORD:-}" && -n "${POSTGRES_PASSWORD:-}" ]] && export PGPASSWORD="$POSTGRES_PASSWORD"

  info "Контейнер: $CONTAINER, psql -U $DUSER -d $DNAME (exec=$EXEC_KIND)"
  if [[ "$ASSUME_YES" -ne 1 ]]; then
    read -r -p "Сбросить пароль ARTEX в базе контейнера? [y/N] " ans
    [[ "$ans" == "y" || "$ans" == "Y" ]] || die "Отменено"
  fi

  declare -a EXEC_CMD
  if [[ "$EXEC_KIND" == "compose" ]]; then
    EXEC_CMD=(docker compose exec -T -e ARTEX_RESET_NEWPASS -e PGPASSWORD "$CONTAINER"
              psql -U "$DUSER" -d "$DNAME" -v ON_ERROR_STOP=1 -q)
  else
    EXEC_CMD=(docker exec -i -e ARTEX_RESET_NEWPASS -e PGPASSWORD "$CONTAINER"
              psql -U "$DUSER" -d "$DNAME" -v ON_ERROR_STOP=1 -q)
  fi

  if ! printf '%s\n' "$SQL" | "${EXEC_CMD[@]}" >/dev/null; then
    die "Ошибка записи. Проверь контейнер (-c), параметры POSTGRES_* в .env и права роли на pgcrypto"
  fi
fi

unset ARTEX_RESET_NEWPASS
echo "✓ Пароль администратора сброшен. Войди с именем ARTEX и новым паролем; перезапуск не нужен."
