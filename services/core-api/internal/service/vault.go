package service

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"time"

	"aegis/services/core-api/internal/model"
)

// SecretStore — то, что VaultService ждёт от хранилища.
//
// В Go интерфейс принято объявлять там, где он ИСПОЛЬЗУЕТСЯ (здесь),
// а не там, где реализован (repository). MemorySecretStore и FileSecretStore
// из repository подходят под него автоматически — слово implements в Go не нужно.
// В тестах можно подставить любую другую реализацию.
type SecretStore interface {
	Save(ctx context.Context, s model.Secret) error
	Get(ctx context.Context, name string) (model.Secret, error)
	Delete(ctx context.Context, name string) error
	List(ctx context.Context) ([]model.Secret, error)
	DeleteExpired(ctx context.Context, now time.Time) (int, error)
}

// Ограничения Vault.
const (
	MaxSecretSize = 64 << 10 // 64 КиБ: Vault для паролей и токенов, не для файлов
)

// secretNamePattern — допустимые имена: латиница, цифры, точка, дефис,
// подчёркивание, до 128 символов. Узкий «белый список» проще проверить,
// чем пытаться перечислить все опасные символы.
var secretNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// VaultOptions — настройки TTL.
type VaultOptions struct {
	DefaultTTL time.Duration // если клиент не указал TTL
	MaxTTL     time.Duration // больше нельзя
}

// VaultService — бизнес-логика Aegis Vault (FR-3): шифрует значения,
// следит за TTL и валидирует ввод. Про HTTP ничего не знает.
type VaultService struct {
	store  SecretStore
	cipher *Cipher
	opts   VaultOptions
	now    func() time.Time // источник времени; в тестах подменяется
}

// NewVaultService собирает сервис из хранилища и шифра.
func NewVaultService(store SecretStore, c *Cipher, opts VaultOptions) *VaultService {
	return &VaultService{store: store, cipher: c, opts: opts, now: time.Now}
}

// CheckKey проверяет, что ключ шифрования подходит к уже сохранённым секретам.
// Вызывается при запуске: если ключ сменили, лучше сразу сказать об этом,
// чем отвечать «расшифровка не удалась» на каждый запрос.
//
// Достаточно одного секрета, который расшифровался: значит, ключ верный,
// а если повреждена отдельная запись, это не повод останавливать весь сервер.
func (v *VaultService) CheckKey(ctx context.Context) error {
	secrets, err := v.store.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range secrets {
		if _, err := v.cipher.Decrypt(s.Ciphertext, []byte(s.Name)); err == nil {
			return nil
		}
	}
	if len(secrets) == 0 {
		return nil // проверять не на чем, подойдёт любой ключ
	}
	return fmt.Errorf("cannot decrypt any of %d stored secrets: wrong encryption key", len(secrets))
}

// Put шифрует и сохраняет секрет. ttl == 0 — использовать TTL по умолчанию.
func (v *VaultService) Put(ctx context.Context, name, value string, ttl time.Duration) (model.SecretMeta, error) {
	if err := validateName(name); err != nil {
		return model.SecretMeta{}, err
	}
	if value == "" {
		return model.SecretMeta{}, fmt.Errorf("%w: value must not be empty", model.ErrInvalidArgument)
	}
	if len(value) > MaxSecretSize {
		return model.SecretMeta{}, fmt.Errorf("%w: value is larger than %d bytes", model.ErrInvalidArgument, MaxSecretSize)
	}
	if ttl == 0 {
		ttl = v.opts.DefaultTTL
	}
	if ttl < time.Second || ttl > v.opts.MaxTTL {
		return model.SecretMeta{}, fmt.Errorf("%w: ttl must be between 1s and %s", model.ErrInvalidArgument, v.opts.MaxTTL)
	}

	ciphertext, err := v.cipher.Encrypt([]byte(value), []byte(name))
	if err != nil {
		return model.SecretMeta{}, err
	}

	// UTC + обрезка до секунд: в JSON время выглядит одинаково на всех машинах.
	now := v.now().UTC().Truncate(time.Second)
	secret := model.Secret{
		Name:       name,
		Ciphertext: ciphertext,
		CreatedAt:  now,
		ExpiresAt:  now.Add(ttl),
	}
	if err := v.store.Save(ctx, secret); err != nil {
		return model.SecretMeta{}, fmt.Errorf("save secret: %w", err)
	}
	return secret.Meta(), nil
}

// Get возвращает расшифрованный секрет. Истёкший секрет удаляется
// и считается ненайденным — даже если фоновая чистка до него ещё не дошла.
func (v *VaultService) Get(ctx context.Context, name string) (model.SecretValue, error) {
	if err := validateName(name); err != nil {
		return model.SecretValue{}, err
	}
	secret, err := v.store.Get(ctx, name)
	if err != nil {
		return model.SecretValue{}, err
	}
	if secret.Expired(v.now()) {
		_ = v.store.Delete(ctx, name)
		return model.SecretValue{}, fmt.Errorf("secret %q expired: %w", name, model.ErrNotFound)
	}

	plaintext, err := v.cipher.Decrypt(secret.Ciphertext, []byte(name))
	if err != nil {
		return model.SecretValue{}, fmt.Errorf("secret %q: %w", name, err)
	}
	return model.SecretValue{SecretMeta: secret.Meta(), Value: string(plaintext)}, nil
}

// Delete удаляет секрет.
func (v *VaultService) Delete(ctx context.Context, name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	return v.store.Delete(ctx, name)
}

// List возвращает метаданные всех неистёкших секретов (без значений).
func (v *VaultService) List(ctx context.Context) ([]model.SecretMeta, error) {
	secrets, err := v.store.List(ctx)
	if err != nil {
		return nil, err
	}
	now := v.now()
	out := make([]model.SecretMeta, 0, len(secrets))
	for _, s := range secrets {
		if !s.Expired(now) {
			out = append(out, s.Meta())
		}
	}
	return out, nil
}

// PurgeExpired удаляет все истёкшие секреты и возвращает их количество.
func (v *VaultService) PurgeExpired(ctx context.Context) (int, error) {
	return v.store.DeleteExpired(ctx, v.now())
}

// RunJanitor раз в interval чистит истёкшие секреты, пока не отменён ctx.
// Запускается в отдельной горутине: go vault.RunJanitor(ctx, time.Minute, logger).
func (v *VaultService) RunJanitor(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return // сервер останавливается — выходим, чтобы горутина не «утекла»
		case <-ticker.C:
			n, err := v.PurgeExpired(ctx)
			if err != nil {
				logger.Error("vault janitor failed", "error", err)
			} else if n > 0 {
				logger.Info("vault janitor removed expired secrets", "count", n)
			}
		}
	}
}

func validateName(name string) error {
	if !secretNamePattern.MatchString(name) {
		return fmt.Errorf("%w: secret name must match %s", model.ErrInvalidArgument, secretNamePattern)
	}
	return nil
}
