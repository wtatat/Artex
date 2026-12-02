#!/usr/bin/env bash
# Разработка: сервер :8787, прокси :8788, интерфейс :5173. Ctrl-C останавливает процессы.
set -euo pipefail
cd "$(dirname "$0")"

cleanup() { kill 0 2>/dev/null || true; }
trap cleanup EXIT INT TERM

go run ./cmd/artex -addr :8787 -proxy 127.0.0.1:8788 &

( cd web && npm run dev ) &

echo "[dev] Сервер :8787 / Прокси :8788 / Интерфейс http://localhost:5173 (Ctrl-C — остановка)"
wait
