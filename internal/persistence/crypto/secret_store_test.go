package crypto_test

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	"einfach-mail/internal/persistence/crypto"
)

var (
	_ crypto.SecretStore = (*crypto.MyGoSecretStore)(nil)
	_ crypto.SecretStore = (*crypto.FakeSecretStore)(nil)
)

func TestNewMyGoSecretStore(t *testing.T) {
	t.Parallel()

	defaultStore := crypto.NewMyGoSecretStore(crypto.DefaultCredentialService)
	if defaultStore == nil {
		t.Fatal("NewMyGoSecretStore returned nil")
	}
	appStore := crypto.NewMyGoSecretStore("")
	if appStore == nil {
		t.Fatal("NewMyGoSecretStore with empty service returned nil")
	}
}

func TestFakeSecretStore_RoundTripAndIsolation(t *testing.T) {
	t.Parallel()

	store := crypto.NewFakeSecretStore()

	if _, err := store.Get("missing"); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("Get(missing) error = %v, want ErrSecretNotFound", err)
	}

	input := []byte{1, 2, 3, 4}
	if err := store.Set("cache-key", input); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	input[0] = 99

	got, err := store.Get("cache-key")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Fatalf("Get returned %v, want [1 2 3 4]", got)
	}
	got[1] = 88

	gotAgain, err := store.Get("cache-key")
	if err != nil {
		t.Fatalf("second Get failed: %v", err)
	}
	if !bytes.Equal(gotAgain, []byte{1, 2, 3, 4}) {
		t.Fatalf("second Get mutated to %v, want [1 2 3 4]", gotAgain)
	}

	if err := store.Delete("cache-key"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if err := store.Delete("cache-key"); err != nil {
		t.Fatalf("repeated Delete failed: %v", err)
	}
	if _, err := store.Get("cache-key"); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("Get after Delete error = %v, want ErrSecretNotFound", err)
	}
}

func TestFakeSecretStore_InjectedErrors(t *testing.T) {
	t.Parallel()

	store := crypto.NewFakeSecretStore()
	lockedErr := errors.New("synthetic keyring locked")

	store.SetGetError(lockedErr)
	_, err := store.Get("k")
	if !errors.Is(err, crypto.ErrSecretStoreUnavailable) || !errors.Is(err, lockedErr) {
		t.Fatalf("Get error = %v, want ErrSecretStoreUnavailable wrapping lockedErr", err)
	}
	if errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("unavailable Get error unexpectedly matched ErrSecretNotFound: %v", err)
	}
	store.SetGetError(nil)

	store.SetSetError(lockedErr)
	err = store.Set("k", []byte("secret"))
	if !errors.Is(err, crypto.ErrSecretStoreUnavailable) || !errors.Is(err, lockedErr) {
		t.Fatalf("Set error = %v, want ErrSecretStoreUnavailable wrapping lockedErr", err)
	}
	store.SetSetError(nil)

	store.SetDeleteError(lockedErr)
	err = store.Delete("k")
	if !errors.Is(err, crypto.ErrSecretStoreUnavailable) || !errors.Is(err, lockedErr) {
		t.Fatalf("Delete error = %v, want ErrSecretStoreUnavailable wrapping lockedErr", err)
	}
}

func TestFakeSecretStore_ConcurrentAccess(t *testing.T) {
	t.Parallel()

	store := crypto.NewFakeSecretStore()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := fmt.Sprintf("key-%d", id%4)
			val := []byte(fmt.Sprintf("synthetic-secret-%d", id))
			if err := store.Set(key, val); err != nil {
				t.Errorf("Set(%q) failed: %v", key, err)
			}
			_, err := store.Get(key)
			if err != nil && !errors.Is(err, crypto.ErrSecretNotFound) {
				t.Errorf("Get(%q) unexpected error: %v", key, err)
			}
			if err := store.Delete(key); err != nil {
				t.Errorf("Delete(%q) failed: %v", key, err)
			}
		}(i)
	}
	wg.Wait()
}
