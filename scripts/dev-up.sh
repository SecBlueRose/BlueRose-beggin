#!/usr/bin/env bash
# dev-up.sh — запуск всей среды разработки одной командой (Docker Compose).
#
#   ./scripts/dev-up.sh          # собрать и запустить в фоне
#   docker compose logs -f       # смотреть логи
#   docker compose down          # остановить
set -euo pipefail

# Переходим в корень репозитория, откуда бы ни запустили скрипт.
cd "$(dirname "$0")/.."

if [[ ! -f .env ]]; then
  echo "dev-up.sh: .env not found, running with defaults (see .env.example)" >&2
fi

docker compose up --build -d
docker compose ps
