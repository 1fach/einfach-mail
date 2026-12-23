package account

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	domainshared "einfach-mail/internal/domain/shared"
)

const maxEwsEndpointBytes = 2048

// maxEwsPasswordBytes matches the bound the provider enforces.
const maxEwsPasswordBytes = 4096

// EwsAuthScheme is the HTTP authentication an Exchange EWS account uses.
type EwsAuthScheme int

const (
	// EwsAuthAutomatic picks the strongest scheme the server offers in its
	// challenge: Negotiate, then NTLM, then Basic over TLS.
	EwsAuthAutomatic EwsAuthScheme = iota + 1
	// EwsAuthNTLM uses NTLMv2 with Extended Protection for Authentication.
	EwsAuthNTLM
	// EwsAuthNegotiate uses Kerberos or SPNEGO.
	EwsAuthNegotiate
	// EwsAuthBasic uses Basic authentication over TLS only.
	EwsAuthBasic
	EwsAuthBearer
)

func (s EwsAuthScheme) String() string {
	switch s {
	case EwsAuthAutomatic:
		return "Automatic"
	case EwsAuthNTLM:
		return "NTLM"
	case EwsAuthNegotiate:
		return "Negotiate"
	case EwsAuthBasic:
		return "Basic"
	case EwsAuthBearer:
		return "Bearer"
	default:
		return "EwsAuthScheme(invalid)"
	}
}

func (s EwsAuthScheme) Valid() bool { return s >= EwsAuthAutomatic && s <= EwsAuthBearer }

// ExchangeEwsAccountSettings never holds a password or token. Secrets live in
// the per-account credential store.
type ExchangeEwsAccountSettings struct {
	endpoint       string
	mailboxAddress string
	username       string
	authScheme     EwsAuthScheme
}

// NewExchangeEwsAccountSettings returns ErrInvalidConnectionDetails unless the
// endpoint is an absolute https URL of at most 2 KiB with no user information or
// fragment, and the mailbox address is non-empty without whitespace or control
// characters. The username has no control characters and may be empty only for
// bearer authentication. The EWS provider still validates the endpoint and
// identity against the server.
func NewExchangeEwsAccountSettings(
	endpoint string,
	mailboxAddress string,
	username string,
	authScheme EwsAuthScheme,
) (ExchangeEwsAccountSettings, error) {
	settings := ExchangeEwsAccountSettings{
		endpoint:       strings.TrimSpace(endpoint),
		mailboxAddress: strings.TrimSpace(mailboxAddress),
		username:       strings.TrimSpace(username),
		authScheme:     authScheme,
	}
	if !validEwsEndpoint(settings.endpoint) ||
		!validEwsIdentity(settings.mailboxAddress, settings.username, authScheme) {
		return ExchangeEwsAccountSettings{}, ErrInvalidConnectionDetails
	}
	return settings, nil
}

// ValidateExchangeEwsConnectIdentity applies the identity and password rules a
// connection enforces, without any network call.
func ValidateExchangeEwsConnectIdentity(
	mailboxAddress string,
	username string,
	password string,
	authScheme EwsAuthScheme,
) error {
	if !validEwsIdentity(strings.TrimSpace(mailboxAddress), strings.TrimSpace(username), authScheme) ||
		!validEwsPassword(password, authScheme) {
		return ErrInvalidConnectionDetails
	}
	return nil
}

// validEwsIdentity expects a trimmed mailbox address and username.
func validEwsIdentity(mailboxAddress, username string, authScheme EwsAuthScheme) bool {
	return authScheme.Valid() &&
		mailboxAddress != "" && !strings.ContainsFunc(mailboxAddress, unicode.IsSpace) &&
		!strings.ContainsFunc(mailboxAddress, unicode.IsControl) &&
		!strings.ContainsFunc(username, unicode.IsControl) &&
		(username != "" || authScheme == EwsAuthBearer)
}

func validEwsPassword(password string, authScheme EwsAuthScheme) bool {
	if authScheme == EwsAuthBearer {
		return true
	}
	return password != "" && len(password) <= maxEwsPasswordBytes
}

func validEwsEndpoint(endpoint string) bool {
	if len(endpoint) > maxEwsEndpointBytes {
		return false
	}
	parsed, err := url.Parse(endpoint)
	return err == nil &&
		strings.EqualFold(parsed.Scheme, "https") &&
		parsed.Hostname() != "" &&
		parsed.Port() != "0" &&
		parsed.User == nil &&
		parsed.Fragment == "" &&
		!strings.Contains(endpoint, "#")
}

func (s ExchangeEwsAccountSettings) Endpoint() string { return s.endpoint }

// MailboxAddress is the primary SMTP address of the mailbox.
func (s ExchangeEwsAccountSettings) MailboxAddress() string { return s.mailboxAddress }

// Username is DOMAIN\user, user@upn, or a bare user.
func (s ExchangeEwsAccountSettings) Username() string { return s.username }

func (s ExchangeEwsAccountSettings) AuthScheme() EwsAuthScheme { return s.authScheme }

func (s ExchangeEwsAccountSettings) String() string {
	return fmt.Sprintf(
		"ExchangeEwsAccountSettings{endpoint: %s, mailbox_address: %s, username: %s, auth_scheme: %v}",
		domainshared.Redacted,
		domainshared.Redacted,
		domainshared.Redacted,
		s.authScheme,
	)
}

func (s ExchangeEwsAccountSettings) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, s.String())
}

// ExchangeEwsAccountSettingsStore stores the non-secret EWS settings separately
// from the account's credentials. Implementations are safe for concurrent use
// and return ErrEwsSettingsUnavailable when storage fails.
type ExchangeEwsAccountSettingsStore interface {
	LoadEwsSettings(ctx context.Context) (ExchangeEwsAccountSettings, bool, error)
	SaveEwsSettings(ctx context.Context, settings ExchangeEwsAccountSettings) error
	// DeleteEwsSettings succeeds when there are no saved settings.
	DeleteEwsSettings(ctx context.Context) error
}
