package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"

	"golang.org/x/crypto/argon2"
)

func wipe(bytes []byte) { clear(bytes) }

// These are argon2 0.5's Rust Argon2::default() parameters. Changing them
// without storing a version would make existing portable vaults unreadable.
func deriveKey(password string, salt []byte) []byte {
	passwordBytes := []byte(password)
	defer wipe(passwordBytes)
	return argon2.IDKey(passwordBytes, salt, 2, 19*1024, 1, 32)
}

func encrypt(key, plaintext []byte) (nonce, ciphertext []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return nonce, gcm.Seal(nil, nonce, plaintext, nil), nil
}

func decrypt(key, nonce, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(nonce) != 12 {
		return nil, errors.New("凭据解密失败")
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, errors.New("凭据解密失败")
	}
	return plaintext, nil
}
