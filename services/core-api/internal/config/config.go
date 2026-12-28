// Package config — настройки Core API из переменных окружения.
//
// Правило проекта: секреты (токен API, ключ шифрования) живут только
// в переменных окружения или в .env, но никогда не в коде.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Возможные значения переменной ENV.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
	EnvTest        = "test"
)

// VaultKeySize — длина ключа шифрования Vault в байтах (AES-256 = 32 байта).
const VaultKeySize = 32

// Config хранит все настройки нашего API-сервера.
type Config struct {
	Port string // PORT: порт HTTP-сервера
	Env  string // ENV: development, production или test

	// APIToken (AEGIS_API_TOKEN) — токен, который клиенты передают в заголовке
	// "Authorization: Bearer <токен>". Пустой токен = аутентификация выключена
	// (допустимо только вне production).
	APIToken string

	// VaultKey (AEGIS_VAULT_KEY) — 32-байтовый ключ AES-256 в формате base64.
	// nil означает «ключ не задан»: в development main.go сгенерирует
	// временный ключ, в production это ошибка.
	VaultKey []byte

	// VaultFile (AEGIS_VAULT_FILE) — файл, в котором секреты переживают
	// перезапуск. Пусто = хранить только в памяти. Работает вместе с
	// VaultKey: без постоянного ключа сохранённое нечем расшифровать.
	VaultFile string

	VaultDefaultTTL time.Duration // AEGIS_VAULT_DEFAULT_TTL: TTL, если клиент его не указал
	VaultMaxTTL     time.Duration // AEGIS_VAULT_MAX_TTL: максимально допустимый TTL

	// DockerHost (DOCKER_HOST) — адрес Docker Engine API для Aegis Monitor,
	// например unix:///var/run/docker.sock или tcp://127.0.0.1:2375.
	DockerHost string

	// WebDir (AEGIS_WEB_DIR) — папка с файлами веб-дашборда (HTML, CSS, JS).
	// Путь "web" относительный: он отсчитывается от папки, из которой запущен
	// сервер, поэтому запускать его нужно из корня репозитория.
	// Пустая строка = дашборд выключен, работает только API.
	WebDir string
}

// IsProduction сообщает, запущен ли сервер в боевом окружении.
func (c *Config) IsProduction() bool { return c.Env == EnvProduction }

// Load считывает переменные окружения (или берёт значения по умолчанию)
// и проверяет их. Любая ошибка — повод не запускать сервер: лучше упасть
// сразу при старте, чем работать с неверными настройками.
func Load() (*Config, error) {
	cfg := &Config{
		Port:       getEnv("PORT", "8080"),
		Env:        getEnv("ENV", EnvDevelopment),
		APIToken:   getEnv("AEGIS_API_TOKEN", ""),
		DockerHost: getEnv("DOCKER_HOST", "unix:///var/run/docker.sock"),
		WebDir:     getEnv("AEGIS_WEB_DIR", "web"),
		VaultFile:  getEnv("AEGIS_VAULT_FILE", ""),
	}

	// errors.Join собирает все найденные ошибки, чтобы пользователь увидел
	// их разом, а не исправлял по одной.
	var errs []error

	switch cfg.Env {
	case EnvDevelopment, EnvProduction, EnvTest:
	default:
		errs = append(errs, fmt.Errorf("ENV: unknown value %q (want development, production or test)", cfg.Env))
	}

	if port, err := strconv.Atoi(cfg.Port); err != nil || port < 1 || port > 65535 {
		errs = append(errs, fmt.Errorf("PORT: %q is not a valid port number", cfg.Port))
	}

	var err error
	if cfg.VaultKey, err = parseKey(getEnv("AEGIS_VAULT_KEY", "")); err != nil {
		errs = append(errs, fmt.Errorf("AEGIS_VAULT_KEY: %w", err))
	}
	if cfg.VaultDefaultTTL, err = getDuration("AEGIS_VAULT_DEFAULT_TTL", time.Hour); err != nil {
		errs = append(errs, err)
	}
	if cfg.VaultMaxTTL, err = getDuration("AEGIS_VAULT_MAX_TTL", 7*24*time.Hour); err != nil {
		errs = append(errs, err)
	}
	if cfg.VaultDefaultTTL > cfg.VaultMaxTTL {
		errs = append(errs, errors.New("AEGIS_VAULT_DEFAULT_TTL must not exceed AEGIS_VAULT_MAX_TTL"))
	}

	// В production без токена и постоянного ключа запускаться нельзя:
	// иначе API открыт всем, а секреты теряют смысл после рестарта.
	if cfg.IsProduction() {
		if cfg.APIToken == "" {
			errs = append(errs, errors.New("AEGIS_API_TOKEN is required in production"))
		}
		if cfg.VaultKey == nil {
			errs = append(errs, errors.New("AEGIS_VAULT_KEY is required in production"))
		}
	}

	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// getEnv — вспомогательная функция: возвращает значение переменной окружения
// или fallback, если переменная не задана.
func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

// getDuration читает длительность в формате Go: "90s", "15m", "1h30m".
func getDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw, ok := os.LookupEnv(key)
	if !ok || raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s: %q is not a positive duration (example: 1h30m)", key, raw)
	}
	return d, nil
}

// parseKey декодирует ключ из base64 и проверяет длину.
// Пустая строка — не ошибка, а «ключ не задан» (возвращаем nil).
func parseKey(raw string) ([]byte, error) {
	if raw == "" {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("must be base64 (generate: openssl rand -base64 32)")
	}
	if len(key) != VaultKeySize {
		return nil, fmt.Errorf("must decode to %d bytes, got %d", VaultKeySize, len(key))
	}
	return key, nil
}
