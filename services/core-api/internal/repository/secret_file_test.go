package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"aegis/services/core-api/internal/model"
)

// openStore открывает хранилище и останавливает тест, если не получилось.
func openStore(t *testing.T, path string) *FileSecretStore {
	t.Helper()
	store, err := OpenFileSecretStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// Главное свойство: повторно открытое хранилище видит то же самое.
func TestFileSecretStoreSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "data", "vault.json") // папки data ещё нет
	now := time.Now().UTC().Truncate(time.Second)

	store := openStore(t, path)
	for _, name := range []string{"b", "a", "gone"} {
		secret := model.Secret{Name: name, Ciphertext: []byte{1, 2, 3}, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := store.Save(ctx, secret); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Delete(ctx, "gone"); err != nil {
		t.Fatal(err)
	}

	reopened := openStore(t, path)
	list, _ := reopened.List(ctx)
	if len(list) != 2 || list[0].Name != "a" || list[1].Name != "b" {
		t.Fatalf("List() after reopen = %+v", list)
	}
	got, err := reopened.Get(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Ciphertext) != "\x01\x02\x03" || !got.CreatedAt.Equal(now) || !got.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Errorf("secret changed after reopen: %+v", got)
	}
	if _, err := reopened.Get(ctx, "gone"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("deleted secret: want ErrNotFound, got %v", err)
	}
	if err := reopened.Delete(ctx, "gone"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("double delete: want ErrNotFound, got %v", err)
	}
}

func TestFileSecretStoreDeleteExpired(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "vault.json")
	store := openStore(t, path)
	now := time.Now()
	_ = store.Save(ctx, model.Secret{Name: "old", ExpiresAt: now.Add(-time.Second)})
	_ = store.Save(ctx, model.Secret{Name: "fresh", ExpiresAt: now.Add(time.Hour)})

	if n, err := store.DeleteExpired(ctx, now); n != 1 || err != nil {
		t.Fatalf("DeleteExpired() = %d, %v; want 1, nil", n, err)
	}
	list, _ := openStore(t, path).List(ctx) // истёкший исчез и с диска
	if len(list) != 1 || list[0].Name != "fresh" {
		t.Fatalf("on disk: %+v", list)
	}
}

// Непонятный файл нельзя ни принять, ни перезаписать: в нём могут быть секреты.
func TestOpenFileSecretStoreRejectsBadFile(t *testing.T) {
	tests := []struct{ name, content, wantErr string }{
		{"empty", "", "damaged"},
		{"cut off", `{"version":1,"secrets":[{"na`, "damaged"},
		{"future version", `{"version":2,"secrets":[]}`, "version 2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "vault.json")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := OpenFileSecretStore(path)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want mention of %q", err, tt.wantErr)
			}
			if after, _ := os.ReadFile(path); string(after) != tt.content {
				t.Errorf("file was changed: %q", after)
			}
		})
	}
}

// Если записать на диск не удалось, секрет не должен появиться и в памяти:
// иначе он был бы виден до перезапуска, а потом пропал.
func TestFileSecretStoreWriteFailure(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	store := openStore(t, filepath.Join(dir, "vault.json"))
	if err := store.Save(ctx, model.Secret{Name: "kept"}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil { // «ломаем диск»: папки больше нет
		t.Fatal(err)
	}

	if err := store.Save(ctx, model.Secret{Name: "new"}); err == nil {
		t.Fatal("Save must fail")
	}
	if _, err := store.Get(ctx, "new"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unsaved secret is visible: %v", err)
	}
	if err := store.Delete(ctx, "kept"); err == nil {
		t.Fatal("Delete must fail")
	}
	if _, err := store.Get(ctx, "kept"); err != nil {
		t.Errorf("secret must stay after failed delete: %v", err)
	}
}

func TestFileSecretStoreFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vault.json")
	if err := openStore(t, path).Save(context.Background(), model.Secret{Name: "x"}); err != nil {
		t.Fatal(err)
	}

	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temporary files left behind: %v", entries)
	}
	// В Windows права устроены иначе, и Go показывает их только приблизительно.
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("permissions = %o, want 600", perm)
		}
	}
}

// Запускать с флагом -race, чтобы детектор гонок проверил мьютексы.
func TestFileSecretStoreConcurrent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "vault.json")
	store := openStore(t, path)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := string(rune('a' + i))
			if err := store.Save(ctx, model.Secret{Name: name, ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
				t.Error(err)
			}
			_, _ = store.Get(ctx, name)
			_, _ = store.List(ctx)
			_, _ = store.DeleteExpired(ctx, time.Now())
		}()
	}
	wg.Wait()
	if list, _ := openStore(t, path).List(ctx); len(list) != 20 {
		t.Errorf("on disk %d secrets, want 20", len(list))
	}
}
