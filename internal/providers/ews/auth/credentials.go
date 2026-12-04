package auth

import (
	"errors"
	"fmt"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/crypto"
)

// MaxPasswordBytes bounds a stored EWS password.
const MaxPasswordBytes = 4096

// ErrInvalidPassword reports an empty or oversized password.
var ErrInvalidPassword = errors.New("ews password must be 1..4096 bytes")

// CredentialStore keeps one EWS password per account in a [crypto.SecretStore].
// Keys are scoped by account ID so accounts never share a secret slot.
type CredentialStore struct {
	secrets crypto.SecretStore
}

// NewCredentialStore wraps secrets.
func NewCredentialStore(secrets crypto.SecretStore) CredentialStore {
	return CredentialStore{secrets: secrets}
}

// SavePassword stores password for account.
func (s CredentialStore) SavePassword(account shared.AccountID, password []byte) error {
	if len(password) == 0 || len(password) > MaxPasswordBytes {
		return ErrInvalidPassword
	}
	key, err := passwordKey(account)
	if err != nil {
		return err
	}
	if err := s.secrets.Set(key, password); err != nil {
		return fmt.Errorf("save ews password: %w", err)
	}
	return nil
}

// LoadPassword returns the stored password; the caller zeroes it after use.
// A missing secret wraps [crypto.ErrSecretNotFound].
func (s CredentialStore) LoadPassword(account shared.AccountID) ([]byte, error) {
	key, err := passwordKey(account)
	if err != nil {
		return nil, err
	}
	password, err := s.secrets.Get(key)
	if err != nil {
		return nil, fmt.Errorf("load ews password: %w", err)
	}
	if len(password) == 0 || len(password) > MaxPasswordBytes {
		crypto.ZeroBytes(password)
		return nil, ErrInvalidPassword
	}
	return password, nil
}

// DeletePassword removes the stored password; an absent secret is success.
func (s CredentialStore) DeletePassword(account shared.AccountID) error {
	key, err := passwordKey(account)
	if err != nil {
		return err
	}
	if err := crypto.DeleteKey(s.secrets, key); err != nil {
		return fmt.Errorf("delete ews password: %w", err)
	}
	return nil
}

func passwordKey(account shared.AccountID) (string, error) {
	if account.Value() == "" {
		return "", shared.ErrEmptyIdentifier
	}
	return "ews-password:" + account.Value(), nil
}
