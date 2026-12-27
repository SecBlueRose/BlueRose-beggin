"""Smoke-тест: пакет app импортируется — значит, структура сервиса собрана верно."""

import importlib


def test_app_main_imports() -> None:
    module = importlib.import_module("app.main")
    assert hasattr(module, "main")
