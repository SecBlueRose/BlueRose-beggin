package model

import "time"

// Secret — запись Aegis Vault в том виде, в каком она лежит в хранилище.
// Значение хранится только в зашифрованном виде (Ciphertext):
// открытый текст в репозиторий не попадает никогда.
type Secret struct {
	Name       string
	Ciphertext []byte
	CreatedAt  time.Time
	ExpiresAt  time.Time
}

// Expired сообщает, истёк ли TTL секрета на момент now.
// Время передаём параметром, чтобы в тестах подставлять «поддельные часы».
func (s Secret) Expired(now time.Time) bool {
	return !now.Before(s.ExpiresAt)
}

// Meta возвращает публичные метаданные секрета (без значения).
func (s Secret) Meta() SecretMeta {
	return SecretMeta{Name: s.Name, CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt}
}

// SecretMeta — то, что API отдаёт в списке секретов: значения там нет.
type SecretMeta struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SecretValue — ответ на запрос конкретного секрета: метаданные + значение.
// Встраивание (embedding) SecretMeta «поднимает» его поля на верхний уровень JSON.
type SecretValue struct {
	SecretMeta
	Value string `json:"value"`
}

// PutSecretRequest — тело запроса PUT /api/v1/secrets/{name}.
type PutSecretRequest struct {
	Value string `json:"value"`
	// TTL в формате Go: "30m", "1h", "24h". Пусто — TTL по умолчанию.
	TTL string `json:"ttl,omitempty"`
}
