package repository

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aegis/services/core-api/internal/model"
)

// DockerClient — минимальный клиент Docker Engine API (только чтение).
//
// Docker Engine — это HTTP-сервер, который обычно слушает не TCP-порт,
// а unix-сокет /var/run/docker.sock. Официальный SDK тянет десятки
// зависимостей, а нам нужны три GET-запроса, поэтому пишем клиент сами
// на стандартной библиотеке.
//
// БЕЗОПАСНОСТЬ: доступ к docker.sock = права root на хосте. Поэтому клиент
// сознательно умеет только читать (GET) и не принимает произвольные пути.
type DockerClient struct {
	http    *http.Client
	baseURL string // например "http://docker" (для сокета хост не важен)
}

// apiVersion фиксирует версию Docker API, чтобы формат ответов не «поплыл».
// 1.41 = Docker 20.10+, поддерживается всеми актуальными версиями Docker.
const apiVersion = "/v1.41"

// maxLogBytes ограничивает объём читаемых логов (защита от OOM на огромных логах).
const maxLogBytes = 4 << 20 // 4 МиБ

// containerIDPattern — допустимые ID/имена контейнеров. Не даём подставить
// в путь "../" или "?" и обратиться к другим эндпоинтам Docker API.
var containerIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// NewDockerClient создаёт клиент по адресу в формате DOCKER_HOST:
//
//	unix:///var/run/docker.sock — unix-сокет (Linux, контейнер с примонтированным сокетом)
//	tcp://127.0.0.1:2375        — TCP без TLS (только для локальной разработки!)
//
// npipe:// (Docker Desktop на Windows из хоста) пока не поддерживается.
func NewDockerClient(host string) (*DockerClient, error) {
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("docker host %q: %w", host, err)
	}

	transport := &http.Transport{
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}
	var baseURL string

	switch u.Scheme {
	case "unix":
		socketPath := u.Path
		// Вместо TCP-соединения открываем unix-сокет; HTTP поверх него
		// работает как обычно.
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		}
		baseURL = "http://docker"
	case "tcp", "http":
		baseURL = "http://" + u.Host
	default:
		return nil, fmt.Errorf("docker host %q: unsupported scheme %q (use unix:// or tcp://)", host, u.Scheme)
	}

	return &DockerClient{
		http:    &http.Client{Transport: transport, Timeout: 15 * time.Second},
		baseURL: baseURL,
	}, nil
}

// Ping проверяет, что Docker Engine отвечает.
func (c *DockerClient) Ping(ctx context.Context) error {
	resp, err := c.get(ctx, "/_ping", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// dockerContainer — формат элемента ответа GET /containers/json.
// Описываем только нужные поля, остальные json.Decoder пропустит.
type dockerContainer struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	State   string   `json:"State"`
	Status  string   `json:"Status"`
	Created int64    `json:"Created"` // unix-время в секундах
}

// ListContainers возвращает контейнеры. all=false — только запущенные
// (как `docker ps`), all=true — все (как `docker ps -a`).
func (c *DockerClient) ListContainers(ctx context.Context, all bool) ([]model.Container, error) {
	q := url.Values{}
	if all {
		q.Set("all", "1")
	}
	resp, err := c.get(ctx, "/containers/json", q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var raw []dockerContainer
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker: decode containers: %w", err)
	}

	out := make([]model.Container, 0, len(raw))
	for _, rc := range raw {
		name := ""
		if len(rc.Names) > 0 {
			// Docker отдаёт имена с ведущим слэшем: "/aegis-core-api".
			name = strings.TrimPrefix(rc.Names[0], "/")
		}
		out = append(out, model.Container{
			ID:        shortID(rc.ID),
			Name:      name,
			Image:     rc.Image,
			State:     rc.State,
			Status:    rc.Status,
			CreatedAt: time.Unix(rc.Created, 0).UTC(),
		})
	}
	return out, nil
}

// ContainerLogs возвращает последние tail строк логов контейнера.
func (c *DockerClient) ContainerLogs(ctx context.Context, id string, tail int) ([]model.LogLine, error) {
	if !containerIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%w: invalid container id %q", model.ErrInvalidArgument, id)
	}

	// Формат логов зависит от того, запущен ли контейнер с TTY (-t):
	// без TTY Docker склеивает stdout и stderr в один поток с 8-байтовыми
	// заголовками, с TTY — отдаёт «сырой» текст. Узнаём это через inspect.
	tty, err := c.containerTTY(ctx, id)
	if err != nil {
		return nil, err
	}

	q := url.Values{}
	q.Set("stdout", "1")
	q.Set("stderr", "1")
	q.Set("tail", strconv.Itoa(tail))
	resp, err := c.get(ctx, "/containers/"+url.PathEscape(id)+"/logs", q)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body := io.LimitReader(resp.Body, maxLogBytes)
	if tty {
		data, err := io.ReadAll(body)
		if err != nil {
			return nil, fmt.Errorf("docker: read logs: %w", err)
		}
		return splitLines(model.StreamStdout, data), nil
	}
	return demuxLogs(body)
}

// containerTTY узнаёт через GET /containers/{id}/json, включён ли у контейнера TTY.
func (c *DockerClient) containerTTY(ctx context.Context, id string) (bool, error) {
	resp, err := c.get(ctx, "/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var info struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return false, fmt.Errorf("docker: decode inspect: %w", err)
	}
	return info.Config.Tty, nil
}

// get выполняет GET-запрос к Docker API и превращает ошибки в ошибки model:
// сеть недоступна → ErrUnavailable, 404 → ErrNotFound.
// При успехе вызывающий код обязан закрыть resp.Body.
func (c *DockerClient) get(ctx context.Context, path string, query url.Values) (*http.Response, error) {
	u := c.baseURL + apiVersion + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("docker: build request: %w", err)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: docker engine: %v", model.ErrUnavailable, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}

	// Docker присылает ошибки в виде {"message": "..."}.
	defer resp.Body.Close()
	var apiErr struct {
		Message string `json:"message"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&apiErr)
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: docker: %s", model.ErrNotFound, apiErr.Message)
	}
	return nil, fmt.Errorf("docker: unexpected status %d: %s", resp.StatusCode, apiErr.Message)
}

// demuxLogs разбирает мультиплексированный поток логов Docker.
//
// Поток состоит из кадров (frames). Каждый кадр:
//
//	байт 0     — номер потока: 1 = stdout, 2 = stderr
//	байты 1..3 — нули
//	байты 4..7 — длина полезной нагрузки (uint32, big-endian)
//	далее      — сама нагрузка указанной длины
//
// Строка лога может быть разбита на несколько кадров, поэтому копим
// данные по каждому потоку отдельно и режем на строки по '\n'.
func demuxLogs(r io.Reader) ([]model.LogLine, error) {
	var (
		lines  []model.LogLine
		header [8]byte
		buf    = map[string][]byte{}
	)

	for {
		// io.ReadFull читает ровно 8 байт или возвращает ошибку.
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if errors.Is(err, io.EOF) {
				break // поток закончился ровно на границе кадра — норма
			}
			if errors.Is(err, io.ErrUnexpectedEOF) {
				break // обрезано лимитом maxLogBytes — отдаём то, что успели прочитать
			}
			return nil, fmt.Errorf("docker: read log header: %w", err)
		}

		stream := model.StreamStdout
		switch header[0] {
		case 1:
		case 2:
			stream = model.StreamStderr
		default: // 0 = stdin; в логах не встречается, но не падаем
		}

		size := binary.BigEndian.Uint32(header[4:8])
		payload := make([]byte, size)
		if _, err := io.ReadFull(r, payload); err != nil {
			break // неполный кадр (обрезан лимитом) — пропускаем
		}

		data := append(buf[stream], payload...)
		// Отрезаем все полные строки, хвост без '\n' оставляем до следующего кадра.
		for {
			i := bytes.IndexByte(data, '\n')
			if i < 0 {
				break
			}
			lines = append(lines, model.LogLine{Stream: stream, Text: strings.TrimRight(string(data[:i]), "\r")})
			data = data[i+1:]
		}
		buf[stream] = data
	}

	// Хвосты без завершающего '\n' — тоже строки.
	for _, stream := range []string{model.StreamStdout, model.StreamStderr} {
		if rest := buf[stream]; len(rest) > 0 {
			lines = append(lines, model.LogLine{Stream: stream, Text: string(rest)})
		}
	}
	return lines, nil
}

// splitLines режет «сырой» текст (логи TTY-контейнера) на строки.
func splitLines(stream string, data []byte) []model.LogLine {
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return nil
	}
	parts := strings.Split(text, "\n")
	lines := make([]model.LogLine, 0, len(parts))
	for _, p := range parts {
		lines = append(lines, model.LogLine{Stream: stream, Text: strings.TrimRight(p, "\r")})
	}
	return lines
}

// shortID сокращает 64-символьный ID контейнера до 12 символов, как `docker ps`.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
