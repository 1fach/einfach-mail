package account

import "errors"

// Account providers also return the categories of the application shared
// package.
var (
	ErrSignInCancelled          = errors.New("sign-in was cancelled")
	ErrInvalidConnectionDetails = errors.New("the Exchange server details are invalid")
	ErrInvalidDiscoverySeed     = errors.New("invalid EWS discovery seed URL")
	ErrAutodiscoverFailed       = errors.New("the Exchange Autodiscover lookup found no usable EWS endpoint")
	ErrAutodiscoverAuthRequired = errors.New("the Exchange Autodiscover service requires authentication")
	ErrAccessTokenRejected      = errors.New("the access token was rejected")
	ErrSignInExpired            = errors.New("saved sign-in has expired")
	ErrProfileUnavailable       = errors.New("the account profile is incomplete")
	// ErrSignInFailed is for a sign-in failure with no more specific category.
	ErrSignInFailed                    = errors.New("sign-in failed")
	ErrAccountAlreadyConnected         = errors.New("an account is already connected")
	ErrAccountNotConnected             = errors.New("no account is connected")
	ErrSavedAccountIdentityUnavailable = errors.New("the saved sign-in identity is not verified")
	ErrEwsSettingsUnavailable          = errors.New("the saved Exchange account settings are unavailable")
)

// Account cache removal also returns the shared appshared.ErrCache* categories
// and appshared.ErrOperationInProgress.
var (
	ErrPendingMailSend              = errors.New("a mail send needs recovery before account removal")
	ErrPendingCalendarEventCreation = errors.New("a calendar event creation needs recovery before account removal")
)
