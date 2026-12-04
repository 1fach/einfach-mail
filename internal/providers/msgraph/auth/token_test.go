package auth_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
	"einfach-mail/internal/providers/msgraph/auth"
)

func TestTokens_RedactedInAllFmtVerbs(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)
	accessSecret := "synthetic-access-secret-value"
	refreshSecret := "synthetic-refresh-secret-value"

	access, err := auth.NewAccessToken(accessSecret, now, time.Hour)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	refresh, err := auth.NewRefreshToken(refreshSecret)
	if err != nil {
		t.Fatalf("NewRefreshToken: %v", err)
	}
	resp := auth.TokenResponse{
		AccessToken:  access,
		RefreshToken: shared.Some(refresh),
		Scope:        "User.Read",
		TokenType:    "Bearer",
	}
	pkce, err := auth.NewPKCEChallenge()
	if err != nil {
		t.Fatalf("NewPKCEChallenge: %v", err)
	}

	redacttest.AssertHides(t, access, accessSecret)
	redacttest.AssertHides(t, *access, accessSecret)
	redacttest.AssertHides(t, refresh, refreshSecret)
	redacttest.AssertHides(t, resp, accessSecret, refreshSecret)
	redacttest.AssertHides(t, pkce, pkce.Challenge())
}

func TestAccessToken_ValidationAndExpiry(t *testing.T) {
	t.Parallel()

	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)
	tok, err := auth.NewAccessToken("synthetic-token", now, time.Hour)
	if err != nil {
		t.Fatalf("NewAccessToken: %v", err)
	}
	hdr, err := tok.AuthorizationHeader()
	if err != nil {
		t.Fatalf("AuthorizationHeader: %v", err)
	}
	if hdr != "Bearer synthetic-token" {
		t.Fatalf("AuthorizationHeader = %q, want %q", hdr, "Bearer synthetic-token")
	}

	if tok.IsExpired(now.Add(54*time.Minute), 5*time.Minute) {
		t.Fatalf("token should still be fresh before expiry margin")
	}
	if !tok.IsExpired(now.Add(55*time.Minute), 5*time.Minute) {
		t.Fatalf("token should be expired at expiry margin boundary")
	}

	for _, bad := range []string{"", "has space", "line\nbreak", "cr\rreturn", "\x00null"} {
		if _, err := auth.NewAccessToken(bad, now, time.Hour); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("NewAccessToken(%q) err = %v, want ErrInvalidToken", bad, err)
		}
	}
}

func TestPKCEChallenge_S256(t *testing.T) {
	t.Parallel()

	pkce, err := auth.NewPKCEChallenge()
	if err != nil {
		t.Fatalf("NewPKCEChallenge: %v", err)
	}
	if pkce.Method() != "S256" {
		t.Fatalf("Method() = %q, want S256", pkce.Method())
	}
	if pkce.Challenge() == "" {
		t.Fatalf("Challenge() must not be empty")
	}
	if pkce.Verify("wrong-verifier") {
		t.Fatalf("Verify accepted wrong verifier")
	}
}
