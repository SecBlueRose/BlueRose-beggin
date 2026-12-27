package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"aegis/services/core-api/internal/model"
)

// maxBodyBytes — максимальный размер тела запроса. Секрет до 64 КиБ после
// JSON-экранирования может вырасти в несколько раз, берём с запасом.
// Без лимита злоумышленник может отправить гигабайты и «положить» сервер.
const maxBodyBytes = 512 << 10 // 512 КиБ

// errorResponse — единый формат ошибок API: {"error": "текст"}.
type errorResponse struct {
	Error string `json:"error"`
}

// writeJSON сериализует v в JSON и отправляет с указанным статусом.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// Ошибку записи игнорируем: заголовки уже отправлены, а клиент,
	// скорее всего, просто закрыл соединение.
	_ = json.NewEncoder(w).Encode(v)
}

// writeError превращает ошибку из слоя service в HTTP-ответ.
//
// Ошибки клиента (400, 404) показываем как есть — они помогают исправить
// запрос. Внутренние ошибки (500) и недоступность зависимостей (503)
// только логируем, а клиенту отдаём общий текст: подробности
// (пути к сокетам, стеки) — подсказка для атакующего.
func writeError(w http.ResponseWriter, r *http.Request, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidArgument):
		writeJSON(w, http.StatusBadRequest, errorResponse{err.Error()})
	case errors.Is(err, model.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{err.Error()})
	case errors.Is(err, model.ErrUnavailable):
		logger.Warn("dependency unavailable", "path", r.URL.Path, "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{"dependency unavailable, see server logs"})
	default:
		logger.Error("internal error", "path", r.URL.Path, "error", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{"internal server error"})
	}
}

// decodeJSON читает тело запроса в dst со строгими проверками:
// ограничение размера, запрет неизвестных полей, ровно один JSON-объект.
// Возвращает ошибку, обёрнутую в model.ErrInvalidArgument.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields() // опечатка в имени поля — ошибка, а не тихое игнорирование

	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: request body is larger than %d bytes", model.ErrInvalidArgument, maxBodyBytes)
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: request body is empty", model.ErrInvalidArgument)
		}
		return fmt.Errorf("%w: invalid JSON: %v", model.ErrInvalidArgument, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: request body must contain a single JSON object", model.ErrInvalidArgument)
	}
	return nil
}
