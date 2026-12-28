"""Тесты сканера секретов.

Фальшивые ключи склеены из частей ("AKIA" + "..."): целиком в файле их нет,
поэтому сканер и защита GitHub не ругаются на сами тесты.
"""

import subprocess
from pathlib import Path

import pytest

from app.scanners.secret_scanner import main, parse_added_lines, scan_line

RANDOM = "x7Kq9" + "ZpL2mWv" + "8RtB4nYc"
AWS_KEY = "AKIA" + "Q3ZX7PLM2RTV9KWB"


@pytest.mark.parametrize(
    ("rule", "line"),
    [
        ("private-key", "-----BEGIN RSA " + "PRIVATE KEY-----"),
        ("private-key", "-----BEGIN " + "PRIVATE KEY-----"),
        ("aws-access-key", f"key = {AWS_KEY}"),
        ("github-token", "ghp_" + "a1B2" * 9),
        ("gitlab-token", "glpat-" + "a1B2" * 5),
        ("slack-token", "xoxb-" + "1234567890-" * 2 + "abc"),
        ("google-api-key", "AIza" + "a1B2c" * 7),
        ("stripe-key", "sk_live_" + "a1B2" * 6),
        ("llm-api-key", "sk-ant-" + "a1B2" * 10),
        ("url-password", "postgres://admin:" + "hunter2@db:5432/app"),
        ("generic-secret", f'password = "{RANDOM}"'),
        ("generic-secret", f"AEGIS_API_TOKEN={RANDOM}"),
        ("generic-secret", f'apiToken := "{RANDOM}"'),
        ("generic-secret", f'token: str = "{RANDOM}"'),
        ("generic-secret", f'{{"api_key": "{RANDOM}"}}'),
    ],
)
def test_finds_secret(rule: str, line: str) -> None:
    assert [finding.rule for finding in scan_line("f", 1, line)] == [rule]


@pytest.mark.parametrize(
    "line",
    [
        "",
        "AEGIS_API_TOKEN=",
        "token = os.environ['AEGIS_API_TOKEN']",
        'token := strings.TrimPrefix(header, "Bearer ")',
        'password = "${DB_PASSWORD_2}"',
        'password = "aaaaaaaaaaaa1"',
        'token_url = "https://auth.host.io/oauth2/token"',
        "postgres://admin:${PASSWORD}@db:5432/app",
        "AKIA" + "IOSFODNN7EXAMPLE",
        f'password = "{RANDOM}"  # aegis:allow',
    ],
)
def test_ignores_safe_line(line: str) -> None:
    assert scan_line("f", 1, line) == []


def test_parse_added_lines() -> None:
    lines = [
        "diff --git a/a.txt b/a.txt",
        "--- a/a.txt",
        "+++ b/a.txt",
        "@@ -1 +1,2 @@",
        "-old",
        "\\ No newline at end of file",
        "+++ not a header",
        "+second",
        "@@ -9,0 +11 @@",
        "+third",
        "diff --git a/my file.txt b/my file.txt",
        "--- /dev/null",
        "+++ b/my file.txt\t",
        "@@ -0,0 +1 @@",
        "+fourth",
        "",
    ]
    assert list(parse_added_lines("\n".join(lines))) == [
        ("a.txt", 1, "++ not a header"),
        ("a.txt", 2, "second"),
        ("a.txt", 11, "third"),
        ("my file.txt", 1, "fourth"),
    ]


@pytest.fixture
def repo(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """Пустой git-репозиторий во временной папке; тест выполняется внутри него."""
    monkeypatch.chdir(tmp_path)
    subprocess.run(["git", "init", "-q"], check=True)
    return tmp_path


@pytest.mark.parametrize("mode", ["--staged", "--all"])
def test_main_reports_secret_without_printing_it(
    repo: Path, capsys: pytest.CaptureFixture[str], mode: str
) -> None:
    (repo / "ключ.txt").write_text(f"ok\n{AWS_KEY}\n", encoding="utf-8")
    subprocess.run(["git", "add", "."], check=True)

    assert main([mode]) == 1
    captured = capsys.readouterr()
    assert "ключ.txt:2: aws-access-key: AKIA***" in captured.out
    assert AWS_KEY not in captured.out + captured.err


def test_staged_checks_index_not_working_copy(repo: Path) -> None:
    file = repo / "a.txt"
    file.write_text(AWS_KEY, encoding="utf-8")
    assert main(["--staged"]) == 0  # git add ещё не было

    subprocess.run(["git", "add", "."], check=True)
    file.write_text("clean", encoding="utf-8")  # на диске чисто, но в индексе секрет
    assert main(["--staged"]) == 1


def test_main_outside_repo_fails(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.chdir(tmp_path)
    # Запрещаем git искать репозиторий в папках выше временной.
    monkeypatch.setenv("GIT_CEILING_DIRECTORIES", str(tmp_path.parent))
    assert main(["--all"]) == 2
