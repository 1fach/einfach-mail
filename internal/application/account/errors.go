package account

import "errors"

// Account workflow and provider errors. Account providers also return the
// shared categories in the application shared package, such as
// appshared.ErrAccessDenied and appshared.ErrServiceUnavailable.
var (
	// ErrSignInCancelled reports a sign-in cancelled before the credential commit.
	ErrSignInCancelled = errors.New("sign-in was cancelled")
	// ErrInvalidConnectionDetails reports an invalid Exchange endpoint, mailbox, or sign-in identity.
	ErrInvalidConnectionDetails = errors.New("the Exchange server details are invalid")
	// ErrInvalidDiscoverySeed reports a Mail server value that is neither a bare hostname nor a valid HTTPS URL.
	ErrInvalidDiscoverySeed = errors.New("invalid EWS discovery seed URL")
	// ErrAutodiscoverFailed reports that Autodiscover found no usable EWS endpoint.
	ErrAutodiscoverFailed = errors.New("the Exchange Autodiscover lookup found no usable EWS endpoint")
	// ErrAutodiscoverAuthRequired reports that Autodiscover requires credentials to respond.
	ErrAutodiscoverAuthRequired = errors.New("the Exchange Autodiscover service requires authentication")
	// ErrAccessTokenRejected reports an access token the service rejected.
	ErrAccessTokenRejected = errors.New("the access token was rejected")
	// ErrSignInExpired reports a saved sign-in that can no longer restore the account.
	ErrSignInExpired = errors.New("saved sign-in has expired")
	// ErrProfileUnavailable reports an incomplete account profile.
	ErrProfileUnavailable = errors.New("the account profile is incomplete")
	// ErrSignInFailed reports a sign-in failure without a more specific category.
	ErrSignInFailed = errors.New("sign-in failed")
	// ErrAccountAlreadyConnected reports a connection attempt while an account is active.
	ErrAccountAlreadyConnected = errors.New("an account is already connected")
	// ErrAccountNotConnected reports an operation that needs an active account.
	ErrAccountNotConnected = errors.New("no account is connected")
	// ErrSavedAccountIdentityUnavailable reports a saved credential without a verified identity.
	ErrSavedAccountIdentityUnavailable = errors.New("the saved sign-in identity is not verified")
	// ErrEwsSettingsUnavailable reports saved EWS settings that cannot be read or written.
	ErrEwsSettingsUnavailable = errors.New("the saved Exchange account settings are unavailable")
)

// Account cache removal errors. Removal also returns the shared
// appshared.ErrCache* categories and appshared.ErrOperationInProgress.
var (
	// ErrPendingMailSend reports an unresolved mail send that blocks removal.
	ErrPendingMailSend = errors.New("a mail send needs recovery before account removal")
	// ErrPendingCalendarEventCreation reports an unresolved event creation that blocks removal.
	ErrPendingCalendarEventCreation = errors.New("a calendar event creation needs recovery before account removal")
)
