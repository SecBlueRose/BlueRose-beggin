# Aegis — Project Snapshot

> Журнал работ (что, почему, как проверено): [WORKLOG.md](WORKLOG.md).
> Решения по Go-части: [ADR 0002](../adr/0002-go-mvp-implementation.md).

## 1. Текущая структура (реально существующие файлы)
- `go.mod` — один модуль `aegis` на весь репозиторий, внешних зависимостей нет
- `docker-compose.yml`, `.dockerignore`, `.env.example` — запуск среды одной командой
- **clients/cli** — `aegis-cli` ✅
  - `cmd/aegis-cli/main.go` — точка входа
  - `internal/commands/` — `root.go` (флаги, диспетчер), `vault.go`, `monitor.go` + тесты
  - `internal/terminal/` — скрытый ввод секрета (Windows, Linux, macOS, Git Bash) + тесты
  - `internal/api/client.go` — HTTP-клиент Core API + тесты
  - `internal/formatter/formatter.go` — таблицы, JSON, форматы времени/размеров + тесты
- **services/core-api** — Core REST API ✅
  - `cmd/server/main.go` — сборка зависимостей, graceful shutdown, `healthcheck`
  - `Dockerfile` — multi-stage, distroless nonroot
  - `internal/config/` — переменные окружения + валидация
  - `internal/model/` — `errors.go`, `secret.go`, `monitor.go`
  - `internal/repository/` — `secret_memory.go`, `secret_file.go`, `docker.go`
  - `internal/service/` — `cipher.go`, `vault.go`, `monitor.go`
  - `internal/middleware/` — `middleware.go` (логи, recover, заголовки, auth), `authlimit.go`
  - `internal/handler/` — `router.go`, `respond.go`, `vault.go`, `monitor.go`, `web.go`
- **services/sec-engine** (Python) — сканер секретов ✅, остальное заглушки ⏳
  - `app/scanners/secret_scanner.py` — поиск секретов (`--staged`, `--all`, `--history`) + тесты;
    разобранные находки в истории — в `.shieldallow` в корне
- **web** — дашборд ✅ (без сборки и библиотек, ES-модули; отдаёт core-api)
  - `index.html` — разметка всех разделов и окон
  - `css/layout.css` — расположение блоков, `css/darcula.css` — тема
  - `js/app.js` — разделы, токен, строка состояния; `js/api.js` — запросы к API; `js/ui.js` — помощники
  - `js/system.js`, `js/secrets.js`, `js/containers.js` — разделы (`show()` / `hide()`)
- **scripts** — `dev-up.sh` ✅, `install-hooks.sh` ✅ (pre-commit), `bootstrap.sh` ✅ (настройка одной командой),
  `smoke-docker.sh` ✅ (проверка на настоящем Docker)
- `.github/workflows/ci.yml` — gofmt, vet, build, `test -race`, Docker (сборка, `docker compose up`,
  `smoke-docker.sh`), Python, скан секретов

## 2. Что работает (статус по PRD)
| ID | Модуль | Статус |
|---|---|---|
| FR-1 | Core API | ✅ REST API, токен с защитой от подбора, логи, graceful shutdown |
| FR-2 | CLI | ✅ `health`, `version`, `vault ...`, `monitor ...`, `-o json` |
| FR-3 | Vault | ✅ AES-256-GCM, TTL, в памяти или в файле (`AEGIS_VAULT_FILE`, [ADR 0003](../adr/0003-persistent-vault.md)) |
| FR-4 | Monitor | ✅ проверен в CI на настоящем Docker (Linux) |
| FR-5 | Shield | ✅ сканер секретов (файлы и вся история git), pre-commit хук, шаг в CI |
| FR-6 | Web UI | ✅ система, секреты, контейнеры |

## 3. Следующие шаги
MVP готов, последняя версия `v0.2.1`. Дальше — по техническому долгу ниже:
1. Security Engine из ADR 0001: другие сканеры и отчёты.

## 4. Технический долг
- С файлом секретов может работать только один сервер. Для нескольких нужна база
  за тем же интерфейсом `service.SecretStore`.
- Один общий токен API, без ролей и ротации.
- Подбор токена ограничен по адресу соединения (`middleware/authlimit.go`): 10 ошибок — минута
  блокировки. За общим адресом (Docker, прокси) блокируются все сразу.
- Версия Docker API в `docker.go` задана жёстко (1.41). Если новый Docker перестанет её
  поддерживать, это покажет `smoke-docker.sh` в CI: он печатает минимальную версию.
- Docker через `npipe://` (Windows-хост без контейнера) не поддерживается.
- Скрытый ввод секрета (`internal/terminal`): CI проверяет его только на Linux, в Windows
  проверялся вручную, на macOS не проверялся. Секрет вводится одной строкой.
- Нет ключевой ротации для `AEGIS_VAULT_KEY`.
- У JS дашборда нет автотестов, проверяется вручную в браузере.
- Shield не проверяет сообщения коммитов, двоичные файлы и UTF-16; пароли без цифр пропускает.

## 5. Контекст и архитектурные решения
- Монорепозиторий на Go + Python + Web UI.
- Go Standard Layout (cmd/internal). Один Go-модуль; путь импорта = `aegis/` + путь до папки.
- Слои Core API: handler → service → repository; общие структуры — в model.
  Интерфейсы объявляются там, где используются (service, handler).
- Доменные ошибки в `model/errors.go`; handler переводит их в HTTP-статусы.
- Только stdlib, без внешних зависимостей (ADR 0002).
- Дашборд: CSP разрешает только свои файлы `.js` и `.css`, поэтому никаких `<script>` с кодом
  и `style="..."` в HTML. Данные вставляются только как текст (`el()` в `ui.js`), без `innerHTML`.
- Python-сервис: пакет `app/`, зависимости в `pyproject.toml`, тесты в `tests/`.
