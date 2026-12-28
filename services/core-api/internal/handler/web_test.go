package handler

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newWebHandler создаёт временный сайт и сервер, который его отдаёт.
// Рядом с папкой сайта лежит чужой файл: он не должен быть доступен.
func newWebHandler(t *testing.T) http.Handler {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"web/index.html":  "<title>Aegis</title>",
		"web/css/app.css": "body{}",
		"private.txt":     "do not show",
	}
	for name, content := range files {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return newHandlerWithWebDir(filepath.Join(root, "web"))
}

func newHandlerWithWebDir(dir string) http.Handler {
	return New(Options{
		Monitor:  fakeMonitor{},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		APIToken: testToken,
		WebDir:   dir,
	})
}

func TestWebFiles(t *testing.T) {
	h := newWebHandler(t)
	tests := []struct {
		name, method, path string
		wantCode           int
		wantBody           string // часть ответа, которая должна в нём быть
	}{
		{"index page", "GET", "/", 200, "Aegis"},
		{"css file", "GET", "/css/app.css", 200, "body{}"},
		{"missing file", "GET", "/nope.js", 404, ""},
		{"no directory listing", "GET", "/css/", 404, ""},
		{"no directory listing without slash", "GET", "/css", 404, ""},
		{"files are read-only", "POST", "/", 405, ""},
		// Сайт отвечает на все остальные адреса, но не должен перехватить API.
		{"api still needs token", "GET", "/api/v1/system", 401, ""},
		{"unknown api path is not a page", "GET", "/api/nope", 401, ""},
		{"health still works", "GET", "/healthz", 200, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			if !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Errorf("body %q does not contain %q", rec.Body, tt.wantBody)
			}
		})
	}
}

// Странице разрешены свои скрипты и стили, а ответы API остаются под строгим запретом.
func TestWebContentSecurityPolicy(t *testing.T) {
	h := newWebHandler(t)
	csp := func(path string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		return rec.Header().Get("Content-Security-Policy")
	}

	page := csp("/")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'"} {
		if !strings.Contains(page, want) {
			t.Errorf("page CSP %q does not contain %q", page, want)
		}
	}
	if strings.Contains(page, "unsafe") {
		t.Errorf("page CSP must not allow inline code: %q", page)
	}
	if api := csp("/api/v1/system"); strings.Contains(api, "script-src") || !strings.Contains(api, "default-src 'none'") {
		t.Errorf("API CSP must stay strict: %q", api)
	}
}

// Попытки выйти из папки сайта через ".." не должны показать чужой файл.
func TestWebPathTraversal(t *testing.T) {
	h := newWebHandler(t)
	for _, path := range []string{"/../private.txt", "/css/../../private.txt", `/..\private.txt`} {
		// Адрес ставим напрямую в URL.Path, чтобы его никто не «исправил» заранее.
		req := httptest.NewRequest("GET", "/", nil)
		req.URL.Path = path
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "do not show") {
			t.Errorf("%s: status = %d, body = %q", path, rec.Code, rec.Body)
		}
	}
}

// Пустой WebDir выключает дашборд: сервер работает как раньше, только API.
func TestWebDisabled(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandlerWithWebDir("").ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
