package repository

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"aegis/services/core-api/internal/model"
)

// MemorySecretStore — хранилище секретов в оперативной памяти.
//
// Для MVP этого достаточно: секреты короткоживущие (TTL), а после рестарта
// сервера они пропадают — для «одноразовых» секретов это даже плюс.
// Когда понадобится постоянное хранение, рядом появится, например,
// PostgresSecretStore с теми же методами, и service менять не придётся.
//
// Хранилище безопасно для одновременного использования из многих горутин:
// HTTP-сервер обрабатывает каждый запрос в своей горутине, поэтому доступ
// к map защищён мьютексом (RWMutex: много читателей ИЛИ один писатель).
type MemorySecretStore struct {
	mu      sync.RWMutex
	secrets map[string]model.Secret
}

// NewMemorySecretStore создаёт пустое хранилище.
func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{secrets: make(map[string]model.Secret)}
}

// Save сохраняет секрет (существующий с тем же именем перезаписывается).
// ctx пока не используется, но нужен для будущих хранилищ (БД, сеть).
func (s *MemorySecretStore) Save(_ context.Context, secret model.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Копируем срез: вызывающий код не сможет «изнутри» изменить данные хранилища.
	secret.Ciphertext = append([]byte(nil), secret.Ciphertext...)
	s.secrets[secret.Name] = secret
	return nil
}

// Get возвращает секрет по имени или ошибку, обёрнутую в model.ErrNotFound.
// Проверку TTL делает service: хранилище просто хранит.
func (s *MemorySecretStore) Get(_ context.Context, name string) (model.Secret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	secret, ok := s.secrets[name]
	if !ok {
		return model.Secret{}, fmt.Errorf("secret %q: %w", name, model.ErrNotFound)
	}
	return secret, nil
}

// Delete удаляет секрет. Удаление несуществующего — ErrNotFound.
func (s *MemorySecretStore) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.secrets[name]; !ok {
		return fmt.Errorf("secret %q: %w", name, model.ErrNotFound)
	}
	delete(s.secrets, name)
	return nil
}

// List возвращает все секреты, отсортированные по имени
// (порядок обхода map в Go случаен, а API должен отвечать стабильно).
func (s *MemorySecretStore) List(_ context.Context) ([]model.Secret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Secret, 0, len(s.secrets))
	for _, secret := range s.secrets {
		out = append(out, secret)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// DeleteExpired удаляет все секреты, у которых истёк TTL, и возвращает их число.
func (s *MemorySecretStore) DeleteExpired(_ context.Context, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for name, secret := range s.secrets {
		if secret.Expired(now) {
			delete(s.secrets, name) // удалять из map во время range в Go безопасно
			removed++
		}
	}
	return removed, nil
}
