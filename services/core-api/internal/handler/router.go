package handler

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"aegis/services/core-api/internal/middleware"
	"aegis/services/core-api/internal/model"
)

// VaultAPI — методы Vault, которые нужны HTTP-слою
// (реализация: service.VaultService).
type VaultAPI interface {
	Put(ctx context.Context, name, value string, ttl time.Duration) (model.SecretMeta, error)
	Get(ctx context.Context, name string) (model.SecretValue, error)
	Delete(ctx context.Context, name string) error
	List(ctx context.Context) ([]model.SecretMeta, error)
}

// MonitorAPI — методы Monitor, которые нужны HTTP-слою
// (реализация: service.MonitorService).
type MonitorAPI interface {
	Containers(ctx context.Context, all bool) ([]model.Container, error)
	Logs(ctx context.Context, id string, tail int) (model.ContainerLogs, error)
	System(ctx context.Context) model.SystemInfo
}

// Options — зависимости HTTP-слоя.
type Options struct {
	Vault    VaultAPI
	Monitor  MonitorAPI
	Logger   *slog.Logger
	APIToken string // пусто — аутентификация выключена
	Version  string
	WebDir   string // папка с файлами дашборда; пусто — дашборд выключен
}

// handlers хранит зависимости, к которым обращаются методы-обработчики.
type handlers struct {
	vault   VaultAPI
	monitor MonitorAPI
	logger  *slog.Logger
	version string
}

// New собирает HTTP-обработчик всего сервера: API и веб-дашборд.
//
// Маршруты (паттерны вида "МЕТОД /путь/{параметр}" поддерживает
// стандартный http.ServeMux начиная с Go 1.22):
//
//	GET    /healthz                         — проверка живости (без токена)
//	GET    /api/v1/system                   — системные метрики
//	GET    /api/v1/secrets                  — список секретов (без значений)
//	PUT    /api/v1/secrets/{name}           — сохранить секрет
//	GET    /api/v1/secrets/{name}           — прочитать секрет
//	DELETE /api/v1/secrets/{name}           — удалить секрет
//	GET    /api/v1/containers?all=true      — контейнеры Docker
//	GET    /api/v1/containers/{id}/logs?tail=100 — логи контейнера
//	GET    /                                — файлы веб-дашборда (без токена)
func New(opts Options) http.Handler {
	h := &handlers{vault: opts.Vault, monitor: opts.Monitor, logger: opts.Logger, version: opts.Version}

	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/system", h.system)
	api.HandleFunc("GET /api/v1/secrets", h.listSecrets)
	api.HandleFunc("PUT /api/v1/secrets/{name}", h.putSecret)
	api.HandleFunc("GET /api/v1/secrets/{name}", h.getSecret)
	api.HandleFunc("DELETE /api/v1/secrets/{name}", h.deleteSecret)
	api.HandleFunc("GET /api/v1/containers", h.listContainers)
	api.HandleFunc("GET /api/v1/containers/{id}/logs", h.containerLogs)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", h.health)
	// Всё под /api/ требует токен; /healthz открыт для Docker healthcheck.
	root.Handle("/api/", middleware.BearerAuth(opts.APIToken)(api))
	// "/" ловит всё, что не подошло маршрутам выше: ServeMux всегда выбирает
	// самый точный путь. Писать "GET /" нельзя: такой паттерн конфликтует
	// с "/api/", и сервер упадёт при старте. Метод проверяет webHandler.
	if opts.WebDir != "" {
		root.Handle("/", webHandler(opts.WebDir))
	}

	// Logging снаружи, чтобы в лог попадали и ответы 500 от Recover.
	return middleware.Chain(root,
		middleware.Logging(opts.Logger),
		middleware.Recover(opts.Logger),
		middleware.SecurityHeaders,
	)
}

func (h *handlers) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": h.version})
}
