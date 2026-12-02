#!/bin/sh
# Запускает ARTEX и перезапускает его после обновления или сбоя.
# Код 0 завершает цикл; 75 — перезапуск; другие коды — повторы с задержкой до 60 с.
# INT/TERM передаются дочернему процессу для корректного завершения.
set -u

cd "$(dirname "$0")" || exit 1

BIN=./artex
[ -x "$BIN" ] || { echo "[artex] Не найден исполняемый файл $BIN" >&2; exit 1; }

RESTART_CODE=75
MAX_DELAY=60

child=0
stopping=0

forward() {
	stopping=1
	if [ "$child" -ne 0 ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
}
trap forward INT TERM

delay=1
while :; do
	"$BIN" "$@" &
	child=$!

	wait "$child"
	code=$?
	if [ "$code" -gt 128 ]; then
		wait "$child"
		code=$?
	fi
	child=0

	if [ "$stopping" -eq 1 ]; then
		echo "[artex] Остановлено"
		exit 0
	fi

	case "$code" in
		0)
			echo "[artex] Программа завершена"
			exit 0
			;;
		"$RESTART_CODE")
			echo "[artex] Запрос на перезапуск (применяет новую версию)…"
			delay=1
			;;
		*)
			echo "[artex] Аварийное завершение (код=$code). Перезапуск через ${delay} с" >&2
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt "$MAX_DELAY" ] && delay=$MAX_DELAY
			;;
	esac
done
