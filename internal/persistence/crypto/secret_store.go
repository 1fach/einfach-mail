// Package crypto manages database encryption keys and credential store access.
package crypto

import (
	"errors"
	"fmt"
	"sync"

	"github.com/egoist/mygo"
)

// DefaultCredentialService is the Secret Service namespace of the cache keys.
const DefaultCredentialService = "com.1fach.einfach-mail"

var (
	ErrSecretNotFound         = errors.New("secret not found")
	ErrSecretStoreUnavailable = errors.New("secret store unavailable")
)

type SecretStore interface {
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

type MyGoSecretStore struct {
	module mygo.SecretsModule
}

// NewMyGoSecretStore uses mygo's default service when service is empty.
func NewMyGoSecretStore(service string) *MyGoSecretStore {
	return &MyGoSecretStore{
		module: mygo.Secrets.Service(service),
	}
}

// Get returns ErrSecretNotFound when key is absent.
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

func (s *MyGoSecretStore) Set(key string, value []byte) error {
	if err := s.module.Set(key, value); err != nil {
		return fmt.Errorf("store secret: %w: %w", ErrSecretStoreUnavailable, err)
	}
	return nil
}

// Delete succeeds when key is already absent.
func (s *MyGoSecretStore) Delete(key string) error {
	err := s.module.Delete(key)
	if err == nil || errors.Is(err, mygo.ErrSecretNotFound) {
		return nil
	}
	return fmt.Errorf("delete secret: %w: %w", ErrSecretStoreUnavailable, err)
}

type FakeSecretStore struct {
	mu        sync.RWMutex
	entries   map[string][]byte
	getErr    error
	setErr    error
	deleteErr error
}

func NewFakeSecretStore() *FakeSecretStore {
	return &FakeSecretStore{
		entries: map[string][]byte{},
	}
}

func (s *FakeSecretStore) SetGetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getErr = err
}

func (s *FakeSecretStore) SetSetError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setErr = err
}

func (s *FakeSecretStore) SetDeleteError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteErr = err
}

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
