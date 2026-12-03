// Package store provides the encrypted per-account SQLite cache foundation,
// including XDG path resolution, lifecycle locking, schema migrations, and
// safe ADR 0029 account removal.
package store

import (
	"errors"

	"einfach-mail/internal/persistence/crypto"
)

var (
	// ErrUnavailable reports that storage paths, locks, SQLite, migrations, or
	// the credential store could not be accessed.
	ErrUnavailable = errors.New("cache unavailable")
	// ErrInUse reports that another open handle or lifecycle operation owns the account cache.
	ErrInUse = errors.New("cache in use")
	// ErrMissingEncryptionKey reports that an existing cache has no usable 256-bit key.
	// It aliases crypto.ErrMissingKey so callers can match either sentinel with errors.Is.
	ErrMissingEncryptionKey = crypto.ErrMissingKey
	// ErrInvalidData reports invalid input or stored cache metadata.
	ErrInvalidData = errors.New("invalid cache data")
	// ErrAccountMismatch reports that an operation targeted a different account than the open handle.
	ErrAccountMismatch = errors.New("account does not match cache scope")
	// ErrPendingMailSend reports that an unresolved mail send/reply marker blocks cache removal.
	ErrPendingMailSend = errors.New("pending mail send blocks cache removal")
	// ErrPendingCalendarEventCreation reports that an unresolved calendar event creation marker blocks cache removal.
	ErrPendingCalendarEventCreation = errors.New("pending calendar event creation blocks cache removal")
	// ErrClosed reports that the AccountDB handle has already been closed or removed.
	ErrClosed = errors.New("account cache handle is closed")
)
