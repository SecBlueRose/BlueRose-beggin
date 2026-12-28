# syntax=docker/dockerfile:1
#
# Образ Core API. Сборка из КОРНЯ репозитория (там лежит go.mod):
#   docker build -f services/core-api/Dockerfile -t aegis/core-api .
#
# Multi-stage build: в первой стадии есть весь Go toolchain (~300 МБ),
# во вторую копируем только готовый бинарник. Итоговый образ ~10 МБ,
# без shell и пакетного менеджера — атакующему почти не на что опереться.

# --- Стадия 1: сборка ---
FROM golang:1.27-alpine AS build
WORKDIR /src

# Сначала только go.mod: слой с зависимостями кэшируется и не
# пересобирается, пока go.mod не изменился.
COPY go.mod ./
RUN go mod download

COPY services/core-api ./services/core-api

ARG VERSION=dev
# CGO_ENABLED=0 — статический бинарник, не нужен libc в образе.
# -trimpath убирает локальные пути из бинарника, -s -w — отладочную информацию.
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/core-api ./services/core-api/cmd/server
# Пустая папка для файла с секретами. Создаём здесь: в итоговом образе нет mkdir.
RUN mkdir -p /out/data

# --- Стадия 2: запуск ---
# distroless/static: только CA-сертификаты, tzdata и пользователь nonroot.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/core-api /core-api
# Файлы веб-дашборда. Путь абсолютный: рабочая папка в образе — не корень.
COPY web /web
ENV AEGIS_WEB_DIR=/web
# Папка для секретов принадлежит nonroot (65532), иначе сервер не сможет в неё писать.
# Том Docker при создании берёт владельца отсюда.
COPY --from=build --chown=65532:65532 /out/data /data

# Никогда не запускаем сервис от root.
USER nonroot:nonroot
EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/core-api", "healthcheck"]

ENTRYPOINT ["/core-api"]
