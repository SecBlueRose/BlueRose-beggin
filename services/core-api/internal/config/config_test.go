package config

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"
)

// clearEnv задаёт всем переменным пустые/дефолтные значения на время теста.
// t.Setenv сам вернёт старые значения после теста.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"PORT", "ENV", "AEGIS_API_TOKEN", "AEGIS_VAULT_KEY",
		"AEGIS_VAULT_DEFAULT_TTL", "AEGIS_VAULT_MAX_TTL", "DOCKER_HOST", "AEGIS_WEB_DIR", "AEGIS_VAULT_FILE"} {
		t.Setenv(k, "")
	}
	t.Setenv("PORT", "8080")
	t.Setenv("ENV", EnvDevelopment)
}

func validKey() string {
	return base64.StdEncoding.EncodeToString(make([]byte, VaultKeySize))
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != "8080" || cfg.Env != EnvDevelopment {
		t.Errorf("got port=%q env=%q", cfg.Port, cfg.Env)
	}
	if cfg.VaultDefaultTTL != time.Hour || cfg.VaultMaxTTL != 7*24*time.Hour {
		t.Errorf("unexpected TTL defaults: %v / %v", cfg.VaultDefaultTTL, cfg.VaultMaxTTL)
	}
	if cfg.VaultKey != nil {
		t.Errorf("VaultKey must be nil when not set")
	}
}

func TestLoadValidKey(t *testing.T) {
	clearEnv(t)
	t.Setenv("AEGIS_VAULT_KEY", validKey())
	t.Setenv("AEGIS_VAULT_FILE", "data/vault.json")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(cfg.VaultKey) != VaultKeySize {
		t.Errorf("key length = %d", len(cfg.VaultKey))
	}
	if cfg.VaultFile != "data/vault.json" {
		t.Errorf("VaultFile = %q", cfg.VaultFile)
	}
}

// Проверяем три случая: переменной нет, она задана, она задана пустой.
func TestLoadWebDir(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		clearEnv(t)
		// «Нет переменной» и «пустая переменная» — разные вещи, поэтому удаляем её.
		// clearEnv уже вызвал t.Setenv, и после теста старое значение вернётся.
		os.Unsetenv("AEGIS_WEB_DIR")
		assertWebDir(t, "web")
	})
	t.Run("custom", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("AEGIS_WEB_DIR", "/srv/aegis/web")
		assertWebDir(t, "/srv/aegis/web")
	})
	t.Run("empty disables dashboard", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("AEGIS_WEB_DIR", "")
		assertWebDir(t, "")
	})
}

// assertWebDir загружает настройки и сравнивает WebDir с ожидаемым.
func assertWebDir(t *testing.T, want string) {
	t.Helper() // при ошибке Go покажет строку теста, а не этой функции
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.WebDir != want {
		t.Errorf("WebDir = %q, want %q", cfg.WebDir, want)
	}
}

// Табличный тест: каждая строка — отдельный сценарий с плохой настройкой.
func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"bad port", map[string]string{"PORT": "abc"}, "PORT"},
		{"port out of range", map[string]string{"PORT": "70000"}, "PORT"},
		{"unknown env", map[string]string{"ENV": "staging"}, "ENV"},
		{"key not base64", map[string]string{"AEGIS_VAULT_KEY": "%%%"}, "base64"},
		{"key wrong size", map[string]string{"AEGIS_VAULT_KEY": base64.StdEncoding.EncodeToString([]byte("short"))}, "32 bytes"},
		{"bad ttl", map[string]string{"AEGIS_VAULT_DEFAULT_TTL": "soon"}, "AEGIS_VAULT_DEFAULT_TTL"},
		{"default > max", map[string]string{"AEGIS_VAULT_DEFAULT_TTL": "2h", "AEGIS_VAULT_MAX_TTL": "1h"}, "must not exceed"},
		{"prod without token", map[string]string{"ENV": EnvProduction, "AEGIS_VAULT_KEY": validKey()}, "AEGIS_API_TOKEN"},
		{"prod without key", map[string]string{"ENV": EnvProduction, "AEGIS_API_TOKEN": "t"}, "AEGIS_VAULT_KEY is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not mention %q", err, tt.wantErr)
			}
		})
	}
}
