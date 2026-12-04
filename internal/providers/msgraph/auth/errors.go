// Package auth implements Microsoft Entra OAuth 2.0 Authorization Code + PKCE (S256)
// over an IPv4 loopback listener, ADR 0041 versioned refresh-token credential binding
// in crypto.SecretStore, token redaction, and single-account token session management.
package auth

import "errors"

var (
	// ErrSignInFailed reports an authorization or token-exchange failure.
	ErrSignInFailed = errors.New("microsoft sign-in failed")
	// ErrAccessDenied reports that the user or tenant denied consent or authorization.
	ErrAccessDenied = errors.New("microsoft access denied")
	// ErrSignInExpired reports that Entra rejected the refresh token (invalid_grant).
	ErrSignInExpired = errors.New("microsoft sign-in expired")
	// ErrSignInRequired reports that no active account session or usable token is present.
	ErrSignInRequired = errors.New("microsoft sign-in required")
	// ErrAccessTokenRejected reports that Graph rejected the bearer token (HTTP 401).
	ErrAccessTokenRejected = errors.New("microsoft access token rejected")
	// ErrInvalidToken reports an empty or malformed OAuth token or PKCE value.
	ErrInvalidToken = errors.New("invalid OAuth token value")
	// ErrAccountMismatch reports a Graph account ID differing from the expected or active account.
	ErrAccountMismatch = errors.New("microsoft account identity mismatch")
	// ErrAccountAlreadyConnected reports a connect or restore attempt while an account is active.
	ErrAccountAlreadyConnected = errors.New("microsoft account is already connected")
	// ErrSavedAccountIdentityUnavailable reports an unverified saved credential blocking replacement or sign-out (ADR 0041).
	ErrSavedAccountIdentityUnavailable = errors.New("saved credential account identity is unverified")
	// ErrCredentialStoreUnavailable reports a credential store I/O or decoding failure.
	ErrCredentialStoreUnavailable = errors.New("credential store unavailable")
	// ErrServiceUnavailable reports a transient OAuth transport, listener, or browser failure.
	ErrServiceUnavailable = errors.New("microsoft authentication service unavailable")
)
