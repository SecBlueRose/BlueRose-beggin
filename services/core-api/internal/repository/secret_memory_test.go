package repository

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"aegis/services/core-api/internal/model"
)

func TestMemorySecretStoreCRUD(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySecretStore()
	now := time.Now()

	if err := store.Save(ctx, model.Secret{Name: "b", Ciphertext: []byte{1}, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, model.Secret{Name: "a", Ciphertext: []byte{2}, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}

	got, err := store.Get(ctx, "a")
	if err != nil || got.Ciphertext[0] != 2 {
		t.Fatalf("Get(a) = %+v, %v", got, err)
	}

	list, _ := store.List(ctx)
	if len(list) != 2 || list[0].Name != "a" || list[1].Name != "b" {
		t.Fatalf("List() not sorted: %+v", list)
	}

	if err := store.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "a"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Get after delete: want ErrNotFound, got %v", err)
	}
	if err := store.Delete(ctx, "a"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("double delete: want ErrNotFound, got %v", err)
	}
}

func TestMemorySecretStoreCopiesCiphertext(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySecretStore()
	data := []byte{1, 2, 3}
	_ = store.Save(ctx, model.Secret{Name: "x", Ciphertext: data})
	data[0] = 99 // меняем исходный срез после сохранения

	got, _ := store.Get(ctx, "x")
	if got.Ciphertext[0] != 1 {
		t.Fatal("store must keep its own copy of ciphertext")
	}
}

func TestMemorySecretStoreDeleteExpired(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySecretStore()
	now := time.Now()
	_ = store.Save(ctx, model.Secret{Name: "old", ExpiresAt: now.Add(-time.Second)})
	_ = store.Save(ctx, model.Secret{Name: "fresh", ExpiresAt: now.Add(time.Hour)})

	n, _ := store.DeleteExpired(ctx, now)
	if n != 1 {
		t.Fatalf("removed %d, want 1", n)
	}
	if _, err := store.Get(ctx, "fresh"); err != nil {
		t.Fatal("fresh secret must survive")
	}
}

// Запускать с флагом -race, чтобы детектор гонок проверил мьютексы.
func TestMemorySecretStoreConcurrent(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySecretStore()
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i%5))
			_ = store.Save(ctx, model.Secret{Name: name, ExpiresAt: time.Now().Add(time.Minute)})
			_, _ = store.Get(ctx, name)
			_, _ = store.List(ctx)
			_, _ = store.DeleteExpired(ctx, time.Now())
		}()
	}
	wg.Wait()
}
