package shared

import (
	"context"
	"errors"
	"time"

	domainshared "einfach-mail/internal/domain/shared"
)

var (
	ErrOperationInProgress = errors.New("another operation is active for this account")
	ErrAccountMismatch     = errors.New("the operation belongs to another account")
)

// Each provider error is a user-safe category. Providers wrap it with %w to add
// context.
var (
	ErrSignInRequired = errors.New("sign-in is required")
	ErrAccessDenied   = errors.New("access was denied")
	// ErrUnsupportedOperation is what ports return for every method a provider has
	// not implemented, so callers fail closed.
	ErrUnsupportedOperation       = errors.New("this account does not support that operation")
	ErrCredentialStoreUnavailable = errors.New("the credential service is unavailable")
	ErrServiceUnavailable         = errors.New("the service is unavailable")
	ErrInvalidResponse            = errors.New("the service returned invalid data")
	ErrResourceLimitExceeded      = errors.New("the request exceeded its resource limits")
	// ErrRateLimited is matched by the *RateLimitedError that providers return.
	ErrRateLimited = errors.New("the service is throttling requests")
)

var (
	// ErrCacheUnavailable also covers a failure of the cache's credential service.
	ErrCacheUnavailable = errors.New("the local cache is unavailable")
	// ErrCacheInUse reports that another cache handle or lifecycle operation owns an
	// account lock.
	ErrCacheInUse = errors.New("the local cache is in use")
	// ErrCacheMissingEncryptionKey reports an existing cache whose encryption key is
	// missing or malformed.
	ErrCacheMissingEncryptionKey = errors.New("the local cache encryption key is unavailable")
	ErrCacheInvalidData          = errors.New("the local cache contains invalid data")
	ErrCacheAccountMismatch      = errors.New("the local cache belongs to another account")
	// ErrCacheNewerSchema reports a cache that a newer version of the app updated
	// and this version cannot roll back. Updating the app is the only way to open it.
	ErrCacheNewerSchema = errors.New("the local cache was updated by a newer version")
)

var (
	ErrRepeatedCursor     = errors.New("the service repeated a synchronization cursor")
	ErrRepeatedDeltaReset = errors.New("the service repeatedly reset the synchronization state")
	// ErrDeltaCursorRejected reports a saved delta cursor the provider refused with
	// an undocumented client error. Only a rebuild from a fresh initial request
	// recovers it.
	ErrDeltaCursorRejected   = errors.New("the service rejected the saved synchronization position")
	ErrPageLimitExceeded     = errors.New("the synchronization reached its per-attempt page limit")
	ErrResponseLimitExceeded = errors.New("the synchronization reached its response size limit")
)

type RateLimitedError struct {
	// RetryAfter is None when the provider gave no usable delay.
	RetryAfter domainshared.Option[time.Duration]
}

func (e *RateLimitedError) Error() string { return ErrRateLimited.Error() }

func (e *RateLimitedError) Is(target error) bool { return target == ErrRateLimited }

// OutcomeUnknown reports whether a provider write may have happened despite err:
// the provider returned unknown, or the request was cancelled or timed out,
// possibly after dispatch. Workflows keep recovery markers for such outcomes and
// never retry them.
func OutcomeUnknown(err, unknown error) bool {
	return errors.Is(err, unknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded)
}
