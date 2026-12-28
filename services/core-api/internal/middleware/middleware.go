package middleware

import (
	"crypto/subtle"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// Middleware — функция, которая «оборачивает» обработчик: делает что-то
// до и/или после вызова next. Так общие вещи (логи, авторизация) пишутся
// один раз, а не копируются в каждый handler.
type Middleware func(next http.Handler) http.Handler

// Chain применяет middleware так, что первый в списке выполняется первым:
// Chain(h, A, B) == A(B(h)) — запрос проходит A → B → h.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// statusRecorder запоминает HTTP-статус, который записал обработчик:
// стандартный ResponseWriter не даёт прочитать его после записи.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK // Write без WriteHeader означает 200
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Logging пишет в лог одну строку на каждый запрос: метод, путь, статус, время.
// Тела запросов и ответов НЕ логируем — там могут быть секреты.
func Logging(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			if rec.status == 0 {
				rec.status = http.StatusOK
			}
			logger.Info("http request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"bytes", rec.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
				"remote", r.RemoteAddr,
			)
		})
	}
}

// Recover ловит panic в обработчике: вместо падения всего сервера
// клиент получит 500, а стек вызовов попадёт в лог.
func Recover(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					// http.ErrAbortHandler — штатный способ прервать ответ, не ошибка.
					if v == http.ErrAbortHandler {
						panic(v)
					}
					logger.Error("panic in handler", "panic", v, "path", r.URL.Path, "stack", string(debug.Stack()))
					writeJSONError(w, http.StatusInternalServerError, "internal server error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// SecurityHeaders добавляет защитные заголовки ко всем ответам.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")                                     // браузер не «угадывает» тип
		h.Set("X-Frame-Options", "DENY")                                               // нельзя встроить во frame
		h.Set("Referrer-Policy", "no-referrer")                                        // не утекают URL
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'") // строго для API; для страниц дашборда свой CSP (handler/web.go)
		// Ответы с секретами не должны оседать в кэшах прокси и браузера.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// BearerAuth пропускает запрос, только если в нём есть заголовок
// "Authorization: Bearer <token>" с правильным токеном.
// Пустой token выключает проверку (режим разработки).
//
// После maxAuthFailures неверных токенов клиент на authBlockTime получает
// ответ 429 на любой токен (см. authLimiter).
func BearerAuth(token string) Middleware {
	expected := []byte(token)
	limiter := newAuthLimiter()
	return func(next http.Handler) http.Handler {
		if token == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			// subtle.ConstantTimeCompare сравнивает за одинаковое время
			// независимо от того, в каком символе различие. Обычное ==
			// выходит на первом несовпадении, и по времени ответа можно
			// подбирать токен посимвольно (timing attack).
			valid := ok && subtle.ConstantTimeCompare([]byte(got), expected) == 1

			// Запрос без токена — не попытка подбора, его не считаем.
			if ok && got != "" {
				if wait := limiter.check(clientKey(r.RemoteAddr), valid); wait > 0 {
					// Округляем вверх, чтобы не позвать клиента раньше времени.
					seconds := int(math.Ceil(wait.Seconds()))
					w.Header().Set("Retry-After", strconv.Itoa(seconds))
					writeJSONError(w, http.StatusTooManyRequests,
						fmt.Sprintf("too many wrong tokens, try again in %d seconds", seconds))
					return
				}
			}
			if !valid {
				w.Header().Set("WWW-Authenticate", `Bearer realm="aegis"`)
				writeJSONError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// writeJSONError — минимальный ответ с ошибкой в формате {"error": "..."},
// тот же формат, что использует пакет handler.
func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	// msg составляем только в этом файле из своих слов и чисел,
	// поэтому экранирование не требуется.
	_, _ = w.Write([]byte(`{"error":"` + msg + `"}` + "\n"))
}
