package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// newTestClient поднимает фейковый Core API и клиент к нему.
func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/", "tok", 5*time.Second) // завершающий "/" должен обрезаться
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPutSecretSendsTokenAndBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.EscapedPath() != "/api/v1/secrets/my%20key" {
			t.Errorf("got %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing token")
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["value"] != "v" || body["ttl"] != "1h" {
			t.Errorf("body = %v", body)
		}
		w.Write([]byte(`{"name":"my key","created_at":"2026-01-01T00:00:00Z","expires_at":"2026-01-01T01:00:00Z"}`))
	})

	meta, err := c.PutSecret(context.Background(), "my key", "v", "1h")
	if err != nil {
		t.Fatal(err)
	}
	if meta.ExpiresAt.Sub(meta.CreatedAt) != time.Hour {
		t.Fatalf("meta = %+v", meta)
	}
}

func TestAPIErrorDecoded(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"error":"secret \"x\": not found"}`))
	})

	_, err := c.GetSecret(context.Background(), "x")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || apiErr.Message == "" {
		t.Fatalf("err = %v", err)
	}
	if !IsNotFound(err) {
		t.Fatal("IsNotFound must be true")
	}
}

func TestListAndQuery(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/containers":
			if r.URL.Query().Get("all") != "true" {
				t.Errorf("all not sent")
			}
			w.Write([]byte(`{"containers":[{"id":"abc","name":"web"}]}`))
		case "/api/v1/containers/web/logs":
			if r.URL.Query().Get("tail") != "7" {
				t.Errorf("tail not sent")
			}
			w.Write([]byte(`{"container":"web","lines":[{"stream":"stdout","text":"hi"}]}`))
		case "/api/v1/secrets/gone":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	ctx := context.Background()

	list, err := c.Containers(ctx, true)
	if err != nil || len(list) != 1 || list[0].Name != "web" {
		t.Fatalf("Containers = %+v, %v", list, err)
	}
	logs, err := c.ContainerLogs(ctx, "web", 7)
	if err != nil || logs.Lines[0].Text != "hi" {
		t.Fatalf("Logs = %+v, %v", logs, err)
	}
	if err := c.DeleteSecret(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
}

func TestServerUnreachable(t *testing.T) {
	c, _ := New("http://127.0.0.1:1", "", time.Second)
	if _, err := c.Health(context.Background()); err == nil {
		t.Fatal("expected connection error")
	}
}

func TestNewValidatesURL(t *testing.T) {
	for _, bad := range []string{"localhost:8080", "ftp://x", "http://"} {
		if _, err := New(bad, "", time.Second); err == nil {
			t.Errorf("New(%q) must fail", bad)
		}
	}
}

func TestInsecureTransport(t *testing.T) {
	cases := map[string]bool{
		"http://localhost:8080":   false,
		"http://127.0.0.1:8080":   false,
		"https://aegis.example":   false,
		"http://aegis.example:80": true,
	}
	for u, want := range cases {
		c, _ := New(u, "tok", time.Second)
		if got := c.InsecureTransport(); got != want {
			t.Errorf("%s: InsecureTransport = %v, want %v", u, got, want)
		}
	}
	c, _ := New("http://aegis.example", "", time.Second)
	if c.InsecureTransport() {
		t.Error("no token — nothing to leak")
	}
}
