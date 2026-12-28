# Aegis — журнал работ

Инженерный журнал: что сделано, почему, как проверено, что осталось.
Новые записи — сверху.

---

## 2026-12-28 — проверка на настоящем Docker в CI

* `scripts/smoke-docker.sh`: 13 проверок через `aegis-cli` и `curl` на контейнерах с известными
  логами (список, остановленные, код выхода, stdout, stderr, логи с терминалом, неизвестный контейнер).
* CI поднимает среду через `docker compose up` в режиме `production` и запускает этот скрипт.
  Токен и ключ одноразовые.
* Результат: Docker 29.4.2 (API 1.54, минимум 1.40), все проверки прошли, код менять не пришлось.
* Не проверено: Docker Desktop на Windows и macOS. Раздел «Контейнеры» в браузере смотрели
  на имитации Docker; данные он берёт из того же API, что и CLI.

---

## 2026-12-28 — подготовка v0.1

Проверка по PRD на собранных программах версии 0.1.0, сервер в режиме `production`:

| ID | Что проверено | Итог |
|---|---|---|
| FR-1 | отказ запускаться без токена и ключа, `healthcheck`, 401 с чужим токеном | ✅ |
| FR-2 | `version`, `health`, `vault`, `monitor`, `-o json`, коды выхода | ✅ |
| FR-3 | запись, чтение, удаление, истечение TTL, значения нет в логах | ✅ |
| FR-4 | `monitor system`; без Docker `monitor ps` честно отвечает 503 | ⚠ настоящий Docker не проверен |
| FR-5 | хук на каждом коммите, скан репозитория в CI | ✅ |
| FR-6 | страница открывается, API без токена закрыт, разделы работают | ⚠ контейнеры — на имитации |
| NFR | образ собирается в CI | ⚠ `docker compose up` не запускался |

**Решение:** выпускаем v0.1 без проверки на Docker, ограничения перечислены в README.

Скриншоты в `docs/images` сняты с демо-данными, имя компьютера на них заменено.

---

## 2026-12-28 — FR-6 Web UI: дашборд; `bootstrap.sh`

**Что сделано**
* `handler/web.go`: свой CSP для страниц (`script-src 'self'` и т.д.), для API остался строгий.
* Docker-образ: папка `web` копируется в `/web`, `AEGIS_WEB_DIR=/web`.
* `web/`: каркас, тёмная тема, вход по токену, индикатор связи, разделы «Система»
  (обновление раз в 3 с), «Секреты» (список, добавление, просмотр, удаление), «Контейнеры» (список, логи).
* `scripts/bootstrap.sh`: проверка Go и Python, `.venv`, git-хук.

**Решения**
* Токен — в `sessionStorage`: живёт до закрытия вкладки. `localStorage` хранил бы его на диске.
* Значение секрета запрашивается только по кнопке и стирается со страницы при уходе из раздела.
* Поле значения — `textarea`: `input` склеил бы многострочный ключ в одну строку.

**Подводные камни**
* Событие `close` у `<dialog>` приходит с задержкой. Если ждать ответа через него, два
  окна подряд путают ответы, и отменённое удаление может выполниться. Ответ берём из нажатия.
* Ответ сервера может прийти после ухода из раздела: каждый раздел проверяет номер запроса.

**Как проверено:** `gofmt`, `go vet`, `go test ./...`, `ruff`, `pytest`; дашборд вручную в браузере
(ширина 375, 703 и 1280); «Контейнеры» — на имитации Docker Engine; `bootstrap.sh` — во временном
клоне (первый и повторный запуск, старый Go, без Go).

**Не проверено:** сборка образа с `web` и дашборд на настоящем Docker (Docker не установлен).

---

## 2026-12-28 — FR-6 Web UI, шаг 2: раздача файлов дашборда

* `handler/web.go`: файлы из `AEGIS_WEB_DIR` по адресу `/`, без токена, только GET и HEAD.
  Список файлов в папках закрыт. `/api/` по-прежнему требует токен.
* `main.go`: предупреждение в логе, если `index.html` не найден.
* Подводный камень: паттерн `GET /` конфликтует с `/api/` в `http.ServeMux` (паника
  при старте), поэтому маршрут — `/`, а метод проверяет сам обработчик.
* Проверено: `gofmt -l .`, `go vet ./...`, `go test ./...`, страница в браузере.

---

## 2026-12-28 — FR-6 Web UI, шаг 1: настройка `AEGIS_WEB_DIR`

* `config.go`: поле `WebDir` — папка с файлами дашборда. По умолчанию `web`,
  пустое значение выключает дашборд.
* Наличие папки при старте не проверяется: в Docker-образе её пока нет, и API
  должен работать без дашборда.
* Проверено: `gofmt -l .`, `go vet ./...`, `go test ./...`.

---

## 2026-12-28 — FR-5 Shield: сканер секретов и pre-commit хук

**Что сделано**
* `services/sec-engine/app/scanners/secret_scanner.py` — правила для ключей известных
  сервисов и универсальное правило с проверкой энтропии. Только stdlib: хук работает без `.venv`.
* `scripts/install-hooks.sh` — ставит pre-commit; чужой хук не перезаписывает.
* CI: скан всех файлов репозитория (хук можно обойти через `--no-verify`).

**Решения**
* Хук проверяет индекс, а не файлы на диске: в коммит попадает именно индекс.
* Секрет в отчёте замаскирован: вывод виден в логах CI.
* Нет Python 3.11+ — коммит блокируется. Нет сканера в ветке — предупреждение.
* Ложное срабатывание отключается комментарием `aegis:allow` в строке.

**Как проверено:** `ruff check .`, `pytest`; хук вживую во временном клоне
(чистый коммит, секрет, запуск из подпапки, ветка без сканера, чужой хук).

---

## 2026-12-18 — Go-часть MVP: Core API, CLI, Vault, Monitor

**Цель:** реализовать по [PRD](../PRD.md) всё, что относится к Go:
FR-1 (Core API), FR-2 (CLI), FR-3 (Vault), FR-4 (Monitor) + Docker Compose (NFR).
FR-5 (Shield) по ADR 0001 — зона Python sec-engine, FR-6 — web; не трогались.

### Что сделано

**Core API** (`services/core-api`)
| Слой | Файлы | Что внутри |
|---|---|---|
| config | `config.go` | PORT, ENV, токен, ключ Vault, TTL, DOCKER_HOST; валидация, fail-fast в production |
| model | `errors.go`, `secret.go`, `monitor.go` | доменные ошибки (NotFound/InvalidArgument/Unavailable), DTO |
| repository | `secret_memory.go`, `docker.go` | in-memory хранилище секретов; read-only клиент Docker Engine API |
| service | `cipher.go`, `vault.go`, `monitor.go` | AES-256-GCM; логика Vault (TTL, валидация, janitor); Monitor + системные метрики |
| middleware | `middleware.go` | Logging, Recover, SecurityHeaders, BearerAuth, Chain |
| handler | `router.go`, `respond.go`, `vault.go`, `monitor.go` | маршруты, JSON, маппинг ошибок → HTTP-статусы |
| cmd | `server/main.go` | сборка зависимостей, таймауты, graceful shutdown, режим `healthcheck` |

**CLI** (`clients/cli`): `api/client.go` (HTTP-клиент), `formatter/formatter.go`
(таблицы/JSON), `commands/{root,vault,monitor}.go`.

**Инфраструктура:** `services/core-api/Dockerfile` (multi-stage, distroless nonroot),
`docker-compose.yml` (харденинг), `.dockerignore`, `.env.example`, `scripts/dev-up.sh`,
CI: gofmt, `go test -race`, сборка Docker-образа.

**Документация:** ADR 0002, этот журнал, PROJECT_STATE.md, README (API и CLI).

### API
| Метод | Путь | Описание |
|---|---|---|
| GET | `/healthz` | живость (без токена) |
| GET | `/api/v1/system` | метрики процесса/хоста, статус Docker |
| GET | `/api/v1/secrets` | список секретов без значений |
| PUT | `/api/v1/secrets/{name}` | `{"value":"...","ttl":"1h"}` — сохранить |
| GET | `/api/v1/secrets/{name}` | прочитать значение |
| DELETE | `/api/v1/secrets/{name}` | удалить (204) |
| GET | `/api/v1/containers?all=true` | контейнеры Docker |
| GET | `/api/v1/containers/{id}/logs?tail=100` | логи контейнера |

### Как проверено
* `go vet ./...`, `gofmt -l .` — чисто; `go test ./...` — все 8 пакетов с тестами зелёные.
* Тесты по слоям: табличные тесты конфига; шифр (round-trip, подмена шифротекста,
  чужой AAD, чужой ключ); Vault с «поддельными часами» (TTL без sleep);
  клиент Docker против фейкового Docker Engine (кадры логов, TTY, 404, path traversal);
  HTTP сквозь настоящий Vault (жизненный цикл секрета, 400/401/404/405/503);
  CLI целиком через `Run()` против фейкового сервера.
* Ручной e2e: собранные `core-api.exe` + `aegis-cli.exe` — health, put/list/get,
  истечение TTL (2s), 401 без токена, 400 на плохое имя, 503 без Docker,
  security-заголовки в ответе.
* `docker compose config` — валиден.

### Что НЕ проверено (и почему)
* `docker build` и Monitor на живом Docker — Docker Desktop не был запущен.
  Проверить: `docker compose up --build -d`, затем `aegis-cli monitor ps`.
* `go test -race` локально — на Windows нет gcc (cgo). Добавлен в CI.

### Решения
См. [ADR 0002](../adr/0002-go-mvp-implementation.md): stdlib без зависимостей,
AES-GCM + AAD, in-memory store, read-only docker.sock, constant-time токен.

### Подводные камни, на которые наступать не надо
* **nil-интерфейс в Go.** `var x Iface = (*T)(nil)` — это НЕ nil. В `main.go`
  DockerClient присваивается интерфейсу только при успешном создании.
* **Логи Docker без TTY** приходят мультиплексированными (8-байтовые заголовки),
  с TTY — сырым текстом. Поэтому перед чтением логов делается inspect.
* **`flag` останавливается на первом позиционном аргументе** — `parseArgs`
  в `commands/root.go` позволяет писать флаги в любом месте.
* **`:ro` на docker.sock** не делает Docker API read-only — защищает только код клиента.
