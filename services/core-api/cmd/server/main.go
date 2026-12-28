// Команда server — точка входа Core API (REST API платформы Aegis).
//
// main.go должен оставаться «тонким»: загрузить конфиг, собрать зависимости
// и запустить HTTP-сервер. Вся остальная логика живёт в пакетах internal/.
//
// Запуск из корня репозитория:
//
//	go run ./services/core-api/cmd/server
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	// Путь импорта = имя модуля из go.mod ("aegis") + путь до папки пакета.
	"aegis/services/core-api/internal/config"
	"aegis/services/core-api/internal/handler"
	"aegis/services/core-api/internal/repository"
	"aegis/services/core-api/internal/service"
)

// version подставляется при сборке:
//
//	go build -ldflags "-X main.version=0.1.0" ./services/core-api/cmd/server
var version = "dev"

func main() {
	// `server healthcheck` — режим для Docker HEALTHCHECK: в минимальном
	// образе (distroless) нет curl, поэтому бинарник проверяет себя сам.
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}

	// Вся работа — в run(), который возвращает ошибку. Так main остаётся
	// единственным местом с os.Exit, а defer внутри run() успевают выполниться.
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "core-api:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := newLogger(cfg)

	// --- Aegis Vault ---
	key := cfg.VaultKey
	if key == nil {
		// Только вне production (в production config.Load вернул бы ошибку).
		// Временный ключ живёт до перезапуска — вместе с in-memory секретами.
		key = make([]byte, config.VaultKeySize)
		if _, err := rand.Read(key); err != nil {
			return fmt.Errorf("generate vault key: %w", err)
		}
		logger.Warn("AEGIS_VAULT_KEY is not set: using an ephemeral random key (dev only)")
	}
	cipher, err := service.NewCipher(key)
	if err != nil {
		return err
	}
	store, err := openSecretStore(cfg, logger)
	if err != nil {
		return err
	}
	vault := service.NewVaultService(store, cipher, service.VaultOptions{
		DefaultTTL: cfg.VaultDefaultTTL,
		MaxTTL:     cfg.VaultMaxTTL,
	})
	if err := vault.CheckKey(context.Background()); err != nil {
		return fmt.Errorf("AEGIS_VAULT_KEY does not match %s: %w", cfg.VaultFile, err)
	}

	// --- Aegis Monitor ---
	// ВАЖНО: переменная имеет тип интерфейса и по умолчанию равна nil.
	// Если бы мы присвоили ей (*DockerClient)(nil), интерфейс стал бы
	// НЕ nil (в нём лежит тип), и проверка m.docker == nil в сервисе
	// перестала бы работать. Классическая ловушка Go.
	var docker service.ContainerSource
	if dc, err := repository.NewDockerClient(cfg.DockerHost); err != nil {
		logger.Warn("docker monitoring disabled", "error", err)
	} else {
		docker = dc
	}
	monitor := service.NewMonitorService(docker, version)

	if cfg.APIToken == "" {
		logger.Warn("AEGIS_API_TOKEN is not set: API authentication is DISABLED (dev only)")
	}

	// Без дашборда API работает, поэтому это предупреждение, а не ошибка.
	// Частая причина: сервер запущен не из корня репозитория.
	if cfg.WebDir != "" {
		if _, err := os.Stat(filepath.Join(cfg.WebDir, "index.html")); err != nil {
			logger.Warn("web dashboard not found, check AEGIS_WEB_DIR", "error", err)
		}
	}

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: handler.New(handler.Options{
			Vault:    vault,
			Monitor:  monitor,
			Logger:   logger,
			APIToken: cfg.APIToken,
			Version:  version,
			WebDir:   cfg.WebDir,
		}),
		// Таймауты защищают от медленных клиентов (атака Slowloris):
		// без них одно «зависшее» соединение держит ресурсы бесконечно.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// ctx отменится по Ctrl+C (SIGINT) или по SIGTERM (так Docker
	// останавливает контейнер).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go vault.RunJanitor(ctx, time.Minute, logger)

	// ListenAndServe блокирует, поэтому запускаем его в горутине,
	// а ошибку передаём через канал.
	serverErr := make(chan error, 1)
	go func() {
		logger.Info("core-api started", "addr", srv.Addr, "env", cfg.Env, "version", version)
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		// Сервер упал сам (например, порт занят).
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	// Graceful shutdown: перестаём принимать новые соединения и даём
	// текущим запросам до 10 секунд на завершение.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := <-serverErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	logger.Info("core-api stopped")
	return nil
}

// openSecretStore выбирает, где хранить секреты: в файле или только в памяти.
func openSecretStore(cfg *config.Config, logger *slog.Logger) (service.SecretStore, error) {
	if cfg.VaultFile == "" {
		logger.Info("vault: secrets are kept in memory and will be lost on restart")
		return repository.NewMemorySecretStore(), nil
	}
	// Временный ключ после перезапуска будет другим, и файл стал бы бесполезен.
	if cfg.VaultKey == nil {
		logger.Warn("vault: AEGIS_VAULT_FILE is ignored without AEGIS_VAULT_KEY, secrets will be lost on restart")
		return repository.NewMemorySecretStore(), nil
	}
	store, err := repository.OpenFileSecretStore(cfg.VaultFile)
	if err != nil {
		// Возвращаем именно nil, а не store: см. пояснение про nil-интерфейс в run().
		return nil, err
	}
	logger.Info("vault: secrets are stored in a file", "path", cfg.VaultFile)
	return store, nil
}

// healthcheck запрашивает /healthz у сервера на localhost и возвращает
// код выхода: 0 — здоров, 1 — нет.
func healthcheck() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}

// newLogger: в production — JSON (удобно для сборщиков логов),
// в разработке — читаемый текст.
func newLogger(cfg *config.Config) *slog.Logger {
	if cfg.IsProduction() {
		return slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, nil))
}
