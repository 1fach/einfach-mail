package shared

import (
	"context"
	"errors"
	"time"

	domainshared "einfach-mail/internal/domain/shared"
)

// Workflow errors shared by every account-scoped workflow.
var (
	// ErrOperationInProgress reports that another operation holds a conflicting
	// account, folder, or calendar-view reservation.
	ErrOperationInProgress = errors.New("another operation is active for this account")
	// ErrAccountMismatch reports a value or resource scoped to another account.
	ErrAccountMismatch = errors.New("the operation belongs to another account")
)

// Provider errors shared by the account, mail, and calendar provider ports.
// Each is a user-safe category; providers wrap them with %w when they add
// context.
var (
	// ErrSignInRequired reports that the account has no usable provider session.
	ErrSignInRequired = errors.New("sign-in is required")
	// ErrAccessDenied reports that the provider denied access to the requested data.
	ErrAccessDenied = errors.New("access was denied")
	// ErrUnsupportedOperation reports an operation the account's provider does not support.
	// Ports return it for every method a provider has not implemented, so callers
	// fail closed.
	ErrUnsupportedOperation = errors.New("this account does not support that operation")
	// ErrCredentialStoreUnavailable reports that the credential service could not
	// read, store, or remove a credential.
	ErrCredentialStoreUnavailable = errors.New("the credential service is unavailable")
	// ErrServiceUnavailable reports a network or service failure.
	ErrServiceUnavailable = errors.New("the service is unavailable")
	// ErrInvalidResponse reports provider data that cannot be mapped to domain values.
	ErrInvalidResponse = errors.New("the service returned invalid data")
	// ErrResourceLimitExceeded reports a response or traversal above the provider's bounds.
	ErrResourceLimitExceeded = errors.New("the request exceeded its resource limits")
	// ErrRateLimited reports provider throttling. Providers return a
	// *RateLimitedError, which matches it with errors.Is.
	ErrRateLimited = errors.New("the service is throttling requests")
)

// Cache errors shared by the account, mail, and calendar cache ports.
var (
	// ErrCacheUnavailable reports that the encrypted cache or its credential service is unavailable.
	ErrCacheUnavailable = errors.New("the local cache is unavailable")
	// ErrCacheInUse reports that another cache handle or lifecycle operation owns an account lock.
	ErrCacheInUse = errors.New("the local cache is in use")
	// ErrCacheMissingEncryptionKey reports an existing cache whose encryption key is missing or malformed.
	ErrCacheMissingEncryptionKey = errors.New("the local cache encryption key is unavailable")
	// ErrCacheInvalidData reports stored values that do not satisfy the cache contract.
	ErrCacheInvalidData = errors.New("the local cache contains invalid data")
	// ErrCacheAccountMismatch reports a request for an account that does not own the cache.
	ErrCacheAccountMismatch = errors.New("the local cache belongs to another account")
)

// Synchronization errors shared by the mail and calendar sync workflows.
var (
	// ErrRepeatedCursor reports a provider that returned a cursor already used in this attempt.
	ErrRepeatedCursor = errors.New("the service repeated a synchronization cursor")
	// ErrRepeatedDeltaReset reports a provider that reset the cursor more often than allowed.
	ErrRepeatedDeltaReset = errors.New("the service repeatedly reset the synchronization state")
	// ErrDeltaCursorRejected reports a saved delta cursor the provider refused with
	// an undocumented client error. Only a rebuild from a fresh initial request recovers it.
	ErrDeltaCursorRejected = errors.New("the service rejected the saved synchronization position")
	// ErrPageLimitExceeded reports an attempt that reached MaxDeltaPagesPerAttempt.
	ErrPageLimitExceeded = errors.New("the synchronization reached its per-attempt page limit")
	// ErrResponseLimitExceeded reports an attempt that reached MaxSyncResponseBytes.
	ErrResponseLimitExceeded = errors.New("the synchronization reached its response size limit")
)

// RateLimitedError reports provider throttling with the delay it advised.
type RateLimitedError struct {
	// RetryAfter is the advised delay, or None when the provider gave no usable value.
	RetryAfter domainshared.Option[time.Duration]
}

// Error returns the user-safe message.
func (e *RateLimitedError) Error() string { return ErrRateLimited.Error() }

// Is reports whether target is ErrRateLimited.
func (e *RateLimitedError) Is(target error) bool { return target == ErrRateLimited }

// OutcomeUnknown reports whether a provider write error leaves the write's
// outcome uncertain: the provider returned unknown, or the request was
// cancelled or timed out, which may have happened after dispatch. Workflows
// keep recovery markers for uncertain outcomes and never retry them.
func OutcomeUnknown(err, unknown error) bool {
	return errors.Is(err, unknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}
