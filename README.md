# Aegis

Учебная DevSecOps-платформа: консольный клиент, микросервисный backend,
сканеры безопасности и веб-дашборд в стиле JetBrains IDE.

- Требования к продукту: [docs/PRD.md](docs/PRD.md)
- Выбор стека и архитектуры: [docs/adr/0001-tech-stack-architecture.md](docs/adr/0001-tech-stack-architecture.md)
- Реализация Go-части: [docs/adr/0002-go-mvp-implementation.md](docs/adr/0002-go-mvp-implementation.md)
- Хранение секретов в файле: [docs/adr/0003-persistent-vault.md](docs/adr/0003-persistent-vault.md)
- Текущее состояние разработки: [docs/ai/PROJECT_STATE.md](docs/ai/PROJECT_STATE.md)
- Журнал работ: [docs/ai/WORKLOG.md](docs/ai/WORKLOG.md)

> Статус: **v0.2.1**. Готовы Core API, `aegis-cli`, Aegis Vault, Aegis Monitor,
> Aegis Shield (поиск секретов) и веб-дашборд. Остальной Security Engine — в разработке.

![Дашборд: метрики сервера](docs/images/dashboard-system.png)

![Дашборд: секреты](docs/images/dashboard-secrets.png)

## Ограничения

- Работа с Docker проверяется в CI на Linux при каждом изменении.
  Docker Desktop на Windows и macOS не проверялся.
- На Windows без контейнера сервер не видит Docker Desktop: `npipe://` не поддерживается.
- Без `AEGIS_VAULT_KEY` секреты хранятся в памяти и пропадают при перезапуске сервера.
  Если ключ потерять, сохранённые секреты не восстановить.
- Один общий токен на всех, без отдельных пользователей. Соединение не шифруется (HTTP).
  Не открывайте сервер в интернет.
- После 10 неверных токенов сервер на минуту отказывает этому адресу, даже с верным токеном.
  В Docker у всех клиентов может быть один адрес, тогда ждать придётся всем.
- Shield не проверяет сообщения коммитов, двоичные файлы и UTF-16 и пропускает пароли без цифр.

## Структура репозитория

```text
aegis/
├── clients/
│   └── cli/                     # aegis-cli — консольный клиент (Go)
│       ├── cmd/aegis-cli/       #   точка входа: main.go
│       └── internal/
│           ├── commands/        #   команды: root, vault, monitor
│           ├── api/             #   HTTP-клиент к Core API
│           └── formatter/       #   вывод в терминал
├── services/
│   ├── core-api/                # Core REST API (Go)
│   │   ├── cmd/server/          #   точка входа: main.go
│   │   └── internal/
│   │       ├── config/          #   настройки из переменных окружения
│   │       ├── handler/         #   HTTP-обработчики
│   │       ├── middleware/      #   логирование, аутентификация и т.п.
│   │       ├── service/         #   бизнес-логика
│   │       ├── repository/      #   доступ к данным
│   │       └── model/           #   структуры данных
│   └── sec-engine/              # Security Engine (Python)
│       ├── app/
│       │   ├── core/            #   конфигурация
│       │   ├── parsers/         #   разбор логов и отчётов
│       │   ├── scanners/        #   запуск SAST/SCA-сканеров
│       │   └── reporters/       #   генерация отчётов
│       ├── tests/
│       └── pyproject.toml
├── web/                         # Web UI: HTML/CSS/JS
├── scripts/                     # bash-скрипты: bootstrap, dev-up, git-хуки
├── docs/                        # PRD, ADR, заметки для работы с ИИ (docs/ai)
├── .github/workflows/ci.yml     # CI: сборка и тесты
└── go.mod                       # один Go-модуль «aegis» на весь репозиторий
```

## Правила

- **Go.** Один модуль на весь репозиторий (`go.mod` в корне). В `cmd/<имя>/main.go`
  только запуск, вся логика — в `internal/`. Код из `internal/` одного сервиса
  нельзя импортировать из другого: Go сам следит за изоляцией.
  Тесты лежат рядом с кодом: `config.go` → `config_test.go`.
- **Python.** Код сервиса — в пакете `app/`, тесты — в `tests/`,
  зависимости — в `pyproject.toml`.
- **Секреты** — только в переменных окружения или в `.env` (он в `.gitignore`), никогда в коде.

## Запуск и проверка

Нужны Go 1.27+ и Python 3.11+. Команды выполняются из корня репозитория.

После `git clone` настройте окружение одной командой (в Windows — из Git Bash):

```bash
./scripts/bootstrap.sh
```

```bash
# Go: проверка, сборка и тесты всего Go-кода
go vet ./...
go build ./...
go test ./...

# Запуск сервера (в development токен и ключ можно не задавать)
AEGIS_API_TOKEN=devtoken go run ./services/core-api/cmd/server

# Сборка с номером версии (по умолчанию программы показывают "dev")
go build -ldflags "-X main.version=0.2.1" -o bin/ ./services/core-api/cmd/server
go build -ldflags "-X aegis/clients/cli/internal/commands.Version=0.2.1" -o bin/ ./clients/cli/cmd/aegis-cli

# CLI в другом терминале
export AEGIS_TOKEN=devtoken            # PowerShell: $env:AEGIS_TOKEN="devtoken"
go run ./clients/cli/cmd/aegis-cli help
```

Или всё в Docker одной командой (настройки — в `.env`, шаблон `.env.example`):

```bash
cp .env.example .env    # заполнить AEGIS_API_TOKEN и AEGIS_VAULT_KEY
./scripts/dev-up.sh     # = docker compose up --build -d
```

Проверить, что запущенный Aegis видит контейнеры и их логи (скрипт создаёт
три временных контейнера и потом удаляет их):

```bash
AEGIS_TOKEN=<токен из .env> ./scripts/smoke-docker.sh
```

### Чтобы секреты не пропадали

В Docker достаточно задать `AEGIS_VAULT_KEY` в `.env`: секреты лежат в томе `aegis-vault`.
Без Docker нужны ключ и файл (команды для Git Bash, Linux и macOS):

```bash
openssl rand -base64 32                 # создать ключ один раз и сохранить
export AEGIS_VAULT_KEY=<ключ>
export AEGIS_VAULT_FILE=data/vault.json # папка data уже в .gitignore
AEGIS_API_TOKEN=devtoken go run ./services/core-api/cmd/server
```

### Веб-дашборд

Откройте http://localhost:8080 и введите токен — значение `AEGIS_API_TOKEN` сервера.
Разделы: метрики сервера, секреты, контейнеры Docker с логами.

Папку с файлами дашборда задаёт `AEGIS_WEB_DIR` (по умолчанию `web`, пусто — выключить).

### aegis-cli

```bash
aegis-cli health                                        # сервер доступен?
aegis-cli vault put db-pass --ttl 30m                   # спросит секрет, на экране его не видно
aegis-cli vault put tls-key < key.pem                   # секрет из файла (не в PowerShell)
aegis-cli vault list                                    # имена и срок жизни, без значений
aegis-cli vault get db-pass                             # печатает только значение
aegis-cli vault delete db-pass
aegis-cli monitor ps --all                              # контейнеры Docker
aegis-cli monitor logs aegis-core-api --tail 50
aegis-cli monitor system                                # метрики сервера
aegis-cli -o json vault list                            # JSON для скриптов и jq
```

Адрес сервера — `--server` или `AEGIS_SERVER` (по умолчанию `http://localhost:8080`),
токен — `AEGIS_TOKEN`. Описание REST API — в [docs/ai/WORKLOG.md](docs/ai/WORKLOG.md#api).

```powershell
# Python (Windows PowerShell); в Linux/macOS вместо Activate.ps1: source .venv/bin/activate
python -m venv .venv
.venv\Scripts\Activate.ps1

cd services/sec-engine
pip install -e ".[dev]"
ruff check .
pytest
```

### Aegis Shield

Проверяет каждый коммит на пароли, токены и ключи. Установить один раз после `git clone`
(в Windows — из Git Bash):

```bash
./scripts/install-hooks.sh
```

Проверить весь репозиторий вручную (из `services/sec-engine`):

```bash
python -m app.scanners.secret_scanner --all       # файлы, какие они сейчас
python -m app.scanners.secret_scanner --history   # все коммиты всех веток
```

Удалённый из файла секрет остаётся в старых коммитах, его находит `--history`. Такой секрет нужно
заменить на новый. После этого (или если тревога ложная) добавьте находку в `.shieldallow`
в виде `коммит:файл:строка`.

Те же проверки запускает CI на каждый push в `main` и на каждый pull request.
