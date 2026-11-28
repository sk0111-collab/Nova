package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// ErrInvalidCiphertext is returned when an encrypted secret cannot be opened.
var ErrInvalidCiphertext = errors.New("invalid encrypted secret")

// EncryptSecret seals a secret with NOVA_DATA_KEY. Admin TOTP enrollment uses
// the same envelope format as user MFA without duplicating the crypto path.
func EncryptSecret(key, plaintext []byte) ([]byte, error) {
	return encryptWithDataKey(key, plaintext)
}

// DecryptSecret reverses EncryptSecret.
func DecryptSecret(key, blob []byte) ([]byte, error) {
	return decryptWithDataKey(key, blob)
}

// encryptWithDataKey seals a secret with AES-256-GCM using NOVA_DATA_KEY. The
// returned blob is nonce || ciphertext (including the GCM tag).
func encryptWithDataKey(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create data cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// decryptWithDataKey reverses encryptWithDataKey.
func decryptWithDataKey(key, blob []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create data cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	if len(blob) < gcm.NonceSize() {
		return nil, ErrInvalidCiphertext
	}
	plaintext, err := gcm.Open(nil, blob[:gcm.NonceSize()], blob[gcm.NonceSize():], nil)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	return plaintext, nil
}
