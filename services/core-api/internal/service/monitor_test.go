package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"aegis/services/core-api/internal/model"
)

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeDocker — подделка ContainerSource для тестов.
type fakeDocker struct {
	pingErr  error
	gotTail  int
	logLines []model.LogLine
}

func (f *fakeDocker) Ping(context.Context) error { return f.pingErr }
func (f *fakeDocker) ListContainers(context.Context, bool) ([]model.Container, error) {
	return []model.Container{{ID: "abc", Name: "web"}}, nil
}
func (f *fakeDocker) ContainerLogs(_ context.Context, _ string, tail int) ([]model.LogLine, error) {
	f.gotTail = tail
	return f.logLines, nil
}

func TestMonitorWithoutDocker(t *testing.T) {
	m := NewMonitorService(nil, "test")
	ctx := context.Background()

	if _, err := m.Containers(ctx, false); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	if _, err := m.Logs(ctx, "x", 0); !errors.Is(err, model.ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
	info := m.System(ctx)
	if info.DockerOK || info.Version != "test" || info.CPUs < 1 {
		t.Fatalf("System = %+v", info)
	}
}

func TestMonitorLogsTail(t *testing.T) {
	fd := &fakeDocker{}
	m := NewMonitorService(fd, "test")
	ctx := context.Background()

	logs, err := m.Logs(ctx, "web", 0)
	if err != nil {
		t.Fatal(err)
	}
	if fd.gotTail != DefaultLogTail {
		t.Errorf("tail = %d, want default %d", fd.gotTail, DefaultLogTail)
	}
	if logs.Lines == nil {
		t.Error("Lines must be empty slice, not nil (JSON [] instead of null)")
	}

	for _, bad := range []int{-1, MaxLogTail + 1} {
		if _, err := m.Logs(ctx, "web", bad); !errors.Is(err, model.ErrInvalidArgument) {
			t.Errorf("tail=%d: want ErrInvalidArgument, got %v", bad, err)
		}
	}
}

func TestMonitorSystemDockerOK(t *testing.T) {
	m := NewMonitorService(&fakeDocker{}, "v1")
	if !m.System(context.Background()).DockerOK {
		t.Fatal("DockerOK must be true when ping succeeds")
	}
	m = NewMonitorService(&fakeDocker{pingErr: model.ErrUnavailable}, "v1")
	if m.System(context.Background()).DockerOK {
		t.Fatal("DockerOK must be false when ping fails")
	}
}
