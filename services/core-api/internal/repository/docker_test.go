package repository

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aegis/services/core-api/internal/model"
)

// frame собирает один кадр мультиплексированного потока логов Docker.
func frame(stream byte, payload string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(payload)))
	return append(h, payload...)
}

func TestDemuxLogs(t *testing.T) {
	var buf bytes.Buffer
	buf.Write(frame(1, "hello\n"))
	buf.Write(frame(2, "oops\n"))
	buf.Write(frame(1, "split ")) // строка разбита на два кадра
	buf.Write(frame(1, "line\r\nlast-without-newline"))

	lines, err := demuxLogs(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.LogLine{
		{Stream: "stdout", Text: "hello"},
		{Stream: "stderr", Text: "oops"},
		{Stream: "stdout", Text: "split line"},
		{Stream: "stdout", Text: "last-without-newline"},
	}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines: %+v", len(lines), lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, lines[i], want[i])
		}
	}
}

func TestDemuxLogsTruncated(t *testing.T) {
	data := append(frame(1, "ok\n"), frame(1, "cut-off")[:10]...) // второй кадр обрезан
	lines, err := demuxLogs(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].Text != "ok" {
		t.Fatalf("got %+v", lines)
	}
}

// fakeDocker поднимает HTTP-сервер, который притворяется Docker Engine.
func fakeDocker(t *testing.T) *DockerClient {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1.41/_ping", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("OK"))
	})
	mux.HandleFunc("GET /v1.41/containers/json", func(w http.ResponseWriter, r *http.Request) {
		state := "running"
		if r.URL.Query().Get("all") == "1" {
			state = "exited"
		}
		w.Write([]byte(`[{"Id":"0123456789abcdef0123","Names":["/web"],"Image":"nginx","State":"` +
			state + `","Status":"Up","Created":1700000000}]`))
	})
	mux.HandleFunc("GET /v1.41/containers/web/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Config":{"Tty":false}}`))
	})
	mux.HandleFunc("GET /v1.41/containers/web/logs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tail") != "5" {
			t.Errorf("tail = %q", r.URL.Query().Get("tail"))
		}
		w.Write(frame(1, "line1\n"))
		w.Write(frame(2, "err1\n"))
	})
	mux.HandleFunc("GET /v1.41/containers/tty/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Config":{"Tty":true}}`))
	})
	mux.HandleFunc("GET /v1.41/containers/tty/logs", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("a\r\nb\n"))
	})
	mux.HandleFunc("GET /v1.41/containers/missing/json", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte(`{"message":"No such container: missing"}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c, err := NewDockerClient("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDockerClient(t *testing.T) {
	ctx := context.Background()
	c := fakeDocker(t)

	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	list, err := c.ListContainers(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "0123456789ab" || list[0].Name != "web" || list[0].State != "running" {
		t.Fatalf("ListContainers = %+v", list)
	}
	if all, _ := c.ListContainers(ctx, true); all[0].State != "exited" {
		t.Fatalf("all=true was not passed to docker")
	}

	logs, err := c.ContainerLogs(ctx, "web", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[1].Stream != "stderr" {
		t.Fatalf("logs = %+v", logs)
	}

	ttyLogs, err := c.ContainerLogs(ctx, "tty", 5)
	if err != nil || len(ttyLogs) != 2 || ttyLogs[0].Text != "a" {
		t.Fatalf("tty logs = %+v, %v", ttyLogs, err)
	}

	if _, err := c.ContainerLogs(ctx, "missing", 5); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("missing container: want ErrNotFound, got %v", err)
	}
	if _, err := c.ContainerLogs(ctx, "../secrets", 5); !errors.Is(err, model.ErrInvalidArgument) {
		t.Fatalf("path traversal: want ErrInvalidArgument, got %v", err)
	}
}

func TestDockerClientUnavailable(t *testing.T) {
	// Порт 1 на localhost почти наверняка закрыт → ошибка соединения.
	c, err := NewDockerClient("tcp://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(context.Background()); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}

func TestNewDockerClientBadScheme(t *testing.T) {
	if _, err := NewDockerClient("npipe:////./pipe/docker_engine"); err == nil {
		t.Fatal("expected error for npipe")
	}
}
