package auth

import (
	"context"
	"net/http"
	"sync"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/config"
)

// ProfileVerifier calls Graph /me using accessToken and returns the confirmed AccountID.
type ProfileVerifier func(ctx context.Context, accessToken *AccessToken) (shared.AccountID, error)

// RestoreResult holds the confirmed account ID and active access token produced by Restore.
type RestoreResult struct {
	AccountID   shared.AccountID
	AccessToken *AccessToken
}

type activeSession struct {
	accountID   shared.AccountID
	accessToken *AccessToken
}

// TokenSession manages the single active Microsoft 365 account session, ADR 0041 credential
// verification/rotation, proactive token refresh, and 401 vs 403 token invalidation.
type TokenSession struct {
	credentials *CredentialStore
	now         func() time.Time

	// opMu serializes account lifecycle mutations (restore, refresh, connect, sign-out).
	opMu sync.Mutex
	// stateMu protects active in-memory session pointers without blocking on network I/O.
	stateMu sync.Mutex
	active  *activeSession
}

// NewTokenSession creates a TokenSession backed by credentials.
func NewTokenSession(credentials *CredentialStore) (*TokenSession, error) {
	if credentials == nil {
		return nil, ErrCredentialStoreUnavailable
	}
	return &TokenSession{
		credentials: credentials,
		now:         func() time.Time { return time.Now().UTC() },
	}, nil
}

// WithClock overrides the clock used for access-token expiration checks (intended for tests).
func (s *TokenSession) WithClock(now func() time.Time) *TokenSession {
	if now != nil {
		s.now = now
	}
	return s
}

// ActiveAccountID returns the currently active account ID if a session is connected.
func (s *TokenSession) ActiveAccountID() (shared.AccountID, bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	if s.active == nil {
		return shared.AccountID{}, false
	}
	return s.active.accountID, true
}

// RestoreRequest holds the parameters required to restore a saved Microsoft 365 session.
type RestoreRequest struct {
	ClientID   shared.UUID
	Endpoints  config.Endpoints
	HTTPClient *http.Client
	Verify     ProfileVerifier
}

// EnsureTokenRequest holds the parameters required to return or refresh an active access token.
type EnsureTokenRequest struct {
	AccountID  shared.AccountID
	ClientID   shared.UUID
	Endpoints  config.Endpoints
	HTTPClient *http.Client
}

// Restore loads any saved refresh credential, rotates and persists it with pending identity
// before calling req.Verify (/me), checks expected identity match, and saves verified identity
// only after /me confirms match (ADR 0041).
func (s *TokenSession) Restore(ctx context.Context, req RestoreRequest) (RestoreResult, bool, error) {
	if req.Verify == nil {
		return RestoreResult{}, false, ErrServiceUnavailable
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	if _, connected := s.ActiveAccountID(); connected {
		return RestoreResult{}, false, ErrAccountAlreadyConnected
	}

	saved, exists, err := s.credentials.Load()
	if err != nil || !exists {
		return RestoreResult{}, false, err
	}

	expectedID, hasExpected := saved.ExpectedAccountID()
	expectedOpt := shared.None[shared.AccountID]()
	if hasExpected {
		expectedOpt = shared.Some(expectedID)
	}

	tokenResp, err := Refresh(ctx, RefreshRequest{
		ClientID:     req.ClientID,
		Endpoints:    req.Endpoints,
		HTTPClient:   req.HTTPClient,
		RefreshToken: saved.Token(),
		Now:          s.now,
	})
	if err != nil {
		return RestoreResult{}, false, err
	}

	replacementToken := saved.Token()
	if rotated, ok := tokenResp.RefreshToken.Get(); ok {
		replacementToken = rotated
	}

	// ADR 0041: Persist rotated refresh token with pending identity BEFORE calling /me so
	// both the rotated token and any prior expected account ID survive a crash or restart.
	pendingIdentity := UnverifiedIdentity(expectedOpt)
	if err := s.credentials.Save(pendingIdentity, replacementToken); err != nil {
		return RestoreResult{}, false, err
	}

	confirmedID, err := req.Verify(ctx, tokenResp.AccessToken)
	if err != nil {
		return RestoreResult{}, false, err
	}
	if hasExpected && confirmedID.Value() != expectedID.Value() {
		return RestoreResult{}, false, ErrAccountMismatch
	}

	if err := s.credentials.Save(VerifiedIdentity(confirmedID), replacementToken); err != nil {
		return RestoreResult{}, false, err
	}

	s.setActive(confirmedID, tokenResp.AccessToken)
	return RestoreResult{
		AccountID:   confirmedID,
		AccessToken: tokenResp.AccessToken,
	}, true, nil
}

// EnsureAccessToken returns a valid cached access token for req.AccountID, or refreshes it using
// the verified saved credential while preserving the verified identity on token rotation.
func (s *TokenSession) EnsureAccessToken(ctx context.Context, req EnsureTokenRequest) (*AccessToken, error) {
	if token, err := s.tryCachedToken(req.AccountID); err != nil || token != nil {
		return token, err
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	if token, err := s.tryCachedToken(req.AccountID); err != nil || token != nil {
		return token, err
	}

	saved, exists, err := s.credentials.Load()
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrSignInRequired
	}
	verifiedID, ok := saved.AccountID()
	if !ok || verifiedID.Value() != req.AccountID.Value() {
		return nil, ErrAccountMismatch
	}

	tokenResp, err := Refresh(ctx, RefreshRequest{
		ClientID:     req.ClientID,
		Endpoints:    req.Endpoints,
		HTTPClient:   req.HTTPClient,
		RefreshToken: saved.Token(),
		Now:          s.now,
	})
	if err != nil {
		return nil, err
	}

	replacementToken := saved.Token()
	if rotated, ok := tokenResp.RefreshToken.Get(); ok {
		replacementToken = rotated
	}
	if err := s.credentials.Save(VerifiedIdentity(req.AccountID), replacementToken); err != nil {
		return nil, err
	}

	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.active == nil {
		return nil, ErrSignInRequired
	}
	if s.active.accountID.Value() != req.AccountID.Value() {
		return nil, ErrAccountMismatch
	}
	s.active.accessToken = tokenResp.AccessToken
	return tokenResp.AccessToken, nil
}

func (s *TokenSession) tryCachedToken(accountID shared.AccountID) (*AccessToken, error) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	if s.active == nil {
		return nil, ErrSignInRequired
	}
	if s.active.accountID.Value() != accountID.Value() {
		return nil, ErrAccountMismatch
	}
	if s.active.accessToken != nil && !s.active.accessToken.IsExpired(s.now(), DefaultAccessTokenExpiryMargin) {
		return s.active.accessToken, nil
	}
	return nil, nil
}

// SavedVerifiedAccountID returns the Graph-verified saved account ID (never an unverified one)
// and verifies it matches any active session (ADR 0041).
func (s *TokenSession) SavedVerifiedAccountID() (shared.AccountID, bool, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	activeID, hasActive := s.ActiveAccountID()
	saved, exists, err := s.credentials.Load()
	if err != nil {
		return shared.AccountID{}, false, err
	}
	if !exists {
		return activeID, hasActive, nil
	}
	verifiedID, ok := saved.AccountID()
	if !ok {
		return shared.AccountID{}, false, nil
	}
	if hasActive && activeID.Value() != verifiedID.Value() {
		return shared.AccountID{}, false, ErrAccountMismatch
	}
	return verifiedID, true, nil
}

// CanReplaceSavedCredential checks whether a new sign-in may replace the saved credential.
// Per ADR 0041, an unverified saved credential blocks replacement sign-in until verified.
func (s *TokenSession) CanReplaceSavedCredential(candidate shared.Option[shared.AccountID]) error {
	saved, exists, err := s.credentials.Load()
	if err != nil || !exists {
		return err
	}
	savedID, ok := saved.AccountID()
	if !ok {
		return ErrSavedAccountIdentityUnavailable
	}
	if candidateID, hasCandidate := candidate.Get(); hasCandidate && candidateID.Value() != savedID.Value() {
		return ErrAccountMismatch
	}
	return nil
}

// CommitNewConnection persists a verified credential and activates a new session,
// enforcing single-account and ADR 0041 replacement guards.
func (s *TokenSession) CommitNewConnection(
	accountID shared.AccountID,
	accessToken *AccessToken,
	refreshToken RefreshToken,
) error {
	if accessToken == nil {
		return ErrInvalidToken
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	if _, connected := s.ActiveAccountID(); connected {
		return ErrAccountAlreadyConnected
	}
	if err := s.CanReplaceSavedCredential(shared.Some(accountID)); err != nil {
		return err
	}
	if err := s.credentials.Save(VerifiedIdentity(accountID), refreshToken); err != nil {
		return err
	}
	s.setActive(accountID, accessToken)
	return nil
}

// CommitReauthorization updates the active session and saved credential after same-account re-consent.
func (s *TokenSession) CommitReauthorization(
	expectedAccountID shared.AccountID,
	actualAccountID shared.AccountID,
	accessToken *AccessToken,
	refreshToken RefreshToken,
) error {
	if accessToken == nil {
		return ErrInvalidToken
	}
	if actualAccountID.Value() != expectedAccountID.Value() {
		return ErrAccountMismatch
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()

	if err := s.credentials.Save(VerifiedIdentity(actualAccountID), refreshToken); err != nil {
		return err
	}
	s.setActive(actualAccountID, accessToken)
	return nil
}

// SignOut requires any saved credential to have a verified identity matching the active session
// before deleting it and clearing the active session (ADR 0041).
func (s *TokenSession) SignOut() error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	saved, exists, err := s.credentials.Load()
	if err != nil {
		return err
	}
	activeID, hasActive := s.ActiveAccountID()
	if exists {
		verifiedID, ok := saved.AccountID()
		if !ok {
			return ErrSavedAccountIdentityUnavailable
		}
		if hasActive && activeID.Value() != verifiedID.Value() {
			return ErrAccountMismatch
		}
	}
	if err := s.credentials.Delete(); err != nil {
		return err
	}
	s.clearActive()
	return nil
}

// InvalidateAccessTokenIfCurrent clears the cached access token only when the active session
// still holds the exact rejected token instance for accountID.
func (s *TokenSession) InvalidateAccessTokenIfCurrent(accountID shared.AccountID, rejected *AccessToken) bool {
	if rejected == nil {
		return false
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	if s.active == nil || s.active.accountID.Value() != accountID.Value() {
		return false
	}
	if s.active.accessToken == rejected {
		s.active.accessToken = nil
		return true
	}
	return false
}

// HandleGraphAuthStatus applies Graph's separate 401 vs 403 token invalidation policy:
// HTTP 401 invalidates the current access token so the next call refreshes it, whereas
// HTTP 403 (AccessDenied / missing scope) leaves the valid access token intact.
func (s *TokenSession) HandleGraphAuthStatus(
	accountID shared.AccountID,
	used *AccessToken,
	statusCode int,
) bool {
	if statusCode != http.StatusUnauthorized {
		return false
	}
	return s.InvalidateAccessTokenIfCurrent(accountID, used)
}

func (s *TokenSession) setActive(accountID shared.AccountID, accessToken *AccessToken) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	s.active = &activeSession{
		accountID:   accountID,
		accessToken: accessToken,
	}
}

func (s *TokenSession) clearActive() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	s.active = nil
}
