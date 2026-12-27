package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Структуры ответов Core API.
//
// Почему они объявлены здесь, а не импортируются из core-api/internal/model?
// Go запрещает импортировать internal-пакеты другого сервиса — и это
// правильно: CLI и сервер общаются только через HTTP-контракт (JSON),
// поэтому их можно менять и выпускать независимо.

// SecretMeta — метаданные секрета (без значения).
type SecretMeta struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Secret — секрет вместе со значением.
type Secret struct {
	SecretMeta
	Value string `json:"value"`
}

// Container — Docker-контейнер.
type Container struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Image     string    `json:"image"`
	State     string    `json:"state"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

// LogLine — строка лога контейнера.
type LogLine struct {
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// ContainerLogs — логи контейнера.
type ContainerLogs struct {
	Container string    `json:"container"`
	Lines     []LogLine `json:"lines"`
}

// SystemInfo — системные метрики сервера.
type SystemInfo struct {
	Version       string    `json:"version"`
	Hostname      string    `json:"hostname"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	CPUs          int       `json:"cpus"`
	Goroutines    int       `json:"goroutines"`
	MemAllocBytes uint64    `json:"mem_alloc_bytes"`
	MemSysBytes   uint64    `json:"mem_sys_bytes"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
	DockerOK      bool      `json:"docker_ok"`
}

// Health — ответ /healthz.
type Health struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// APIError — сервер ответил статусом 4xx/5xx.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("server returned %d %s", e.StatusCode, http.StatusText(e.StatusCode))
	}
	return fmt.Sprintf("server returned %d: %s", e.StatusCode, e.Message)
}

// IsNotFound сообщает, что сервер ответил 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// Client — HTTP-клиент Core API.
type Client struct {
	baseURL *url.URL
	token   string
	http    *http.Client
}

// New создаёт клиент. baseURL — адрес сервера, например http://localhost:8080.
func New(baseURL, token string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid server URL %q: %w", baseURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid server URL %q: scheme must be http or https", baseURL)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid server URL %q: host is empty", baseURL)
	}
	return &Client{baseURL: u, token: token, http: &http.Client{Timeout: timeout}}, nil
}

// InsecureTransport сообщает, что токен уйдёт по незашифрованному HTTP
// на удалённый (не localhost) сервер — его можно перехватить в сети.
func (c *Client) InsecureTransport() bool {
	if c.token == "" || c.baseURL.Scheme == "https" {
		return false
	}
	switch c.baseURL.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return false
	}
	return true
}

// Health проверяет, что сервер жив.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	err := c.do(ctx, http.MethodGet, "/healthz", nil, nil, &out)
	return out, err
}

// PutSecret сохраняет секрет. ttl — строка вида "30m", "1h"; пусто — TTL сервера по умолчанию.
func (c *Client) PutSecret(ctx context.Context, name, value, ttl string) (SecretMeta, error) {
	body := map[string]string{"value": value}
	if ttl != "" {
		body["ttl"] = ttl
	}
	var out SecretMeta
	err := c.do(ctx, http.MethodPut, "/api/v1/secrets/"+url.PathEscape(name), nil, body, &out)
	return out, err
}

// GetSecret читает секрет со значением.
func (c *Client) GetSecret(ctx context.Context, name string) (Secret, error) {
	var out Secret
	err := c.do(ctx, http.MethodGet, "/api/v1/secrets/"+url.PathEscape(name), nil, nil, &out)
	return out, err
}

// DeleteSecret удаляет секрет.
func (c *Client) DeleteSecret(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/api/v1/secrets/"+url.PathEscape(name), nil, nil, nil)
}

// ListSecrets возвращает метаданные всех секретов.
func (c *Client) ListSecrets(ctx context.Context) ([]SecretMeta, error) {
	var out struct {
		Secrets []SecretMeta `json:"secrets"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/secrets", nil, nil, &out)
	return out.Secrets, err
}

// Containers возвращает контейнеры (all=true — включая остановленные).
func (c *Client) Containers(ctx context.Context, all bool) ([]Container, error) {
	q := url.Values{}
	if all {
		q.Set("all", "true")
	}
	var out struct {
		Containers []Container `json:"containers"`
	}
	err := c.do(ctx, http.MethodGet, "/api/v1/containers", q, nil, &out)
	return out.Containers, err
}

// ContainerLogs возвращает последние tail строк логов (0 — по умолчанию сервера).
func (c *Client) ContainerLogs(ctx context.Context, id string, tail int) (ContainerLogs, error) {
	q := url.Values{}
	if tail > 0 {
		q.Set("tail", strconv.Itoa(tail))
	}
	var out ContainerLogs
	err := c.do(ctx, http.MethodGet, "/api/v1/containers/"+url.PathEscape(id)+"/logs", q, nil, &out)
	return out, err
}

// System возвращает системные метрики сервера.
func (c *Client) System(ctx context.Context) (SystemInfo, error) {
	var out SystemInfo
	err := c.do(ctx, http.MethodGet, "/api/v1/system", nil, nil, &out)
	return out, err
}

// do — общий код всех запросов: собрать URL, сериализовать тело,
// добавить токен, отправить, разобрать ответ или ошибку.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	// path уже экранирован вызывающим методом (url.PathEscape), поэтому
	// просто склеиваем строки; базовый URL хранится без завершающего "/".
	target := c.baseURL.String() + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		body = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach Aegis server at %s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return &APIError{StatusCode: resp.StatusCode, Message: e.Error}
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}
