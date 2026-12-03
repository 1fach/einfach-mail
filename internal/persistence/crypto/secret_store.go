// Package crypto manages database encryption keys and credential store access.
package crypto

import (
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo"
)

// DefaultCredentialService is the Secret Service namespace shared across the
// desktop app's encrypted cache keys.
const DefaultCredentialService = "com.1fach.einfach-mail"

var (
	// ErrSecretNotFound reports that no secret is stored under the requested key.
	ErrSecretNotFound = errors.New("secret not found")
	// ErrSecretStoreUnavailable reports that the backing credential store cannot be reached.
	ErrSecretStoreUnavailable = errors.New("secret store unavailable")
)

// SecretStore persists small binary secrets keyed by opaque identifiers.
type SecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// MyGoSecretStore adapts mygo.Secrets to SecretStore.
type MyGoSecretStore struct {
	module mygo.SecretsModule
}

// NewMyGoSecretStore returns a SecretStore backed by mygo.Secrets.
// Passing an empty service uses the application's default mygo service.
func NewMyGoSecretStore(service string) *MyGoSecretStore {
	return &MyGoSecretStore{
		module: mygo.Secrets.Service(service),
	}
}

// Get retrieves the secret stored under key, or ErrSecretNotFound if absent.
func (s *MyGoSecretStore) Get(key string) ([]byte, error) {
	secret, err := s.module.Get(key)
	if err == nil {
		return secret, nil
	}
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, ErrSecretNotFound
	}
	return nil, fmt.Errorf("read secret: %w: %w", ErrSecretStoreUnavailable, err)
}

// Set stores value under key, replacing any prior secret.
func (s *MyGoSecretStore) Set(key string, value []byte) error {
	if err := s.module.Set(key, value); err != nil {
		return fmt.Errorf("store secret: %w: %w", ErrSecretStoreUnavailable, err)
	}
	return nil
}

// Delete removes key from the credential store. Deleting an absent key succeeds.
func (s *MyGoSecretStore) Delete(key string) error {
	err := s.module.Delete(key)
	if err == nil || errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return fmt.Errorf("delete secret: %w: %w", ErrSecretStoreUnavailable, err)
}

// FakeSecretStore is a thread-safe in-memory SecretStore for deterministic tests.
type FakeSecretStore struct {
	mu        sync.RWMutex
	entries   map[string][]byte
	getErr    error
	setErr    error
	deleteErr error
}

// NewFakeSecretStore constructs an empty in-memory SecretStore.
func NewFakeSecretStore() *FakeSecretStore {
	return &FakeSecretStore{
		entries: map[string][]byte{},
	}
}

// SetGetError injects an error returned by subsequent Get calls.
func (s *FakeSecretStore) SetGetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getErr = err
}

// SetSetError injects an error returned by subsequent Set calls.
func (s *FakeSecretStore) SetSetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setErr = err
}

// SetDeleteError injects an error returned by subsequent Delete calls.
func (s *FakeSecretStore) SetDeleteError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteErr = err
}

// Get returns a defensive copy of the secret stored under key.
func (s *FakeSecretStore) Get(key string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.getErr != nil {
		return nil, fmt.Errorf("read secret: %w: %w", ErrSecretStoreUnavailable, s.getErr)
	}
	stored, ok := s.entries[key]
	if !ok {
		return nil, ErrSecretNotFound
	}
	copied := make([]byte, len(stored))
	copy(copied, stored)
	return copied, nil
}

// Set stores a defensive copy of value under key, zeroing any replaced bytes.
func (s *FakeSecretStore) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.setErr != nil {
		return fmt.Errorf("store secret: %w: %w", ErrSecretStoreUnavailable, s.setErr)
	}
	if prev, ok := s.entries[key]; ok {
		ZeroBytes(prev)
	}
	copied := make([]byte, len(value))
	copy(copied, value)
	s.entries[key] = copied
	return nil
}

// Delete zeroes and removes the secret stored under key.
func (s *FakeSecretStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.deleteErr != nil {
		return fmt.Errorf("delete secret: %w: %w", ErrSecretStoreUnavailable, s.deleteErr)
	}
	if prev, ok := s.entries[key]; ok {
		ZeroBytes(prev)
		delete(s.entries, key)
	}
	return nil
}
