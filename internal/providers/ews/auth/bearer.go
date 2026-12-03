package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// TokenSource supplies OAuth2 access tokens for one account.
type TokenSource interface {
	// Token returns the current, possibly cached, access token.
	Token(ctx context.Context) (string, error)
	// Refresh discards the cached token and obtains a new one.
	Refresh(ctx context.Context) (string, error)
}

// Bearer authenticates with an OAuth2 access token.
type Bearer struct {
	tokens TokenSource
}

var _ HeaderAuthenticator = (*Bearer)(nil)

// NewBearer builds a Bearer authenticator backed by tokens.
func NewBearer(tokens TokenSource) *Bearer {
	return &Bearer{tokens: tokens}
}

// Scheme implements [Authenticator].
func (*Bearer) Scheme() Scheme { return SchemeBearer }

// Authorize implements [HeaderAuthenticator].
func (b *Bearer) Authorize(ctx context.Context, req *http.Request) error {
	if req.URL.Scheme != "https" {
		return ErrInsecureTransport
	}
	token, err := b.tokens.Token(ctx)
	if err != nil {
		return fmt.Errorf("bearer token: %w", err)
	}
	if token == "" {
		return errors.New("bearer token: empty access token")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return nil
}

// Renew implements [HeaderAuthenticator]: it refreshes the token once unless
// the server reports a revoked grant.
func (b *Bearer) Renew(ctx context.Context, resp *http.Response) (bool, error) {
	if err := ParseDiagnostics(resp.Header).Err(); errors.Is(err, ErrGrantRevoked) || errors.Is(err, ErrPasswordExpired) {
		return false, err
	}
	if _, err := b.tokens.Refresh(ctx); err != nil {
		return false, fmt.Errorf("refresh bearer token: %w", err)
	}
	return true, nil
}
