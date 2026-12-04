package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
)

const (
	// DefaultAccessTokenLifetime is used when an OAuth token response omits expires_in.
	DefaultAccessTokenLifetime = time.Hour
	// DefaultAccessTokenExpiryMargin refreshes tokens proactively before expiry.
	DefaultAccessTokenExpiryMargin = 5 * time.Minute

	pkceEntropyBytes = 32
)

// AccessToken holds a short-lived OAuth 2.0 bearer access token.
// All fmt formatting verbs print "<redacted>" so the raw secret never leaks into logs or errors.
type AccessToken struct {
	value      string
	obtainedAt time.Time
	expiresIn  time.Duration
}

// NewAccessToken validates raw and binds it to its acquisition timestamp and lifetime.
func NewAccessToken(raw string, obtainedAt time.Time, expiresIn time.Duration) (*AccessToken, error) {
	if !isValidHeaderToken(raw) {
		return nil, ErrInvalidToken
	}
	if obtainedAt.IsZero() {
		obtainedAt = time.Now().UTC()
	} else {
		obtainedAt = obtainedAt.UTC()
	}
	if expiresIn <= 0 {
		expiresIn = DefaultAccessTokenLifetime
	}
	return &AccessToken{
		value:      raw,
		obtainedAt: obtainedAt,
		expiresIn:  expiresIn,
	}, nil
}

// AuthorizationHeader returns the HTTP Authorization header value ("Bearer <token>").
func (t *AccessToken) AuthorizationHeader() (string, error) {
	if t == nil || !isValidHeaderToken(t.value) {
		return "", ErrInvalidToken
	}
	return "Bearer " + t.value, nil
}

// ExpiresAt returns the UTC instant when this access token expires.
func (t *AccessToken) ExpiresAt() time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.obtainedAt.Add(t.expiresIn)
}

// IsExpired reports whether the token is expired or within margin of expiry at now.
func (t *AccessToken) IsExpired(now time.Time, margin time.Duration) bool {
	if t == nil || t.value == "" {
		return true
	}
	return !now.UTC().Add(margin).Before(t.ExpiresAt())
}

// Format prints "<redacted>" for every fmt verb (%v, %+v, %#v, %s, %q, %x, ...).
func (t AccessToken) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, shared.Redacted)
}

// String prevents accidental token disclosure.
func (AccessToken) String() string {
	return shared.Redacted
}

// GoString prevents accidental token disclosure via %#v.
func (AccessToken) GoString() string {
	return shared.Redacted
}

// RefreshToken holds a long-lived OAuth 2.0 refresh token kept inside the Graph auth boundary.
// All fmt formatting verbs print "<redacted>".
type RefreshToken struct {
	value string
}

// NewRefreshToken validates a non-empty control-free refresh token.
func NewRefreshToken(raw string) (RefreshToken, error) {
	if !isValidSecretValue(raw) {
		return RefreshToken{}, ErrInvalidToken
	}
	return RefreshToken{value: raw}, nil
}

// Equal compares two refresh tokens in constant time.
func (t RefreshToken) Equal(other RefreshToken) bool {
	return subtle.ConstantTimeCompare([]byte(t.value), []byte(other.value)) == 1
}

// Format prints "<redacted>" for every fmt verb.
func (t RefreshToken) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, shared.Redacted)
}

// String prevents accidental refresh-token disclosure.
func (RefreshToken) String() string {
	return shared.Redacted
}

// GoString prevents accidental refresh-token disclosure via %#v.
func (RefreshToken) GoString() string {
	return shared.Redacted
}

// TokenResponse holds the validated tokens returned by an authorization or refresh exchange.
// All fmt formatting verbs redact the contained tokens.
type TokenResponse struct {
	AccessToken  *AccessToken
	RefreshToken shared.Option[RefreshToken]
	Scope        string
	TokenType    string
}

// Format prints a redacted summary for every fmt verb.
func (r TokenResponse) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "TokenResponse(<redacted>)")
}

// String prevents accidental disclosure of token-response secrets.
func (TokenResponse) String() string {
	return "TokenResponse(<redacted>)"
}

// GoString prevents accidental disclosure via %#v.
func (TokenResponse) GoString() string {
	return "TokenResponse(<redacted>)"
}

// PKCEChallenge holds an RFC 7636 S256 code verifier and its derived challenge.
// The verifier is redacted across all fmt formatting verbs.
type PKCEChallenge struct {
	verifier  string
	challenge string
}

// NewPKCEChallenge generates a cryptographically random 32-byte PKCE verifier and S256 challenge.
func NewPKCEChallenge() (PKCEChallenge, error) {
	verifier, err := randomURLToken(pkceEntropyBytes)
	if err != nil {
		return PKCEChallenge{}, fmt.Errorf("generate PKCE verifier: %w", err)
	}
	return PKCEChallenge{
		verifier:  verifier,
		challenge: computeS256Challenge(verifier),
	}, nil
}

// Challenge returns the base64url-encoded SHA-256 code challenge sent to /authorize.
func (p PKCEChallenge) Challenge() string {
	return p.challenge
}

// Method returns the RFC 7636 code challenge method ("S256").
func (PKCEChallenge) Method() string {
	return "S256"
}

// Verify checks whether candidateVerifier produces this challenge using constant-time comparison.
func (p PKCEChallenge) Verify(candidateVerifier string) bool {
	if candidateVerifier == "" || p.challenge == "" {
		return false
	}
	derived := computeS256Challenge(candidateVerifier)
	return subtle.ConstantTimeCompare([]byte(derived), []byte(p.challenge)) == 1
}

// Format prints "<redacted>" so the PKCE code verifier never leaks into logs.
func (p PKCEChallenge) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "PKCEChallenge(<redacted>)")
}

// String prevents accidental verifier disclosure.
func (PKCEChallenge) String() string {
	return "PKCEChallenge(<redacted>)"
}

// GoString prevents accidental verifier disclosure via %#v.
func (PKCEChallenge) GoString() string {
	return "PKCEChallenge(<redacted>)"
}

func computeS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomURLToken(byteCount int) (string, error) {
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func isValidSecretValue(raw string) bool {
	if raw == "" {
		return false
	}
	for i := range len(raw) {
		b := raw[i]
		if b < 0x20 || b == 0x7f {
			return false
		}
	}
	return true
}

func isValidHeaderToken(raw string) bool {
	if !isValidSecretValue(raw) {
		return false
	}
	return strings.TrimSpace(raw) == raw && !strings.ContainsAny(raw, " \t")
}
