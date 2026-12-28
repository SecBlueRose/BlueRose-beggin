"""Aegis Shield: поиск секретов (паролей, токенов, ключей) в git-репозитории.

Запуск (нужен только Python, внешних библиотек нет):
    python -m app.scanners.secret_scanner --staged   # то, что попадёт в коммит
    python -m app.scanners.secret_scanner --all      # все файлы, известные git
    python -m app.scanners.secret_scanner --history  # все коммиты всех веток

Коды возврата: 0 — чисто, 1 — найдены секреты, 2 — сканер не смог отработать.

Как это работает: каждая строка проверяется набором регулярных выражений.
У ключей известных сервисов узнаваемый формат (AWS: "AKIA...", GitHub: "ghp_...").
Для остальных ищем присваивания вида password = "..." и проверяем, похоже ли
значение на случайное (см. shannon_entropy).

Ложное срабатывание можно отключить: добавьте в эту строку комментарий aegis:allow.
Старый коммит так не исправить, поэтому для --history есть файл .shieldallow
в корне репозитория (см. load_allowlist).

Ограничения: двоичные файлы (и текст в UTF-16) и сообщения коммитов
не проверяются, пароль без единой цифры универсальное правило пропустит.
"""

import argparse
import math
import re
import subprocess
import sys
import tempfile
from collections import Counter
from collections.abc import Iterable, Iterator
from dataclasses import dataclass
from pathlib import Path

ALLOW_MARKER = "aegis:allow"
ALLOW_FILE = ".shieldallow"

# Правила для секретов с узнаваемым форматом: (название, шаблон).
# \b — граница слова: не даёт найти "ключ" в середине длинной строки.
SPECIFIC_RULES: list[tuple[str, re.Pattern[str]]] = [
    ("private-key", re.compile(r"-----BEGIN (?:[A-Z0-9]+ ){0,3}PRIVATE KEY")),
    ("aws-access-key", re.compile(r"\b(?:AKIA|ASIA)[A-Z0-9]{16}\b")),
    ("github-token", re.compile(r"\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_\w{40,})")),
    ("gitlab-token", re.compile(r"\bglpat-[\w-]{20,}")),
    ("slack-token", re.compile(r"\bxox[abprs]-[A-Za-z0-9-]{20,}")),
    ("google-api-key", re.compile(r"\bAIza[\w-]{35}")),
    ("stripe-key", re.compile(r"\b[sr]k_live_[A-Za-z0-9]{20,}")),
    ("llm-api-key", re.compile(r"\bsk-[\w-]{32,}")),
    # Пароль внутри адреса: postgres://user:<password>@host
    (
        "url-password",
        re.compile(r"[a-zA-Z][\w+.-]{1,20}://[^\s:/@\"']{1,100}:([^\s:/@\"']{3,200})@"),
    ),
]

# Универсальное правило: слово-маркер, затем знак присваивания, затем значение.
# re.VERBOSE разрешает писать шаблон в несколько строк с комментариями.
GENERIC_RULE = re.compile(
    r"""
    (?:password|passwd|pwd|secret|token|(?:api|access|private|vault)[_-]?key)
    [\w-]{0,40}["']?                       # хвост имени: token_prod, "apiKey"
    (?:\s{0,3}:?\s{0,3}(?:str|string)\b)?  # тип: token: str = ..., token string = ...
    \s{0,5}(?::=|=>|=|:)\s{0,5}            # := (Go), => (JS), = или : (YAML, JSON)
    (?:
        "([^"\s]{12,})"                    # значение в двойных кавычках
      | '([^'\s]{12,})'                    # значение в одинарных кавычках
      | ([A-Za-z0-9+/_-]{16,}={0,2})       # без кавычек, как в .env
        (?![\w.(\[/+-])                    # но не вызов функции и не obj.field
    )
    """,
    re.VERBOSE | re.IGNORECASE,
)

# Порог подобран так: обычные слова ниже, случайные строки выше.
MIN_ENTROPY = 3.0

# Заглушки из документации — не секреты.
PLACEHOLDER_WORDS = ("example", "changeme", "change-me", "placeholder", "your-", "your_")
# С этих символов начинаются подстановки: ${VAR}, <token>, {{ value }}, %VAR%.
PLACEHOLDER_STARTS = ("$", "<", "{", "%")

# Заголовок блока в git diff: "@@ -10,0 +11,3 @@".
# Нужны количество старых строк, номер первой новой строки и количество новых.
HUNK_HEADER = re.compile(r"^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@")

# Так git log начинает каждый коммит (мы сами просим этот формат в history_lines).
COMMIT_HEADER = "commit "
# Сколько символов номера коммита показывать: коротко, но git его однозначно найдёт.
COMMIT_LENGTH = 12

# Общие ключи для git diff и git log.
DIFF_OPTIONS = (
    "--unified=0",  # только изменения, без соседних строк
    # Дальше отключаем личные настройки git, которые меняют формат вывода.
    "--inter-hunk-context=0", "--no-color", "--no-ext-diff", "--no-textconv",
    "--no-renames", "--no-relative", "--src-prefix=a/", "--dst-prefix=b/",
)  # fmt: skip


@dataclass(frozen=True)
class Finding:
    """Одна находка. Сам секрет не храним: отчёт может попасть в логи CI."""

    path: str
    line: int
    rule: str
    masked: str


def shannon_entropy(text: str) -> float:
    """Энтропия Шеннона: насколько строка похожа на случайную (бит на символ).

    "aaaaaaaa" даёт 0, обычные слова — около 2-3, случайные ключи — больше 3.
    """
    total = len(text)
    return -sum(n / total * math.log2(n / total) for n in Counter(text).values())


def mask(secret: str) -> str:
    """Прячет секрет. Начало показываем только у длинных: так его легче найти."""
    return f"{secret[:4]}***" if len(secret) >= 16 else "***"


def is_placeholder(value: str) -> bool:
    """True, если это заглушка или подстановка переменной, а не настоящий секрет."""
    lowered = value.lower()
    return value.startswith(PLACEHOLDER_STARTS) or any(w in lowered for w in PLACEHOLDER_WORDS)


def looks_random(value: str) -> bool:
    """Отличает ключ от обычного текста: есть буквы, цифры и высокая энтропия."""
    return (
        "://" not in value  # token_url = "https://..." — это адрес, а не секрет
        and any(c.isdigit() for c in value)
        and any(c.isalpha() for c in value)
        and shannon_entropy(value) >= MIN_ENTROPY
    )


def matched_value(match: re.Match[str]) -> str:
    """Возвращает сработавшую группу шаблона, а если групп нет — всё совпадение."""
    return next((group for group in match.groups() if group), match.group(0))


def scan_line(path: str, number: int, line: str) -> list[Finding]:
    """Проверяет одну строку всеми правилами."""
    if ALLOW_MARKER in line:
        return []

    findings = []
    for rule, pattern in SPECIFIC_RULES:
        for match in pattern.finditer(line):
            value = matched_value(match)
            if not is_placeholder(value):
                findings.append(Finding(path, number, rule, mask(value)))
    # Точное правило информативнее универсального: не сообщаем об одном дважды.
    if findings:
        return findings

    for match in GENERIC_RULE.finditer(line):
        value = matched_value(match)
        if not is_placeholder(value) and looks_random(value):
            findings.append(Finding(path, number, "generic-secret", mask(value)))
    return findings


def scan_lines(lines: Iterable[tuple[str, int, str]]) -> list[Finding]:
    """Проверяет поток строк вида (файл, номер строки, текст)."""
    return [finding for path, number, text in lines for finding in scan_line(path, number, text)]


def run_git(*args: str) -> str:
    """Запускает git и возвращает вывод. При ошибке бросает CalledProcessError."""
    # Аргументы передаём списком, без shell=True: имя файла не станет командой.
    result = subprocess.run(["git", *args], capture_output=True, check=True)
    return result.stdout.decode("utf-8", errors="replace")


def stream_git(*args: str) -> Iterator[str]:
    """Как run_git, но отдаёт вывод по одной строке.

    История большого проекта — это гигабайты текста, целиком в память её брать нельзя.
    """
    # Ошибки git пишем во временный файл: если их не читать из канала, git может зависнуть.
    with (
        tempfile.TemporaryFile() as errors,
        subprocess.Popen(["git", *args], stdout=subprocess.PIPE, stderr=errors) as process,
    ):
        for raw in process.stdout:
            yield raw.decode("utf-8", errors="replace").removesuffix("\n")
        if process.wait() != 0:
            errors.seek(0)
            raise subprocess.CalledProcessError(
                process.returncode, process.args, stderr=errors.read()
            )


def parse_added_lines(diff: Iterable[str]) -> Iterator[tuple[str, int, str]]:
    """Достаёт из вывода git diff или git log добавленные строки.

    Для git log путь начинается с номера коммита: "1a2b3c4d5e6f:app/config.py".
    Так его понимает и сам git: git show 1a2b3c4d5e6f:app/config.py

    Считаем, сколько строк осталось в текущем блоке. Иначе добавленную строку,
    которая сама начинается с "++ ", можно принять за заголовок файла "+++ ".
    """
    commit = path = ""
    number = old_left = new_left = 0
    for line in diff:
        if old_left or new_left:
            if line.startswith("+"):
                yield path, number, line[1:].rstrip("\r")
                number += 1
                new_left -= 1
            elif line.startswith("-"):
                old_left -= 1
            # Остаётся "\ No newline at end of file" — служебная строка git.
        elif line.startswith(COMMIT_HEADER):
            commit = line.removeprefix(COMMIT_HEADER)[:COMMIT_LENGTH] + ":"
        elif line.startswith("+++ "):
            path = commit + line[4:].rstrip("\t").strip('"').removeprefix("b/")
        elif header := HUNK_HEADER.match(line):
            old_count, start, new_count = header.groups()
            number = int(start)
            # Если количество не указано, git имеет в виду одну строку.
            old_left = int(old_count or 1)
            new_left = int(new_count or 1)


def staged_lines() -> Iterator[tuple[str, int, str]]:
    """Строки, добавленные через git add, то есть содержимое будущего коммита."""
    diff = run_git(
        "-c", "core.quotePath=false",  # русские имена файлов — как есть
        "diff", "--cached", *DIFF_OPTIONS,
    )  # fmt: skip
    return parse_added_lines(diff.split("\n"))


def tracked_lines() -> Iterator[tuple[str, int, str]]:
    """Все строки всех файлов, которые отслеживает git."""
    root = Path(run_git("rev-parse", "--show-toplevel").strip())
    # -z разделяет имена нулевым байтом: пробелы в именах ничего не сломают.
    for name in run_git("-C", str(root), "ls-files", "-z").split("\0"):
        file = root / name
        if not name or not file.is_file():
            continue
        data = file.read_bytes()
        if b"\0" in data[:8000]:  # так же git отличает двоичные файлы
            continue
        text = data.decode("utf-8", errors="replace")
        for number, line in enumerate(text.split("\n"), start=1):
            yield name, number, line.rstrip("\r")


def history_lines() -> Iterator[tuple[str, int, str]]:
    """Строки, которые когда-либо добавил любой коммит любой ветки или тега."""
    log = stream_git(
        "-c", "core.quotePath=false",
        "-c", "log.showRoot=true",      # самый первый коммит тоже показываем целиком
        "log", "--all",
        "--topo-order", "--reverse",    # от старых к новым: найдём, где секрет появился
        "--patch",
        "--diff-merges=first-parent",   # секрет могли вписать и во время слияния
        "--no-show-signature",
        f"--format={COMMIT_HEADER}%H",
        *DIFF_OPTIONS,
    )  # fmt: skip
    return parse_added_lines(log)


def load_allowlist(root: Path) -> set[str]:
    """Читает .shieldallow: находки в истории, которые уже разобрали.

    Одна находка на строке, в том же виде, что и в отчёте. После " #" — комментарий:
        1a2b3c4d5e6f:app/config.py:12  # ключ отозван 1 марта
    """
    file = root / ALLOW_FILE
    if not file.is_file():
        return set()
    lines = file.read_text(encoding="utf-8-sig").splitlines()
    entries = {line.split(" #")[0].strip() for line in lines if not line.startswith("#")}
    return entries - {""}


def scan_history() -> list[Finding]:
    """Проверяет всю историю. Об одной и той же строке сообщает один раз.

    Без этого секрет повторялся бы в отчёте: сначала коммит, потом слияние ветки.
    """
    allowed = load_allowlist(Path(run_git("rev-parse", "--show-toplevel").strip()))
    seen: set[tuple[str, str]] = set()
    findings = []
    for path, number, text in history_lines():
        found = scan_line(path, number, text)
        if not found:
            continue
        key = (path.partition(":")[2], text)  # путь без номера коммита
        if key not in seen:
            seen.add(key)
            if f"{path}:{number}" not in allowed:
                findings += found
    return findings


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Aegis Shield: find secrets in a git repository")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--staged", action="store_true", help="scan lines staged for commit")
    mode.add_argument("--all", action="store_true", help="scan all tracked files")
    mode.add_argument("--history", action="store_true", help="scan every commit of every branch")
    args = parser.parse_args(argv)

    try:
        if args.history:
            # В неполной копии (git clone --depth) старых коммитов нет.
            # Молча ответить "чисто" было бы обманом.
            if run_git("rev-parse", "--is-shallow-repository").strip() == "true":
                print("shield: shallow clone, run: git fetch --unshallow", file=sys.stderr)
                return 2
            findings = scan_history()
        else:
            findings = scan_lines(staged_lines() if args.staged else tracked_lines())
    except subprocess.CalledProcessError as error:
        details = error.stderr.decode("utf-8", errors="replace").strip()
        print(f"shield: git failed: {details}", file=sys.stderr)
        return 2
    except OSError as error:  # git не установлен или файл не читается
        print(f"shield: {error}", file=sys.stderr)
        return 2

    if not findings:
        print("shield: no secrets found")
        return 0

    for finding in findings:
        print(f"{finding.path}:{finding.line}: {finding.rule}: {finding.masked}")
    print(f"shield: {len(findings)} possible secret(s) found", file=sys.stderr)
    if args.history:
        print("shield: replace these secrets: old commits stay readable", file=sys.stderr)
        print(f"shield: done or false positive? add 'commit:path:line' to {ALLOW_FILE}", file=sys.stderr)
    else:
        print(f"shield: false positive? add '{ALLOW_MARKER}' to that line", file=sys.stderr)
    return 1


if __name__ == "__main__":
    # Консоль Windows может быть не в UTF-8, и русское имя файла уронило бы вывод.
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")
    sys.exit(main())
