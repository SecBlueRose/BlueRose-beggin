#!/usr/bin/env bash
# bootstrap.sh — первичная настройка окружения разработчика одной командой.
#
#   ./scripts/bootstrap.sh       # в Windows запускать из Git Bash
#
# Что делает:
#   1. Проверяет, что установлены Go и Python нужных версий.
#   2. Создаёт .venv и ставит туда зависимости sec-engine.
#   3. Устанавливает git-хук, который ищет секреты в коммитах.
# Запускать можно повторно: готовое .venv не пересоздаётся.
set -euo pipefail

# Переходим в корень репозитория, откуда бы ни запустили скрипт.
cd "$(dirname "$0")/.."

fail() {
  echo "bootstrap.sh: $1" >&2
  exit 1
}

# version_ok <есть> <нужно>: sort -V сортирует версии по-человечески (1.9 < 1.27).
# Если меньшая из двух — нужная, значит установленная не старее.
version_ok() {
  [[ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -n 1)" == "$2" ]]
}

# --- 1. Go ---
# Нужную версию берём из go.mod, чтобы не хранить её в двух местах.
go_want="$(awk '$1 == "go" { print $2 }' go.mod | tr -d '\r')"
command -v go >/dev/null || fail "Go not found, install Go $go_want or newer: https://go.dev/dl/"
# GOTOOLCHAIN=local: показать установленную версию, а не скачивать новую.
# Вывод: "go version go1.27.5 windows/amd64" — берём третье слово без "go".
go_have="$(GOTOOLCHAIN=local go version | awk '{ sub(/^go/, "", $3); print $3 }')"
version_ok "$go_have" "$go_want" || fail "Go $go_have is too old, need $go_want or newer"
echo "bootstrap.sh: Go $go_have ok"

# --- 2. Python и зависимости ---
python=""
for candidate in python3 python; do
  # Проверяем запуском: в Windows python3 бывает заглушкой, ведущей в магазин.
  if "$candidate" -c 'import sys; sys.exit(sys.version_info < (3, 11))' >/dev/null 2>&1; then
    python="$candidate"
    break
  fi
done
[[ -n "$python" ]] || fail "Python 3.11 or newer not found: https://www.python.org/downloads/"
echo "bootstrap.sh: $("$python" --version) ok"

# В Windows программы .venv лежат в Scripts, в Linux и macOS — в bin.
venv_python() {
  if [[ -x .venv/Scripts/python.exe ]]; then
    echo .venv/Scripts/python.exe
  elif [[ -x .venv/bin/python ]]; then
    echo .venv/bin/python
  fi
}

if [[ -z "$(venv_python)" ]]; then
  echo "bootstrap.sh: creating .venv"
  "$python" -m venv .venv
fi
echo "bootstrap.sh: installing Python dependencies"
"$(venv_python)" -m pip install --quiet --disable-pip-version-check -e "services/sec-engine[dev]"

# --- 3. Git-хук ---
# Чужой pre-commit хук скрипт не заменит. Это не повод прерывать настройку.
./scripts/install-hooks.sh || echo "bootstrap.sh: hook NOT installed, see the message above" >&2

echo "bootstrap.sh: done"
