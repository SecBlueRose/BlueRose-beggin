"""Тесты поиска секретов в истории git (secret_scanner --history).

Главный случай: секрет закоммитили, потом удалили. В файлах его уже нет,
но любой, кто скачал репозиторий, достанет его из старого коммита.
"""

import subprocess
from pathlib import Path

import pytest

from app.scanners.secret_scanner import main

AWS_KEY = "AKIA" + "Q3ZX7PLM2RTV9KWB"  # склеен из частей, см. test_secret_scanner.py


def git(*args: str) -> str:
    """Запускает git в текущей папке и возвращает его вывод."""
    result = subprocess.run(["git", *args], capture_output=True, check=True)
    return result.stdout.decode("utf-8").strip()


def commit(name: str, text: str) -> str:
    """Записывает файл, коммитит его и возвращает номер коммита, как в отчёте сканера."""
    Path(name).write_text(text, encoding="utf-8")
    git("add", ".")
    git("commit", "-q", "-m", f"change {name}")
    return git("rev-parse", "HEAD")[:12]


@pytest.fixture
def repo(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> Path:
    """Репозиторий с одним чистым коммитом; тест выполняется внутри него."""
    # Личные настройки git заменяем своими. Нарочно берём те, что меняют вывод
    # git log: сканер не должен от них зависеть.
    config = tmp_path / "gitconfig"
    config.write_text(
        "[user]\n\tname = test\n\temail = test@example.invalid\n"
        "[init]\n\tdefaultBranch = main\n"
        "[log]\n\tshowRoot = false\n"
        "[color]\n\tui = always\n"
        "[diff]\n\tnoprefix = true\n\tinterHunkContext = 10\n",
        encoding="utf-8",
    )
    monkeypatch.setenv("GIT_CONFIG_GLOBAL", str(config))
    root = tmp_path / "repo"
    root.mkdir()
    monkeypatch.chdir(root)
    git("init", "-q")
    commit("README.md", "hello\n")
    return root


def test_clean_history(repo: Path) -> None:
    assert main(["--history"]) == 0


def test_repo_without_commits(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.chdir(tmp_path)
    git("init", "-q")
    assert main(["--history"]) == 0


def test_finds_deleted_secret(repo: Path, capsys: pytest.CaptureFixture[str]) -> None:
    leaked = commit("ключ.txt", f"ok\n{AWS_KEY}\n")
    commit("ключ.txt", "ok\n")

    assert main(["--all"]) == 0  # в файлах уже чисто
    capsys.readouterr()

    assert main(["--history"]) == 1
    captured = capsys.readouterr()
    assert captured.out == f"{leaked}:ключ.txt:2: aws-access-key: AKIA***\n"
    assert AWS_KEY not in captured.out + captured.err


def test_finds_secret_in_first_commit(repo: Path) -> None:
    git("checkout", "-q", "--orphan", "other")  # ветка с собственным первым коммитом
    commit("a.txt", AWS_KEY)
    assert main(["--history"]) == 1


def test_finds_secret_in_unmerged_branch(repo: Path) -> None:
    git("switch", "-q", "-c", "feature")
    commit("a.txt", AWS_KEY)
    git("switch", "-q", "main")
    assert main(["--history"]) == 1


def test_reports_merged_secret_once(repo: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Секрет виден и в коммите ветки, и в слиянии, а показать нужно место появления."""
    git("switch", "-q", "-c", "feature")
    leaked = commit("a.txt", AWS_KEY)
    git("switch", "-q", "main")
    commit("b.txt", "other work\n")
    git("merge", "-q", "--no-edit", "feature")

    assert main(["--history"]) == 1
    assert capsys.readouterr().out == f"{leaked}:a.txt:1: aws-access-key: AKIA***\n"


def test_finds_secret_added_during_merge(repo: Path) -> None:
    """Секрета нет ни в одной из веток: его вписали прямо в коммит слияния."""
    git("switch", "-q", "-c", "feature")
    commit("a.txt", "feature\n")
    git("switch", "-q", "main")
    commit("b.txt", "main\n")
    git("merge", "-q", "--no-commit", "--no-ff", "feature")
    commit("a.txt", f"feature\n{AWS_KEY}\n")

    assert main(["--history"]) == 1


def test_nearby_changes_do_not_break_paths(repo: Path, capsys: pytest.CaptureFixture[str]) -> None:
    """Настройка interHunkContext склеивает соседние правки, и сканер путал бы файлы."""
    commit("a.txt", "1\n2\n3\n4\n5\n")
    Path("a.txt").write_text("one\n2\n3\n4\nfive\n", encoding="utf-8")
    leaked = commit("b.txt", AWS_KEY)

    assert main(["--history"]) == 1
    assert capsys.readouterr().out == f"{leaked}:b.txt:1: aws-access-key: AKIA***\n"


def test_allowlist_hides_only_listed_finding(
    repo: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    first = commit("a.txt", AWS_KEY)
    second = commit("b.txt", AWS_KEY)
    allow_file = repo / ".shieldallow"

    allow_file.write_text(f"# разобрано\n\n{first}:a.txt:1  # отозван\n", encoding="utf-8")
    assert main(["--history"]) == 1
    assert capsys.readouterr().out == f"{second}:b.txt:1: aws-access-key: AKIA***\n"

    allow_file.write_text(f"{first}:a.txt:1\n{second}:b.txt:1\n", encoding="utf-8")
    assert main(["--history"]) == 0


def test_shallow_clone_is_an_error(
    repo: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
) -> None:
    """В неполной копии старых коммитов нет, и ответ "чисто" был бы неправдой."""
    commit("a.txt", AWS_KEY)
    commit("a.txt", "clean\n")
    git("clone", "-q", "--depth", "1", repo.as_uri(), str(tmp_path / "shallow"))
    monkeypatch.chdir(tmp_path / "shallow")

    assert main(["--history"]) == 2
    assert "shallow clone" in capsys.readouterr().err


def test_outside_repo_fails(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.chdir(tmp_path)
    monkeypatch.setenv("GIT_CEILING_DIRECTORIES", str(tmp_path.parent))
    assert main(["--history"]) == 2
