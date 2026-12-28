"""Тесты pre-commit хука: делаем настоящие коммиты в маленьком репозитории.

Остальные тесты проверяют сканер изнутри, а здесь важно, как его запускает
git: из корня чужого проекта, где могут лежать файлы с любыми именами.
"""

import os
import shutil
import subprocess
import sys
from collections.abc import Callable
from pathlib import Path

import pytest

PROJECT = Path(__file__).resolve().parents[3]
AWS_KEY = "AKIA" + "Q3ZX7PLM2RTV9KWB"  # склеен из частей, см. test_secret_scanner.py

Git = Callable[..., subprocess.CompletedProcess[str]]


@pytest.fixture
def repo(tmp_path: Path) -> Path:
    """Папка с копией сканера и установщика хука — как в настоящем проекте."""
    root = tmp_path / "repo"
    (root / "scripts").mkdir(parents=True)
    shutil.copy(PROJECT / "scripts/install-hooks.sh", root / "scripts")
    shutil.copytree(
        PROJECT / "services/sec-engine/app",
        root / "services/sec-engine/app",
        ignore=shutil.ignore_patterns("__pycache__"),
    )
    return root


@pytest.fixture
def git(repo: Path, tmp_path: Path) -> Git:
    """Функция для запуска git в репозитории с уже установленным хуком."""
    # Личные настройки git (например, своя папка хуков) не должны влиять на тест.
    config = tmp_path / "gitconfig"
    config.write_text("[user]\n\tname = test\n\temail = test@example.invalid\n", encoding="utf-8")
    env = {
        **os.environ,
        "GIT_CONFIG_GLOBAL": str(config),
        # Хук ищет python в PATH. Добавляем тот, которым запущены тесты: он точно есть.
        "PATH": str(Path(sys.executable).parent) + os.pathsep + os.environ["PATH"],
    }

    def run(*args: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            ["git", *args],
            cwd=repo,
            env=env,
            check=False,  # код возврата проверяет сам тест
            capture_output=True,
            encoding="utf-8",
            errors="replace",
        )

    assert run("init", "-q").returncode == 0
    # Алиас с "!" выполняет сам git своим bash. Просто вызвать "bash" нельзя:
    # в Windows под этим именем может оказаться WSL.
    installed = run("-c", "alias.setup=!./scripts/install-hooks.sh", "setup")
    assert installed.returncode == 0, installed.stderr
    return run


# Имена, которые совпадают с пакетом сканера (app) и модулем Python (re):
# раньше хук находил их раньше настоящих и запускал.
@pytest.mark.parametrize("name", ["main.py", "app.py", "app/__init__.py", "re.py"])
def test_hook_ignores_project_files(repo: Path, git: Git, name: str) -> None:
    file = repo / name
    file.parent.mkdir(exist_ok=True)
    # Если хук запустит этот файл, рядом появится executed.txt.
    code = "open('executed.txt', 'w').close()\n"
    file.write_text(code, encoding="utf-8")
    git("add", name)

    clean = git("commit", "-m", "clean")
    assert clean.returncode == 0, clean.stderr
    assert not (repo / "executed.txt").exists(), "hook executed a project file"

    file.write_text(code + f"key = '{AWS_KEY}'\n", encoding="utf-8")
    git("add", name)
    leak = git("commit", "-m", "leak")
    assert leak.returncode != 0
    assert f"{name}:2: aws-access-key" in leak.stdout + leak.stderr
