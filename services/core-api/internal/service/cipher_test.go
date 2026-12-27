package service

import (
	"bytes"
	"errors"
	"testing"
)

func testCipher(t *testing.T) *Cipher {
	t.Helper()
	c, err := NewCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCipherRoundTrip(t *testing.T) {
	c := testCipher(t)
	ct, err := c.Encrypt([]byte("s3cr3t"), []byte("db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("s3cr3t")) {
		t.Fatal("ciphertext contains plaintext")
	}
	pt, err := c.Decrypt(ct, []byte("db"))
	if err != nil || string(pt) != "s3cr3t" {
		t.Fatalf("Decrypt = %q, %v", pt, err)
	}
}

func TestCipherNonceIsRandom(t *testing.T) {
	c := testCipher(t)
	a, _ := c.Encrypt([]byte("same"), nil)
	b, _ := c.Encrypt([]byte("same"), nil)
	if bytes.Equal(a, b) {
		t.Fatal("two encryptions of the same value must differ (random nonce)")
	}
}

func TestCipherRejectsTampering(t *testing.T) {
	c := testCipher(t)
	ct, _ := c.Encrypt([]byte("value"), []byte("name"))

	tampered := append([]byte(nil), ct...)
	tampered[len(tampered)-1] ^= 1

	cases := map[string]struct {
		data, aad []byte
	}{
		"modified ciphertext": {tampered, []byte("name")},
		"other name (aad)":    {ct, []byte("other")},
		"too short":           {ct[:5], []byte("name")},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := c.Decrypt(tc.data, tc.aad); !errors.Is(err, ErrDecrypt) {
				t.Fatalf("want ErrDecrypt, got %v", err)
			}
		})
	}

	other, _ := NewCipher(bytes.Repeat([]byte{8}, 32))
	if _, err := other.Decrypt(ct, []byte("name")); !errors.Is(err, ErrDecrypt) {
		t.Fatal("decryption with another key must fail")
	}
}

func TestNewCipherBadKey(t *testing.T) {
	if _, err := NewCipher([]byte("short")); err == nil {
		t.Fatal("expected error for short key")
	}
}
