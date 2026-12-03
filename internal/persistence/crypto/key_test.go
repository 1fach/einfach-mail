package crypto_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/persistence/crypto"
)

func TestNewKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     []byte
		wantErr error
	}{
		{
			name:    "valid 32 bytes",
			raw:     bytes.Repeat([]byte{0xab}, crypto.KeyBytes),
			wantErr: nil,
		},
		{
			name:    "nil slice",
			raw:     nil,
			wantErr: crypto.ErrInvalidKey,
		},
		{
			name:    "too short",
			raw:     bytes.Repeat([]byte{0xab}, crypto.KeyBytes-1),
			wantErr: crypto.ErrInvalidKey,
		},
		{
			name:    "too long",
			raw:     bytes.Repeat([]byte{0xab}, crypto.KeyBytes+1),
			wantErr: crypto.ErrInvalidKey,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			key, err := crypto.NewKey(tt.raw)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("NewKey error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewKey unexpected error: %v", err)
			}
			if !bytes.Equal(key.Bytes(), tt.raw) {
				t.Fatalf("Key.Bytes mismatch")
			}
		})
	}
}

func TestGenerateKey_ZeroAndRedaction(t *testing.T) {
	t.Parallel()

	first, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey first failed: %v", err)
	}
	second, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey second failed: %v", err)
	}
	if bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("two generated 256-bit keys were identical")
	}

	hexKey := first.Hex()
	if len(hexKey) != crypto.HexKeyLength {
		t.Fatalf("Hex length = %d, want %d", len(hexKey), crypto.HexKeyLength)
	}
	if err := crypto.ValidateHexKey(hexKey); err != nil {
		t.Fatalf("ValidateHexKey failed on generated key: %v", err)
	}

	if strings.Contains(fmt.Sprintf("%s %v %#v", first, first, first), hexKey) {
		t.Fatal("formatted Key output leaked hex key material")
	}

	first.Zero()
	if !bytes.Equal(first.Bytes(), make([]byte, crypto.KeyBytes)) {
		t.Fatal("Key.Zero did not clear key bytes")
	}
}

func TestZeroBytes(t *testing.T) {
	t.Parallel()

	buf := []byte{1, 2, 3, 4, 5, 6}
	crypto.ZeroBytes(buf)
	for i, b := range buf {
		if b != 0 {
			t.Fatalf("buf[%d] = %d, want 0", i, b)
		}
	}
}

func TestHexKeyEncodingAndValidation(t *testing.T) {
	t.Parallel()

	validRaw := bytes.Repeat([]byte{0x4f}, crypto.KeyBytes)
	validHex, err := crypto.EncodeHexKey(validRaw)
	if err != nil {
		t.Fatalf("EncodeHexKey failed: %v", err)
	}
	if len(validHex) != crypto.HexKeyLength {
		t.Fatalf("EncodeHexKey length = %d, want %d", len(validHex), crypto.HexKeyLength)
	}
	decoded, err := crypto.DecodeHexKey(validHex)
	if err != nil {
		t.Fatalf("DecodeHexKey failed: %v", err)
	}
	if !bytes.Equal(decoded, validRaw) {
		t.Fatal("DecodeHexKey did not round-trip raw key bytes")
	}

	if _, err := crypto.EncodeHexKey(validRaw[:31]); !errors.Is(err, crypto.ErrInvalidKey) {
		t.Fatalf("EncodeHexKey short error = %v, want ErrInvalidKey", err)
	}

	tests := []struct {
		name    string
		hexKey  string
		wantErr bool
	}{
		{name: "valid lowercase", hexKey: validHex, wantErr: false},
		{name: "valid uppercase", hexKey: strings.ToUpper(validHex), wantErr: false},
		{name: "empty", hexKey: "", wantErr: true},
		{name: "too short", hexKey: validHex[:62], wantErr: true},
		{name: "too long", hexKey: validHex + "00", wantErr: true},
		{name: "non-hex chars", hexKey: strings.Repeat("zz", crypto.KeyBytes), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := crypto.ValidateHexKey(tt.hexKey)
			if tt.wantErr && !errors.Is(err, crypto.ErrInvalidKey) {
				t.Fatalf("ValidateHexKey(%q) = %v, want ErrInvalidKey", tt.hexKey, err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("ValidateHexKey(%q) unexpected error: %v", tt.hexKey, err)
			}
		})
	}
}

func TestLoadOrCreateKey(t *testing.T) {
	t.Parallel()

	t.Run("creates and persists key when absent and no existing data", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		key, err := crypto.LoadOrCreateKey(store, "account-new", false)
		if err != nil {
			t.Fatalf("LoadOrCreateKey failed: %v", err)
		}
		defer key.Zero()

		stored, err := store.Get("account-new")
		if err != nil {
			t.Fatalf("stored key lookup failed: %v", err)
		}
		if !bytes.Equal(stored, key.Bytes()) {
			t.Fatal("stored key bytes differ from returned key")
		}
	})

	t.Run("returns existing key when present", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		want := bytes.Repeat([]byte{0x31}, crypto.KeyBytes)
		if err := store.Set("account-existing", want); err != nil {
			t.Fatalf("Set failed: %v", err)
		}

		key, err := crypto.LoadOrCreateKey(store, "account-existing", true)
		if err != nil {
			t.Fatalf("LoadOrCreateKey failed: %v", err)
		}
		defer key.Zero()

		if !bytes.Equal(key.Bytes(), want) {
			t.Fatal("loaded key did not match stored key")
		}
	})

	t.Run("rejects missing key when database already exists without replacing it", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		_, err := crypto.LoadOrCreateKey(store, "account-lost", true)
		if !errors.Is(err, crypto.ErrMissingKey) {
			t.Fatalf("LoadOrCreateKey error = %v, want ErrMissingKey", err)
		}
		if _, getErr := store.Get("account-lost"); !errors.Is(getErr, crypto.ErrSecretNotFound) {
			t.Fatalf("store.Get after missing key = %v, want ErrSecretNotFound", getErr)
		}
	})

	t.Run("rejects malformed stored key as ErrMissingKey without overwriting it", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		malformed := bytes.Repeat([]byte{0x31}, crypto.KeyBytes-1)
		if err := store.Set("account-malformed", malformed); err != nil {
			t.Fatalf("Set failed: %v", err)
		}

		_, err := crypto.LoadOrCreateKey(store, "account-malformed", true)
		if !errors.Is(err, crypto.ErrMissingKey) {
			t.Fatalf("LoadOrCreateKey error = %v, want ErrMissingKey", err)
		}
		stillStored, getErr := store.Get("account-malformed")
		if getErr != nil || !bytes.Equal(stillStored, malformed) {
			t.Fatalf("malformed entry was unexpectedly modified: %v, err=%v", stillStored, getErr)
		}
	})

	t.Run("distinguishes unavailable secret store from missing key", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		store.SetGetError(errors.New("synthetic locked Secret Service"))

		_, err := crypto.LoadOrCreateKey(store, "account-locked", true)
		if !errors.Is(err, crypto.ErrSecretStoreUnavailable) {
			t.Fatalf("LoadOrCreateKey error = %v, want ErrSecretStoreUnavailable", err)
		}
		if errors.Is(err, crypto.ErrMissingKey) {
			t.Fatalf("unavailable secret store error matched ErrMissingKey: %v", err)
		}
	})

	t.Run("propagates set failure when creating a new key", func(t *testing.T) {
		t.Parallel()

		store := crypto.NewFakeSecretStore()
		store.SetSetError(errors.New("synthetic write failure"))

		_, err := crypto.LoadOrCreateKey(store, "account-write-fail", false)
		if !errors.Is(err, crypto.ErrSecretStoreUnavailable) {
			t.Fatalf("LoadOrCreateKey error = %v, want ErrSecretStoreUnavailable", err)
		}
	})
}

func TestDeleteKey(t *testing.T) {
	t.Parallel()

	store := crypto.NewFakeSecretStore()
	if err := store.Set("k", bytes.Repeat([]byte{0x11}, crypto.KeyBytes)); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	if err := crypto.DeleteKey(store, "k"); err != nil {
		t.Fatalf("DeleteKey failed: %v", err)
	}
	if err := crypto.DeleteKey(store, "k"); err != nil {
		t.Fatalf("repeated DeleteKey failed: %v", err)
	}

	store.SetDeleteError(errors.New("synthetic delete error"))
	if err := crypto.DeleteKey(store, "k"); !errors.Is(err, crypto.ErrSecretStoreUnavailable) {
		t.Fatalf("DeleteKey error = %v, want ErrSecretStoreUnavailable", err)
	}
}
