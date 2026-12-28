package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeServer — минимальный Core API в памяти для тестов CLI.
type fakeServer struct {
	mu      sync.Mutex
	secrets map[string]string
	lastTTL string
}

func newFakeServer(t *testing.T) (*httptest.Server, *fakeServer) {
	t.Helper()
	fs := &fakeServer{secrets: map[string]string{}}
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				w.Write([]byte(`{"error":"unauthorized"}`))
				return
			}
			h(w, r)
		}
	}
	meta := `"created_at":"2026-01-01T00:00:00Z","expires_at":"2999-01-01T00:00:00Z"`

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"status":"ok","version":"t"}`))
	})
	mux.HandleFunc("PUT /api/v1/secrets/{name}", auth(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		fs.mu.Lock()
		fs.secrets[r.PathValue("name")] = body["value"]
		fs.lastTTL = body["ttl"]
		fs.mu.Unlock()
		w.Write([]byte(`{"name":"` + r.PathValue("name") + `",` + meta + `}`))
	}))
	mux.HandleFunc("GET /api/v1/secrets/{name}", auth(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		v, ok := fs.secrets[r.PathValue("name")]
		fs.mu.Unlock()
		if !ok {
			w.WriteHeader(404)
			w.Write([]byte(`{"error":"not found"}`))
			return
		}
		out, _ := json.Marshal(map[string]string{"name": r.PathValue("name"), "value": v})
		w.Write(out)
	}))
	mux.HandleFunc("GET /api/v1/secrets", auth(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"secrets":[{"name":"db",` + meta + `}]}`))
	}))
	mux.HandleFunc("DELETE /api/v1/secrets/{name}", auth(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /api/v1/containers", auth(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"containers":[{"id":"abc123","name":"web","image":"nginx","state":"running","status":"Up"}]}`))
	}))
	mux.HandleFunc("GET /api/v1/containers/{id}/logs", auth(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"container":"web","lines":[{"stream":"stdout","text":"started"},{"stream":"stderr","text":"warn"}]}`))
	}))
	mux.HandleFunc("GET /api/v1/system", auth(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"version":"t","os":"linux","arch":"amd64","cpus":4,"mem_alloc_bytes":2048,"docker_ok":true}`))
	}))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, fs
}

// run запускает CLI и возвращает код выхода, stdout и stderr.
func run(t *testing.T, srv *httptest.Server, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{"--server", srv.URL, "--token", "tok"}, args...)
	code := Run(context.Background(), full, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVaultPutFromStdin(t *testing.T) {
	srv, fs := newFakeServer(t)
	// Флаг после позиционного аргумента тоже должен работать.
	code, out, errOut := run(t, srv, "s3cr3t\n", "vault", "put", "db", "--ttl", "30m")
	if code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
	if fs.secrets["db"] != "s3cr3t" {
		t.Errorf("stored %q: trailing newline must be trimmed", fs.secrets["db"])
	}
	if fs.lastTTL != "30m" || !strings.Contains(out, `"db" saved`) {
		t.Errorf("ttl=%q out=%q", fs.lastTTL, out)
	}
}

// aegis-cli vault put db < secret.txt: настоящий файл, а не строка, как в тесте выше.
func TestVaultPutFromFile(t *testing.T) {
	srv, fs := newFakeServer(t)
	path := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(path, []byte("line one\nline two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	var out, errOut bytes.Buffer
	args := []string{"--server", srv.URL, "--token", "tok", "vault", "put", "db"}
	if code := Run(context.Background(), args, file, &out, &errOut); code != 0 {
		t.Fatalf("code=%d stderr=%s", code, errOut.String())
	}
	if fs.secrets["db"] != "line one\nline two" {
		t.Errorf("stored %q", fs.secrets["db"])
	}
	if errOut.Len() != 0 {
		t.Errorf("a file needs no prompt, got %q", errOut.String())
	}
}

func TestVaultPutArgWarns(t *testing.T) {
	srv, _ := newFakeServer(t)
	code, _, errOut := run(t, srv, "", "vault", "put", "db", "value")
	if code != 0 || !strings.Contains(errOut, "shell history") {
		t.Fatalf("code=%d stderr=%q", code, errOut)
	}
}

func TestVaultGetPrintsOnlyValue(t *testing.T) {
	srv, fs := newFakeServer(t)
	fs.secrets["db"] = "hunter2"
	code, out, _ := run(t, srv, "", "vault", "get", "db")
	if code != 0 || out != "hunter2\n" {
		t.Fatalf("code=%d out=%q", code, out)
	}

	code, _, errOut := run(t, srv, "", "vault", "get", "missing")
	if code != 1 || !strings.Contains(errOut, "not found") {
		t.Fatalf("missing: code=%d stderr=%q", code, errOut)
	}
}

func TestVaultListJSON(t *testing.T) {
	srv, _ := newFakeServer(t)
	code, out, _ := run(t, srv, "", "-o", "json", "vault", "list")
	var got []map[string]any
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got[0]["name"] != "db" {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestVaultListTableAndDelete(t *testing.T) {
	srv, _ := newFakeServer(t)
	if code, out, _ := run(t, srv, "", "vault", "list"); code != 0 || !strings.Contains(out, "TTL LEFT") {
		t.Fatalf("list: %d %q", code, out)
	}
	if code, out, _ := run(t, srv, "", "vault", "rm", "db"); code != 0 || !strings.Contains(out, "deleted") {
		t.Fatalf("delete: %d %q", code, out)
	}
}

func TestMonitorCommands(t *testing.T) {
	srv, _ := newFakeServer(t)

	code, out, _ := run(t, srv, "", "monitor", "ps", "-a")
	if code != 0 || !strings.Contains(out, "abc123") || !strings.Contains(out, "STATE") {
		t.Fatalf("ps: %d %q", code, out)
	}
	code, out, _ = run(t, srv, "", "monitor", "logs", "web", "--tail", "5")
	if code != 0 || out != "started\n[stderr] warn\n" {
		t.Fatalf("logs: %d %q", code, out)
	}
	code, out, _ = run(t, srv, "", "monitor", "system")
	if code != 0 || !strings.Contains(out, "linux/amd64") || !strings.Contains(out, "2.0 KiB") {
		t.Fatalf("system: %d %q", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	srv, _ := newFakeServer(t)
	cases := [][]string{
		{},               // нет команды
		{"bogus"},        // неизвестная команда
		{"vault"},        // нет подкоманды
		{"vault", "get"}, // нет имени
		{"vault", "put", "x", "--ttl", "soon"},
		{"monitor", "logs", "web", "--tail", "0"},
		{"-o", "yaml", "health"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var out, errOut bytes.Buffer
			full := append([]string{"--server", srv.URL}, args...)
			if code := Run(context.Background(), full, strings.NewReader("v"), &out, &errOut); code != exitUsage {
				t.Fatalf("code = %d, want %d; stderr=%q", code, exitUsage, errOut.String())
			}
		})
	}
}

func TestUnauthorizedIsError(t *testing.T) {
	srv, _ := newFakeServer(t)
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"--server", srv.URL, "vault", "list"}, strings.NewReader(""), &out, &errOut)
	if code != exitError || !strings.Contains(errOut.String(), "401") {
		t.Fatalf("code=%d stderr=%q", code, errOut.String())
	}
}

func TestHealthAndVersion(t *testing.T) {
	srv, _ := newFakeServer(t)
	if code, out, _ := run(t, srv, "", "health"); code != 0 || !strings.Contains(out, "is ok") {
		t.Fatalf("health: %d %q", code, out)
	}
	if code, out, _ := run(t, srv, "", "version"); code != 0 || !strings.HasPrefix(out, "aegis-cli ") {
		t.Fatalf("version: %d %q", code, out)
	}
}

func TestParseArgs(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	ttl := fs.String("ttl", "", "")
	pos, err := parseArgs(fs, []string{"a", "--ttl", "1h", "b", "--", "--not-a-flag"})
	if err != nil {
		t.Fatal(err)
	}
	if *ttl != "1h" || strings.Join(pos, ",") != "a,b,--not-a-flag" {
		t.Fatalf("ttl=%q pos=%q", *ttl, pos)
	}
}
