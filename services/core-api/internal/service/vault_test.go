package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"aegis/services/core-api/internal/model"
	"aegis/services/core-api/internal/repository"
)

// newTestVault создаёт Vault с «поддельными часами»: двигая *clock,
// тест мгновенно «проматывает» время, не вызывая time.Sleep.
func newTestVault(t *testing.T) (*VaultService, *repository.MemorySecretStore, *time.Time) {
	t.Helper()
	store := repository.NewMemorySecretStore()
	v := NewVaultService(store, testCipher(t), VaultOptions{DefaultTTL: time.Hour, MaxTTL: 24 * time.Hour})
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	v.now = func() time.Time { return clock }
	return v, store, &clock
}

func TestVaultPutGet(t *testing.T) {
	ctx := context.Background()
	v, store, _ := newTestVault(t)

	meta, err := v.Put(ctx, "db-password", "hunter2", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := meta.ExpiresAt.Sub(meta.CreatedAt); got != time.Hour {
		t.Errorf("default TTL = %v, want 1h", got)
	}

	// В хранилище — только шифротекст.
	raw, _ := store.Get(ctx, "db-password")
	if strings.Contains(string(raw.Ciphertext), "hunter2") {
		t.Fatal("plaintext leaked into the store")
	}

	got, err := v.Get(ctx, "db-password")
	if err != nil || got.Value != "hunter2" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
}

func TestVaultCheckKey(t *testing.T) {
	ctx := context.Background()
	v, store, _ := newTestVault(t)

	// Пустому хранилищу подходит любой ключ.
	if err := v.CheckKey(ctx); err != nil {
		t.Fatalf("empty store: %v", err)
	}
	if _, err := v.Put(ctx, "good", "value", 0); err != nil {
		t.Fatal(err)
	}
	// Одна повреждённая запись не должна мешать запуску. Имя "bad" стоит
	// раньше "good" по алфавиту, поэтому проверка наткнётся на неё первой.
	_ = store.Save(ctx, model.Secret{Name: "bad", Ciphertext: []byte("garbage")})
	if err := v.CheckKey(ctx); err != nil {
		t.Fatalf("right key: %v", err)
	}

	// Те же секреты, но сервер запустили с другим ключом.
	other, err := NewCipher([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewVaultService(store, other, VaultOptions{}).CheckKey(ctx); err == nil {
		t.Fatal("wrong key must be reported")
	}
}

func TestVaultTTLExpiry(t *testing.T) {
	ctx := context.Background()
	v, store, clock := newTestVault(t)

	if _, err := v.Put(ctx, "short", "x", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(ctx, "long", "y", 2*time.Hour); err != nil {
		t.Fatal(err)
	}

	*clock = clock.Add(time.Minute) // ровно на границе TTL секрет уже истёк

	if _, err := v.Get(ctx, "short"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expired secret: want ErrNotFound, got %v", err)
	}
	if _, err := store.Get(ctx, "short"); err == nil {
		t.Fatal("expired secret must be deleted on read")
	}

	list, _ := v.List(ctx)
	if len(list) != 1 || list[0].Name != "long" {
		t.Fatalf("List = %+v", list)
	}

	*clock = clock.Add(3 * time.Hour)
	if n, _ := v.PurgeExpired(ctx); n != 1 {
		t.Fatalf("PurgeExpired removed %d, want 1", n)
	}
}

func TestVaultValidation(t *testing.T) {
	ctx := context.Background()
	v, _, _ := newTestVault(t)

	cases := []struct {
		name, secret, value string
		ttl                 time.Duration
	}{
		{"empty name", "", "v", 0},
		{"bad chars", "../etc/passwd", "v", 0},
		{"too long name", strings.Repeat("a", 129), "v", 0},
		{"empty value", "ok", "", 0},
		{"too big value", "ok", strings.Repeat("a", MaxSecretSize+1), 0},
		{"ttl too big", "ok", "v", 25 * time.Hour},
		{"ttl negative", "ok", "v", -time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := v.Put(ctx, tc.secret, tc.value, tc.ttl); !errors.Is(err, model.ErrInvalidArgument) {
				t.Fatalf("want ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestVaultDelete(t *testing.T) {
	ctx := context.Background()
	v, _, _ := newTestVault(t)
	_, _ = v.Put(ctx, "k", "v", 0)

	if err := v.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	if err := v.Delete(ctx, "k"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestVaultJanitorStopsOnCancel(t *testing.T) {
	v, _, _ := newTestVault(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		v.RunJanitor(ctx, time.Millisecond, discardLogger())
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("janitor did not stop after context cancel")
	}
}
