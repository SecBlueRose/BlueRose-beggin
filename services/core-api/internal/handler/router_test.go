package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aegis/services/core-api/internal/model"
	"aegis/services/core-api/internal/repository"
	"aegis/services/core-api/internal/service"
)

const testToken = "test-token"

type fakeMonitor struct{ err error }

func (f fakeMonitor) Containers(context.Context, bool) ([]model.Container, error) {
	return []model.Container{{ID: "abc", Name: "web", State: "running"}}, f.err
}
func (f fakeMonitor) Logs(_ context.Context, id string, tail int) (model.ContainerLogs, error) {
	if tail < 0 {
		return model.ContainerLogs{}, model.ErrInvalidArgument
	}
	return model.ContainerLogs{Container: id, Lines: []model.LogLine{{Stream: "stdout", Text: "hi"}}}, f.err
}
func (f fakeMonitor) System(context.Context) model.SystemInfo { return model.SystemInfo{Version: "t"} }

// newServer поднимает настоящий HTTP-сервер с настоящим Vault.
func newServer(t *testing.T, mon MonitorAPI) *httptest.Server {
	t.Helper()
	c, err := service.NewCipher(bytes.Repeat([]byte{1}, 32))
	if err != nil {
		t.Fatal(err)
	}
	vault := service.NewVaultService(repository.NewMemorySecretStore(), c,
		service.VaultOptions{DefaultTTL: time.Hour, MaxTTL: 24 * time.Hour})
	h := New(Options{
		Vault:    vault,
		Monitor:  mon,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		APIToken: testToken,
		Version:  "test",
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// call отправляет запрос с токеном и возвращает статус и тело.
func call(t *testing.T, srv *httptest.Server, method, path, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestHealthIsPublic(t *testing.T) {
	srv := newServer(t, fakeMonitor{})
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestAPIRequiresToken(t *testing.T) {
	srv := newServer(t, fakeMonitor{})
	resp, err := http.Get(srv.URL + "/api/v1/secrets")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestSecretLifecycle(t *testing.T) {
	srv := newServer(t, fakeMonitor{})

	code, body := call(t, srv, http.MethodPut, "/api/v1/secrets/db-pass", `{"value":"hunter2","ttl":"30m"}`)
	if code != http.StatusOK {
		t.Fatalf("PUT: %d %s", code, body)
	}

	code, body = call(t, srv, http.MethodGet, "/api/v1/secrets/db-pass", "")
	var got model.SecretValue
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusOK || got.Value != "hunter2" {
		t.Fatalf("GET: %d %s", code, body)
	}
	if got.ExpiresAt.Sub(got.CreatedAt) != 30*time.Minute {
		t.Errorf("ttl not applied: %+v", got)
	}

	code, body = call(t, srv, http.MethodGet, "/api/v1/secrets", "")
	if code != http.StatusOK || !strings.Contains(body, `"db-pass"`) || strings.Contains(body, "hunter2") {
		t.Fatalf("LIST must contain name but not value: %d %s", code, body)
	}

	if code, _ = call(t, srv, http.MethodDelete, "/api/v1/secrets/db-pass", ""); code != http.StatusNoContent {
		t.Fatalf("DELETE: %d", code)
	}
	if code, _ = call(t, srv, http.MethodGet, "/api/v1/secrets/db-pass", ""); code != http.StatusNotFound {
		t.Fatalf("GET after delete: %d", code)
	}
}

func TestSecretBadRequests(t *testing.T) {
	srv := newServer(t, fakeMonitor{})
	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{"invalid json", "PUT", "/api/v1/secrets/a", `{`, 400},
		{"empty body", "PUT", "/api/v1/secrets/a", ``, 400},
		{"unknown field", "PUT", "/api/v1/secrets/a", `{"value":"x","tll":"1h"}`, 400},
		{"two objects", "PUT", "/api/v1/secrets/a", `{"value":"x"}{"value":"y"}`, 400},
		{"bad ttl", "PUT", "/api/v1/secrets/a", `{"value":"x","ttl":"forever"}`, 400},
		{"empty value", "PUT", "/api/v1/secrets/a", `{"value":""}`, 400},
		{"bad name", "PUT", "/api/v1/secrets/bad%20name", `{"value":"x"}`, 400},
		{"wrong method", "POST", "/api/v1/secrets/a", `{"value":"x"}`, 405},
		{"too big body", "PUT", "/api/v1/secrets/a", `{"value":"` + strings.Repeat("a", maxBodyBytes) + `"}`, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := call(t, srv, tc.method, tc.path, tc.body)
			if code != tc.want {
				t.Fatalf("status = %d, want %d (%s)", code, tc.want, body)
			}
		})
	}
}

func TestMonitorEndpoints(t *testing.T) {
	srv := newServer(t, fakeMonitor{})

	if code, body := call(t, srv, "GET", "/api/v1/containers?all=true", ""); code != 200 || !strings.Contains(body, `"web"`) {
		t.Fatalf("containers: %d %s", code, body)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/containers?all=maybe", ""); code != 400 {
		t.Fatalf("bad all: %d", code)
	}
	if code, body := call(t, srv, "GET", "/api/v1/containers/web/logs?tail=10", ""); code != 200 || !strings.Contains(body, `"hi"`) {
		t.Fatalf("logs: %d %s", code, body)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/containers/web/logs?tail=x", ""); code != 400 {
		t.Fatalf("bad tail: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/system", ""); code != 200 {
		t.Fatalf("system: %d", code)
	}
}

func TestDockerUnavailableHidesDetails(t *testing.T) {
	srv := newServer(t, fakeMonitor{err: model.ErrUnavailable})
	code, body := call(t, srv, "GET", "/api/v1/containers", "")
	if code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", code)
	}
	if strings.Contains(body, "docker.sock") {
		t.Fatal("internal details leaked")
	}
}
