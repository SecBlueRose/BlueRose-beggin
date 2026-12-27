package service

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"

	"aegis/services/core-api/internal/model"
)

// ContainerSource — то, что MonitorService ждёт от клиента Docker
// (реализация: repository.DockerClient).
type ContainerSource interface {
	Ping(ctx context.Context) error
	ListContainers(ctx context.Context, all bool) ([]model.Container, error)
	ContainerLogs(ctx context.Context, id string, tail int) ([]model.LogLine, error)
}

// Ограничения на количество строк логов.
const (
	DefaultLogTail = 100
	MaxLogTail     = 5000
)

// MonitorService — бизнес-логика Aegis Monitor (FR-4): контейнеры, логи,
// системные метрики.
type MonitorService struct {
	docker    ContainerSource // nil — Docker не настроен, Monitor работает частично
	version   string
	startedAt time.Time
}

// NewMonitorService создаёт сервис. docker может быть nil: тогда методы,
// которым нужен Docker, возвращают model.ErrUnavailable, а системные
// метрики продолжают работать.
func NewMonitorService(docker ContainerSource, version string) *MonitorService {
	return &MonitorService{docker: docker, version: version, startedAt: time.Now().UTC()}
}

// Containers возвращает список контейнеров.
func (m *MonitorService) Containers(ctx context.Context, all bool) ([]model.Container, error) {
	if m.docker == nil {
		return nil, errDockerDisabled
	}
	return m.docker.ListContainers(ctx, all)
}

// Logs возвращает последние tail строк логов контейнера (0 — по умолчанию).
func (m *MonitorService) Logs(ctx context.Context, id string, tail int) (model.ContainerLogs, error) {
	if m.docker == nil {
		return model.ContainerLogs{}, errDockerDisabled
	}
	if tail == 0 {
		tail = DefaultLogTail
	}
	if tail < 1 || tail > MaxLogTail {
		return model.ContainerLogs{}, fmt.Errorf("%w: tail must be between 1 and %d", model.ErrInvalidArgument, MaxLogTail)
	}
	lines, err := m.docker.ContainerLogs(ctx, id, tail)
	if err != nil {
		return model.ContainerLogs{}, err
	}
	if lines == nil {
		lines = []model.LogLine{} // в JSON будет [], а не null
	}
	return model.ContainerLogs{Container: id, Lines: lines}, nil
}

// System собирает метрики процесса и хоста.
func (m *MonitorService) System(ctx context.Context) model.SystemInfo {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	hostname, _ := os.Hostname()

	dockerOK := false
	if m.docker != nil {
		// Короткий таймаут: метрики не должны «висеть» из-за Docker.
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		dockerOK = m.docker.Ping(pingCtx) == nil
		cancel()
	}

	return model.SystemInfo{
		Version:       m.version,
		Hostname:      hostname,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUs:          runtime.NumCPU(),
		Goroutines:    runtime.NumGoroutine(),
		MemAllocBytes: mem.Alloc,
		MemSysBytes:   mem.Sys,
		StartedAt:     m.startedAt,
		UptimeSeconds: int64(time.Since(m.startedAt).Seconds()),
		DockerOK:      dockerOK,
	}
}

var errDockerDisabled = fmt.Errorf("%w: docker monitoring is not configured (check DOCKER_HOST)", model.ErrUnavailable)
