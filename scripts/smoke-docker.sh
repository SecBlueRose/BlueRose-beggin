#!/usr/bin/env bash
# smoke-docker.sh — проверка запущенного Aegis на настоящем Docker.
#
#   ./scripts/dev-up.sh                                # сначала запустить среду
#   AEGIS_TOKEN=<токен из .env> ./scripts/smoke-docker.sh
#
# Скрипт запускает несколько маленьких контейнеров с известными логами
# и смотрит, видит ли их Aegis. В конце удаляет только их.
# Эту же проверку запускает CI: см. .github/workflows/ci.yml.
set -euo pipefail

# Переходим в корень репозитория, откуда бы ни запустили скрипт.
cd "$(dirname "$0")/.."

: "${AEGIS_TOKEN:?set AEGIS_TOKEN to the AEGIS_API_TOKEN of the server}"
export AEGIS_TOKEN
export AEGIS_SERVER="${AEGIS_SERVER:-http://localhost:8080}"

tmp="$(mktemp -d)"
containers=(aegis-smoke-app aegis-smoke-tty aegis-smoke-stopped)

remove_containers() {
  docker rm -f "${containers[@]}" >/dev/null 2>&1 || true
}
cleanup() {
  remove_containers
  rm -rf "$tmp"
}
trap cleanup EXIT # сработает и при успехе, и при ошибке

failed=0

# check <название> <ожидаемый текст> <команда...>: в выводе должен быть текст.
# Скрипт не останавливается на первой ошибке: полезнее увидеть все сразу.
check() {
  local title="$1" want="$2" out
  shift 2
  out="$("$@" 2>&1)" || true
  if grep -qF -- "$want" <<<"$out"; then
    echo "ok    $title"
  else
    echo "FAIL  $title: expected '$want', got:"
    sed 's/^/        /' <<<"$out"
    failed=1
  fi
}

# check_absent <название> <лишний текст> <команда...>: команда должна отработать
# успешно, а текста в выводе быть не должно.
check_absent() {
  local title="$1" unwanted="$2" out
  shift 2
  if out="$("$@" 2>&1)" && ! grep -qF -- "$unwanted" <<<"$out"; then
    echo "ok    $title"
  else
    echo "FAIL  $title: command failed or '$unwanted' found in:"
    sed 's/^/        /' <<<"$out"
    failed=1
  fi
}

echo "smoke: Docker $(docker version --format '{{.Server.Version}}, API {{.Server.APIVersion}} (minimum {{.Server.MinAPIVersion}})')"

go build -o "$tmp/aegis-cli" ./clients/cli/cmd/aegis-cli
cli="$tmp/aegis-cli"

# --- Подопытные контейнеры ---
remove_containers # могли остаться от прерванного запуска
docker run -d --name aegis-smoke-app alpine:3 \
  sh -c 'echo hello-stdout; echo hello-stderr >&2; sleep 300' >/dev/null
# -t включает терминал: Docker отдаёт такие логи в другом формате.
docker run -d -t --name aegis-smoke-tty alpine:3 sh -c 'echo hello-tty; sleep 300' >/dev/null
# Завершается с кодом 3, поэтому docker run вернёт ошибку — это ожидаемо.
docker run --name aegis-smoke-stopped alpine:3 sh -c 'exit 3' || true
sleep 1 # даём контейнерам записать логи

# --- Проверки ---
check "server is healthy" "is ok" "$cli" health
check "dashboard page is served" "<title>Aegis</title>" curl -fsS "$AEGIS_SERVER/"
check "dashboard script is served" "containersPanel" curl -fsS "$AEGIS_SERVER/js/containers.js"
check "docker is available" '"docker_ok": true' "$cli" -o json monitor system
check "ps shows the server itself" "aegis-core-api" "$cli" monitor ps
check "ps shows a running container" "aegis-smoke-app" "$cli" monitor ps
check_absent "ps hides stopped containers" "aegis-smoke-stopped" "$cli" monitor ps
check "ps --all shows stopped containers" "aegis-smoke-stopped" "$cli" monitor ps --all
check "ps --all shows the exit code" "Exited (3)" "$cli" monitor ps --all
check "logs: stdout" "hello-stdout" "$cli" monitor logs aegis-smoke-app
check "logs: stderr is marked" "[stderr] hello-stderr" "$cli" monitor logs aegis-smoke-app
check "logs: container with a terminal" "hello-tty" "$cli" monitor logs aegis-smoke-tty
check "logs: unknown container" "404" "$cli" monitor logs aegis-smoke-missing

if [[ "$failed" -ne 0 ]]; then
  echo "smoke: some checks FAILED" >&2
  exit 1
fi
echo "smoke: all checks passed"
