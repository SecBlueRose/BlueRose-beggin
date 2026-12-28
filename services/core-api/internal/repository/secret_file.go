package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"aegis/services/core-api/internal/model"
)

// FileSecretStore — хранилище секретов в одном JSON-файле.
// В отличие от MemorySecretStore, секреты переживают перезапуск сервера.
//
// В файле лежат только зашифрованные значения: шифрует их service, сюда
// открытый текст не попадает. Имена и сроки жизни секретов видны.
//
// Все секреты держим и в памяти: чтение не трогает диск, а запись каждый раз
// сохраняет файл целиком. Для сотен секретов этого достаточно.
//
// С одним файлом должен работать только один сервер: второй не увидит
// изменений первого и затрёт их.
type FileSecretStore struct {
	path    string
	mu      sync.RWMutex
	secrets map[string]model.Secret
}

// vaultFileVersion записывается в файл. Если формат когда-нибудь изменится,
// сервер поймёт, что файл старый, а не прочитает его неправильно.
const vaultFileVersion = 1

// vaultFile и vaultRecord описывают содержимое файла. Это отдельные типы,
// а не model.Secret с json-тегами: формат файла не должен незаметно
// измениться из-за правки внутренней структуры.
type vaultFile struct {
	Version int           `json:"version"`
	Secrets []vaultRecord `json:"secrets"`
}

type vaultRecord struct {
	Name       string    `json:"name"`
	Ciphertext []byte    `json:"ciphertext"` // []byte в JSON превращается в base64
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// OpenFileSecretStore читает файл path или начинает с пустого хранилища,
// если файла ещё нет. Повреждённый файл — ошибка: молча начать с нуля
// значило бы потерять секреты при первой же записи.
func OpenFileSecretStore(path string) (*FileSecretStore, error) {
	// 0o700: в папку может заглянуть только владелец.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("vault file: %w", err)
	}
	secrets, err := readVaultFile(path)
	if err != nil {
		return nil, fmt.Errorf("vault file %s: %w", path, err)
	}

	s := &FileSecretStore{path: path, secrets: secrets}
	// Сразу пробуем записать то же самое. Если прав на запись нет, лучше
	// узнать об этом при запуске, а не при сохранении первого секрета.
	if err := s.write(secrets); err != nil {
		return nil, err
	}
	return s, nil
}

func readVaultFile(path string) (map[string]model.Secret, error) {
	secrets := make(map[string]model.Secret)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return secrets, nil // первый запуск
	}
	if err != nil {
		return nil, err
	}

	var file vaultFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("file is damaged: %w", err)
	}
	if file.Version != vaultFileVersion {
		return nil, fmt.Errorf("unsupported format version %d (want %d)", file.Version, vaultFileVersion)
	}
	for _, r := range file.Secrets {
		// Поля совпадают по именам и типам, поэтому Go разрешает
		// преобразовать одну структуру в другую напрямую.
		secrets[r.Name] = model.Secret(r)
	}
	return secrets, nil
}

// write сохраняет секреты на диск так, чтобы сбой не испортил старый файл.
//
// Если писать прямо в path и в этот момент выключится питание, на диске
// останется половина файла. Поэтому пишем во временный файл рядом, а потом
// переименовываем: переименование происходит целиком или не происходит вовсе.
func (s *FileSecretStore) write(secrets map[string]model.Secret) (err error) {
	file := vaultFile{Version: vaultFileVersion, Secrets: make([]vaultRecord, 0, len(secrets))}
	for _, secret := range sortedSecrets(secrets) {
		file.Secrets = append(file.Secrets, vaultRecord(secret))
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("vault file: %w", err)
	}

	// CreateTemp сразу создаёт файл с правами 0600: читать может только владелец.
	// Временный файл в той же папке: переименовать на другой диск нельзя.
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".vault-*.tmp")
	if err != nil {
		return fmt.Errorf("vault file: %w", err)
	}
	// Именованный результат err виден в defer: при любой ошибке убираем за собой.
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("vault file: %w", err)
	}
	// Sync просит ОС записать данные на диск, а не держать их в кэше.
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("vault file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("vault file: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("vault file: %w", err)
	}
	return nil
}

// replace сохраняет новый набор секретов на диск и только потом меняет его
// в памяти. Если запись не удалась, всё остаётся как было, и клиент получает
// ошибку, а не «сохранено». Вызывать только под s.mu.Lock().
func (s *FileSecretStore) replace(next map[string]model.Secret) error {
	if err := s.write(next); err != nil {
		return err
	}
	s.secrets = next
	return nil
}

// Save сохраняет секрет (существующий с тем же именем перезаписывается).
func (s *FileSecretStore) Save(_ context.Context, secret model.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Копия: вызывающий код не сможет «изнутри» изменить данные хранилища.
	secret.Ciphertext = slices.Clone(secret.Ciphertext)
	next := maps.Clone(s.secrets)
	next[secret.Name] = secret
	return s.replace(next)
}

// Get возвращает секрет по имени или ошибку, обёрнутую в model.ErrNotFound.
func (s *FileSecretStore) Get(_ context.Context, name string) (model.Secret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	secret, ok := s.secrets[name]
	if !ok {
		return model.Secret{}, fmt.Errorf("secret %q: %w", name, model.ErrNotFound)
	}
	return secret, nil
}

// Delete удаляет секрет. Удаление несуществующего — ErrNotFound.
func (s *FileSecretStore) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.secrets[name]; !ok {
		return fmt.Errorf("secret %q: %w", name, model.ErrNotFound)
	}
	next := maps.Clone(s.secrets)
	delete(next, name)
	return s.replace(next)
}

// List возвращает все секреты, отсортированные по имени.
func (s *FileSecretStore) List(_ context.Context) ([]model.Secret, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedSecrets(s.secrets), nil
}

// DeleteExpired удаляет все секреты, у которых истёк TTL, и возвращает их число.
func (s *FileSecretStore) DeleteExpired(_ context.Context, now time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := maps.Clone(s.secrets)
	maps.DeleteFunc(next, func(_ string, secret model.Secret) bool { return secret.Expired(now) })
	removed := len(s.secrets) - len(next)
	if removed == 0 {
		return 0, nil // ничего не изменилось — диск не трогаем
	}
	if err := s.replace(next); err != nil {
		return 0, err
	}
	return removed, nil
}

func sortedSecrets(secrets map[string]model.Secret) []model.Secret {
	return slices.SortedFunc(maps.Values(secrets), func(a, b model.Secret) int {
		return strings.Compare(a.Name, b.Name)
	})
}
