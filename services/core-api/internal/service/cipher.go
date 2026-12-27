package service

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// Cipher шифрует значения секретов алгоритмом AES-256-GCM.
//
// Почему GCM: это AEAD-режим (Authenticated Encryption with Associated Data).
// Он не только прячет данные, но и гарантирует, что их никто не подменил:
// любое изменение шифротекста — и Decrypt вернёт ошибку.
//
// Associated Data (AAD) — открытые данные, которые «привязываются» к
// шифротексту. Мы передаём туда имя секрета: тогда шифротекст секрета
// "db-password" нельзя тайно скопировать под имя "api-key" —
// расшифровка под чужим именем не пройдёт.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher создаёт шифр из 32-байтового ключа.
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("cipher: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("cipher: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt возвращает nonce || ciphertext.
//
// Nonce (12 случайных байт) обязан быть уникальным для каждого шифрования
// одним ключом — повтор nonce в GCM ломает защиту. Поэтому берём его из
// криптографического генератора crypto/rand и храним рядом с шифротекстом
// (nonce не секретен).
func (c *Cipher) Encrypt(plaintext, aad []byte) ([]byte, error) {
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("cipher: generate nonce: %w", err)
	}
	// Seal дописывает шифротекст в конец первого аргумента (nonce).
	return c.aead.Seal(nonce, nonce, plaintext, aad), nil
}

// ErrDecrypt — данные повреждены, подменены или зашифрованы другим ключом.
var ErrDecrypt = errors.New("cipher: decryption failed")

// Decrypt разбирает nonce || ciphertext и расшифровывает.
func (c *Cipher) Decrypt(data, aad []byte) ([]byte, error) {
	n := c.aead.NonceSize()
	if len(data) < n+c.aead.Overhead() {
		return nil, ErrDecrypt
	}
	plaintext, err := c.aead.Open(nil, data[:n], data[n:], aad)
	if err != nil {
		// Наружу не отдаём подробности: они не помогут пользователю,
		// но могут помочь атакующему.
		return nil, ErrDecrypt
	}
	return plaintext, nil
}
