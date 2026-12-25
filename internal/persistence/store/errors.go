// Package store is the encrypted per-account SQLite cache.
package store

import (
	"errors"

	"einfach-mail/internal/persistence/crypto"
)

var (
	// ErrUnavailable also covers lock and credential store failures.
	ErrUnavailable                  = errors.New("cache unavailable")
	ErrInUse                        = errors.New("cache in use")
	ErrMissingEncryptionKey         = crypto.ErrMissingKey
	ErrInvalidData                  = errors.New("invalid cache data")
	ErrAccountMismatch              = errors.New("account does not match cache scope")
	ErrPendingMailSend              = errors.New("pending mail send blocks cache removal")
	ErrPendingCalendarEventCreation = errors.New("pending calendar event creation blocks cache removal")
	ErrClosed                       = errors.New("account cache handle is closed")
	// ErrNewerSchema reports a cache that a newer version of the app migrated and
	// that no safe rollback can restore. Schema refusal preserves the cache data and key.
	ErrNewerSchema = errors.New("cache was migrated by a newer version")
)
