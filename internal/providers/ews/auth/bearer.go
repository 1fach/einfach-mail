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

type Bearer struct {
	tokens TokenSource
}

var _ HeaderAuthenticator = (*Bearer)(nil)

func NewBearer(tokens TokenSource) *Bearer {
	return &Bearer{tokens: tokens}
}

func (*Bearer) Scheme() Scheme { return SchemeBearer }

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

// Renew refreshes the token once, unless the server reports a revoked grant or an expired password.
func (b *Bearer) Renew(ctx context.Context, resp *http.Response) (bool, error) {
	if err := ParseDiagnostics(resp.Header).Err(); errors.Is(err, ErrGrantRevoked) || errors.Is(err, ErrPasswordExpired) {
		return false, err
	}
	if _, err := b.tokens.Refresh(ctx); err != nil {
		return false, fmt.Errorf("refresh bearer token: %w", err)
	}
	return true, nil
}
