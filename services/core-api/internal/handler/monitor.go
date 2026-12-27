package handler

import (
	"fmt"
	"net/http"
	"strconv"

	"aegis/services/core-api/internal/model"
)

// system: GET /api/v1/system → метрики процесса и хоста.
func (h *handlers) system(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.monitor.System(r.Context()))
}

// listContainers: GET /api/v1/containers?all=true → {"containers": [...]}
func (h *handlers) listContainers(w http.ResponseWriter, r *http.Request) {
	all := false
	if raw := r.URL.Query().Get("all"); raw != "" {
		var err error
		if all, err = strconv.ParseBool(raw); err != nil {
			writeError(w, r, h.logger, fmt.Errorf("%w: all must be true or false", model.ErrInvalidArgument))
			return
		}
	}

	containers, err := h.monitor.Containers(r.Context(), all)
	if err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"containers": containers})
}

// containerLogs: GET /api/v1/containers/{id}/logs?tail=100
func (h *handlers) containerLogs(w http.ResponseWriter, r *http.Request) {
	tail := 0 // 0 → значение по умолчанию в сервисе
	if raw := r.URL.Query().Get("tail"); raw != "" {
		var err error
		if tail, err = strconv.Atoi(raw); err != nil {
			writeError(w, r, h.logger, fmt.Errorf("%w: tail must be an integer", model.ErrInvalidArgument))
			return
		}
	}

	logs, err := h.monitor.Logs(r.Context(), r.PathValue("id"), tail)
	if err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, logs)
}
