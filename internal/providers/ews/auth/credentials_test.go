package auth

import (
	"bytes"
	"errors"
	"testing"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
)

func mustAccount(t *testing.T, id string) shared.AccountID {
	t.Helper()
	account, err := shared.NewAccountID(id)
	if err != nil {
		t.Fatal(err)
	}
	return account
}

func TestCredentialStore_IsolatesAccounts(t *testing.T) {
	t.Parallel()
	store := NewCredentialStore(crypto.NewFakeSecretStore())
	first, second := mustAccount(t, "account-1"), mustAccount(t, "account-2")

	if err := store.SavePassword(first, []byte("first-secret")); err != nil {
		t.Fatal(err)
	}
	if err := store.SavePassword(second, []byte("second-secret")); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadPassword(first)
	if err != nil || !bytes.Equal(got, []byte("first-secret")) {
		t.Fatalf("LoadPassword(first) = %q, %v", got, err)
	}
	if err := store.DeletePassword(first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadPassword(first); !errors.Is(err, crypto.ErrSecretNotFound) {
		t.Fatalf("deleted password: err = %v", err)
	}
	if got, err := store.LoadPassword(second); err != nil || !bytes.Equal(got, []byte("second-secret")) {
		t.Fatalf("second account affected: %q, %v", got, err)
	}
	if err := store.DeletePassword(first); err != nil {
		t.Fatalf("deleting an absent password must succeed: %v", err)
	}
}

func TestCredentialStore_RejectsInvalid(t *testing.T) {
	t.Parallel()
	store := NewCredentialStore(crypto.NewFakeSecretStore())
	account := mustAccount(t, "account-1")
	if err := store.SavePassword(account, nil); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("empty password: %v", err)
	}
	if err := store.SavePassword(account, make([]byte, MaxPasswordBytes+1)); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("oversized password: %v", err)
	}
	if err := store.SavePassword(shared.AccountID{}, []byte("x")); !errors.Is(err, shared.ErrEmptyIdentifier) {
		t.Fatalf("zero account: %v", err)
	}
}
