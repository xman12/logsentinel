package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const encPrefix = "enc:v1:"

type Box struct {
	gcm cipher.AEAD
}

// NewBox creates an AES-256-GCM cipher box. If keyMaterial is empty, a persistent
// local key file is generated in dataDir/.secret.key with 0600 permissions.
func NewBox(keyMaterial, dataDir string) (*Box, error) {
	if keyMaterial == "" {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return nil, fmt.Errorf("create data dir: %w", err)
		}
		keyFile := filepath.Join(dataDir, ".secret.key")
		b, err := os.ReadFile(keyFile)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("read key file: %w", err)
			}
			raw := make([]byte, 32)
			if _, err := io.ReadFull(rand.Reader, raw); err != nil {
				return nil, fmt.Errorf("generate random key: %w", err)
			}
			encoded := base64.StdEncoding.EncodeToString(raw)
			if err := os.WriteFile(keyFile, []byte(encoded), 0o600); err != nil {
				return nil, fmt.Errorf("write key file: %w", err)
			}
			keyMaterial = encoded
		} else {
			keyMaterial = strings.TrimSpace(string(b))
		}
	}

	sum := sha256.Sum256([]byte(keyMaterial))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("new aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("new gcm: %w", err)
	}
	return &Box{gcm: gcm}, nil
}

func (b *Box) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("nonce: %w", err)
	}
	ciphertext := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (b *Box) Decrypt(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if !strings.HasPrefix(value, encPrefix) {
		return value, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, encPrefix))
	if err != nil {
		return "", fmt.Errorf("base64 decode: %w", err)
	}
	ns := b.gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := b.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(plain), nil
}
