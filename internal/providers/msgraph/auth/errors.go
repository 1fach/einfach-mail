// Package auth implements Microsoft Entra OAuth 2.0 Authorization Code with
// PKCE (S256) over an IPv4 loopback listener, stores the refresh credential, and
// manages the single account's tokens.
package auth

import "errors"

var (
	ErrSignInFailed = errors.New("microsoft sign-in failed")
	// ErrAccessDenied reports that the user or tenant denied consent or authorization.
	ErrAccessDenied = errors.New("microsoft access denied")
	// ErrSignInExpired reports that Entra rejected the refresh token (invalid_grant).
	ErrSignInExpired  = errors.New("microsoft sign-in expired")
	ErrSignInRequired = errors.New("microsoft sign-in required")
	// ErrAccessTokenRejected reports that Graph rejected the bearer token (HTTP 401).
	ErrAccessTokenRejected     = errors.New("microsoft access token rejected")
	ErrInvalidToken            = errors.New("invalid OAuth token value")
	ErrAccountMismatch         = errors.New("microsoft account identity mismatch")
	ErrAccountAlreadyConnected = errors.New("microsoft account is already connected")
	// ErrSavedAccountIdentityUnavailable reports an unverified saved credential blocking replacement or sign-out.
	ErrSavedAccountIdentityUnavailable = errors.New("saved credential account identity is unverified")
	ErrCredentialStoreUnavailable      = errors.New("credential store unavailable")
	// ErrServiceUnavailable reports a transient OAuth transport, listener, or browser failure.
	ErrServiceUnavailable = errors.New("microsoft authentication service unavailable")
)
