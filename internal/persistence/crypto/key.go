package crypto

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
)

const (
	// KeyBytes is the length in bytes of a 256-bit database encryption key.
	KeyBytes = 32
	// HexKeyLength is the length in hex digits of an encoded 256-bit key for Adiantum.
	HexKeyLength = KeyBytes * 2
)

var (
	// ErrMissingKey reports that an existing database has no usable encryption key.
	ErrMissingKey = errors.New("missing encryption key")
	// ErrInvalidKey reports that key bytes or hex encoding do not form a valid 256-bit key.
	ErrInvalidKey = errors.New("invalid encryption key")
)

// Key holds a 256-bit database encryption key that can be explicitly zeroed.
type Key struct {
	raw [KeyBytes]byte
}

// NewKey validates and copies raw into a new Key.
func NewKey(raw []byte) (*Key, error) {
	if len(raw) != KeyBytes {
		return nil, fmt.Errorf("key length %d: %w", len(raw), ErrInvalidKey)
	}
	var key Key
	copy(key.raw[:], raw)
	return &key, nil
}

// GenerateKey generates a cryptographically random 256-bit Key.
func GenerateKey() (*Key, error) {
	var key Key
	if _, err := rand.Read(key.raw[:]); err != nil {
		ZeroBytes(key.raw[:])
		return nil, fmt.Errorf("generate encryption key: %w", err)
	}
	return &key, nil
}

// Bytes returns a defensive copy of the raw 32-byte key.
func (k *Key) Bytes() []byte {
	copied := make([]byte, KeyBytes)
	copy(copied, k.raw[:])
	return copied
}

// Hex encodes the key as 64 lowercase hexadecimal digits for Adiantum's hexkey parameter.
func (k *Key) Hex() string {
	return hex.EncodeToString(k.raw[:])
}

// Zero overwrites the key's internal byte storage with zeros.
func (k *Key) Zero() {
	if k == nil {
		return
	}
	ZeroBytes(k.raw[:])
}

// String prevents accidental key disclosure in formatted output or logs.
func (k *Key) String() string {
	return "[REDACTED]"
}

// GoString prevents accidental key disclosure via %#v formatting.
func (k *Key) GoString() string {
	return "crypto.Key{[REDACTED]}"
}

// ZeroBytes overwrites buf with zeros and keeps the slice live so the compiler
// does not elide the wipe.
func ZeroBytes(buf []byte) {
	clear(buf)
	runtime.KeepAlive(buf)
}

// EncodeHexKey validates a 32-byte key and returns its 64-character hex representation.
func EncodeHexKey(raw []byte) (string, error) {
	if len(raw) != KeyBytes {
		return "", fmt.Errorf("key length %d: %w", len(raw), ErrInvalidKey)
	}
	return hex.EncodeToString(raw), nil
}

// DecodeHexKey validates a 64-character hex string and returns the decoded 32-byte key.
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

// ValidateHexKey checks that hexKey is a valid 64-character hexadecimal key.
func ValidateHexKey(hexKey string) error {
	decoded, err := DecodeHexKey(hexKey)
	if err != nil {
		return err
	}
	ZeroBytes(decoded)
	return nil
}

// LoadOrCreateKey retrieves an account's 256-bit key from store, or creates and
// persists a new key when neither the secret nor existing database files exist.
//
// When existingData is true and the secret is absent or malformed, LoadOrCreateKey
// returns ErrMissingKey and never replaces the key.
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

// DeleteKey removes secretName from store, treating an already-absent secret as success.
func DeleteKey(store SecretStore, secretName string) error {
	err := store.Delete(secretName)
	if err == nil || errors.Is(err, ErrSecretNotFound) {
		return nil
	}
	return fmt.Errorf("delete cache key: %w", err)
}
