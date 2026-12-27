package model

import "time"

// Container — краткая информация о Docker-контейнере (Aegis Monitor).
type Container struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Image     string    `json:"image"`
	State     string    `json:"state"`  // running, exited, paused, ...
	Status    string    `json:"status"` // человекочитаемо: "Up 5 minutes"
	CreatedAt time.Time `json:"created_at"`
}

// Потоки, из которых пришла строка лога.
const (
	StreamStdout = "stdout"
	StreamStderr = "stderr"
)

// LogLine — одна строка лога контейнера.
type LogLine struct {
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// ContainerLogs — ответ GET /api/v1/containers/{id}/logs.
type ContainerLogs struct {
	Container string    `json:"container"`
	Lines     []LogLine `json:"lines"`
}

// SystemInfo — системные метрики процесса Core API и хоста.
type SystemInfo struct {
	Version       string    `json:"version"`
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	CPUs          int       `json:"cpus"`
	Goroutines    int       `json:"goroutines"`
	MemAllocBytes uint64    `json:"mem_alloc_bytes"` // занято в куче сейчас
	MemSysBytes   uint64    `json:"mem_sys_bytes"`   // получено от ОС всего
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
	DockerOK      bool      `json:"docker_ok"` // отвечает ли Docker Engine
}
