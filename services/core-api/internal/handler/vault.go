package handler

import (
	"fmt"
	"net/http"
	"time"

	"aegis/services/core-api/internal/model"
)

// listSecrets: GET /api/v1/secrets → {"secrets": [{name, created_at, expires_at}, ...]}
func (h *handlers) listSecrets(w http.ResponseWriter, r *http.Request) {
	secrets, err := h.vault.List(r.Context())
	if err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": secrets})
}

// putSecret: PUT /api/v1/secrets/{name}, тело {"value": "...", "ttl": "1h"}.
// PUT, а не POST: повторный запрос с теми же данными даёт тот же результат
// (секрет просто перезаписывается) — такой метод называют идемпотентным.
func (h *handlers) putSecret(w http.ResponseWriter, r *http.Request) {
	var req model.PutSecretRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, h.logger, err)
		return
	}

	var ttl time.Duration // 0 → сервис возьмёт TTL по умолчанию
	if req.TTL != "" {
		var err error
		if ttl, err = time.ParseDuration(req.TTL); err != nil {
			writeError(w, r, h.logger, fmt.Errorf("%w: ttl %q is not a duration (example: 30m, 1h, 24h)", model.ErrInvalidArgument, req.TTL))
			return
		}
	}

	// r.PathValue("name") достаёт {name} из пути запроса.
	meta, err := h.vault.Put(r.Context(), r.PathValue("name"), req.Value, ttl)
	if err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

// getSecret: GET /api/v1/secrets/{name} → {name, created_at, expires_at, value}
func (h *handlers) getSecret(w http.ResponseWriter, r *http.Request) {
	secret, err := h.vault.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, secret)
}

// deleteSecret: DELETE /api/v1/secrets/{name} → 204 No Content
func (h *handlers) deleteSecret(w http.ResponseWriter, r *http.Request) {
	if err := h.vault.Delete(r.Context(), r.PathValue("name")); err != nil {
		writeError(w, r, h.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
