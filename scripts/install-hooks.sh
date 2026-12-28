#!/usr/bin/env bash
# install-hooks.sh — установка git-хуков проекта (Aegis Shield, FR-5).
#
#   ./scripts/install-hooks.sh
#
# Ставит pre-commit: git запускает его перед каждым коммитом, и если сканер
# нашёл секрет, коммит отменяется. Папка .git/hooks в репозиторий не входит,
# поэтому скрипт нужно один раз запустить после git clone.
set -euo pipefail

# Переходим в корень репозитория, откуда бы ни запустили скрипт.
cd "$(dirname "$0")/.."

hooks_dir="$(git rev-parse --git-path hooks)"
hook="$hooks_dir/pre-commit"
marker="# aegis-shield"

# Чужой хук не трогаем: вдруг он кому-то нужен. Свой обновляем.
if [[ -e "$hook" ]] && ! grep -qF "$marker" "$hook"; then
  echo "install-hooks.sh: $hook already exists and is not ours, leaving it as is" >&2
  exit 1
fi

mkdir -p "$hooks_dir"
# 'HOOK' в кавычках: переменные внутри подставятся при запуске хука, а не сейчас.
cat > "$hook" <<'HOOK'
#!/usr/bin/env bash
# aegis-shield: проверка коммита на секреты. Создан scripts/install-hooks.sh.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
engine="$root/services/sec-engine"

# Хук общий для всех веток, а в старых ветках сканера ещё нет.
if [[ ! -f "$engine/app/scanners/secret_scanner.py" ]]; then
  echo "shield: scanner not found in this branch, commit is NOT checked" >&2
  exit 0
fi

# Берём первый рабочий Python 3.11+: сначала из .venv, затем системный.
for python in "$root/.venv/Scripts/python.exe" "$root/.venv/bin/python" python3 python; do
  if "$python" -c 'import sys; sys.exit(sys.version_info < (3, 11))' >/dev/null 2>&1; then
    # -P: не искать модули в текущей папке, то есть в корне проекта. Иначе
    # лежащий там app.py или re.py запустился бы вместо настоящего модуля.
    PYTHONPATH="$engine" exec "$python" -P -m app.scanners.secret_scanner --staged
  fi
done

# Без проверки не пропускаем: иначе защита отключилась бы незаметно.
echo "shield: Python 3.11+ not found, commit blocked" >&2
exit 1
HOOK
chmod +x "$hook"

echo "install-hooks.sh: pre-commit hook installed: $hook"
