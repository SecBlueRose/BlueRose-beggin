"""Точка входа Aegis Security Engine.

Security Engine отвечает за парсинг логов, запуск SAST/SCA-сканеров
и генерацию отчётов (см. docs/adr/0001-tech-stack-architecture.md).

Подпакеты:
    app.core      — конфигурация и общие утилиты;
    app.parsers   — разбор логов и отчётов сканеров;
    app.scanners  — запуск сканеров (SAST/SCA, поиск секретов);
    app.reporters — генерация отчётов.

Запуск (из папки services/sec-engine):
    python -m app.main
"""


def main() -> None:
    # TODO: загрузить конфигурацию (app.core.config) и запустить сервис.
    print("sec-engine: not implemented yet")


if __name__ == "__main__":
    main()
