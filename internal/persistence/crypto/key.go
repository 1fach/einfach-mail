package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
)

const (
	KeyBytes     = 32
	HexKeyLength = KeyBytes * 2
)

var (
	ErrMissingKey = errors.New("missing encryption key")
	ErrInvalidKey = errors.New("invalid encryption key")
)

type Key struct {
	raw [KeyBytes]byte
}

func NewKey(raw []byte) (*Key, error) {
	if len(raw) != KeyBytes {
		return nil, fmt.Errorf("key length %d: %w", len(raw), ErrInvalidKey)
	}
	var key Key
	copy(key.raw[:], raw)
	return &key, nil
}

func GenerateKey() (*Key, error) {
	var key Key
	if _, err := rand.Read(key.raw[:]); err != nil {
		ZeroBytes(key.raw[:])
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	return &key, nil
}

func (k *Key) Bytes() []byte {
	copied := make([]byte, KeyBytes)
	copy(copied, k.raw[:])
	return copied
}

// Hex returns the form Adiantum's hexkey parameter takes.
func (k *Key) Hex() string {
	return hex.EncodeToString(k.raw[:])
}

func (k *Key) Zero() {
	if k == nil {
		return
	}
	ZeroBytes(k.raw[:])
}

// String keeps the key out of logs and formatted output.
func (k *Key) String() string {
	return "[REDACTED]"
}

func (k *Key) GoString() string {
	return "crypto.Key{[REDACTED]}"
}

// ZeroBytes wipes buf. KeepAlive stops the compiler from eliding the wipe.
func ZeroBytes(buf []byte) {
	clear(buf)
	runtime.KeepAlive(buf)
}

func EncodeHexKey(raw []byte) (string, error) {
	if len(raw) != KeyBytes {
		return "", fmt.Errorf("key length %d: %w", len(raw), ErrInvalidKey)
	}
	return hex.EncodeToString(raw), nil
}

func DecodeHexKey(hexKey string) ([]byte, error) {
	if len(hexKey) != HexKeyLength {
		return nil, fmt.Errorf("hex key length %d: %w", len(hexKey), ErrInvalidKey)
	}
	decoded, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, fmt.Errorf("decode hex key: %w", ErrInvalidKey)
	}
	return decoded, nil
}

func ValidateHexKey(hexKey string) error {
	decoded, err := DecodeHexKey(hexKey)
	if err != nil {
		return err
	}
	ZeroBytes(decoded)
	return nil
}

// LoadOrCreateKey creates a key only when the secret is absent and existingData
// is false. An absent secret with existing data, or a malformed secret, returns
// ErrMissingKey. A key is never replaced.
func LoadOrCreateKey(store SecretStore, secretName string, existingData bool) (*Key, error) {
	secret, err := store.Get(secretName)
	if err == nil {
		defer ZeroBytes(secret)
		if len(secret) != KeyBytes {
			return nil, fmt.Errorf("stored key length %d: %w", len(secret), ErrMissingKey)
		}
		return NewKey(secret)
	}
	if !errors.Is(err, ErrSecretNotFound) {
		return nil, fmt.Errorf("load cache key: %w", err)
	}
	if existingData {
		return nil, ErrMissingKey
	}
	return generateAndStoreKey(store, secretName)
}

func generateAndStoreKey(store SecretStore, secretName string) (*Key, error) {
	key, err := GenerateKey()
	if err != nil {
		return nil, err
	}
	if err := store.Set(secretName, key.raw[:]); err != nil {
		key.Zero()
		return nil, fmt.Errorf("persist cache key: %w", err)
	}
	return key, nil
}

// DeleteKey treats an absent secret as success.
func DeleteKey(store SecretStore, secretName string) error {
	err := store.Delete(secretName)
	if err == nil || errors.Is(err, ErrSecretNotFound) {
		return nil
	}
	return fmt.Errorf("delete cache key: %w", err)
}
