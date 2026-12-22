package account

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	domainshared "einfach-mail/internal/domain/shared"
)

// maxEwsEndpointBytes bounds a configured EWS endpoint URL.
const maxEwsEndpointBytes = 2048

// maxEwsPasswordBytes bounds an EWS password. The provider enforces the same bound.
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
	// EwsAuthBearer uses an OAuth 2.0 bearer token.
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

// Valid reports whether s is one of the defined schemes.
func (s EwsAuthScheme) Valid() bool { return s >= EwsAuthAutomatic && s <= EwsAuthBearer }

// ExchangeEwsAccountSettings is the non-secret connection settings of an
// Exchange EWS account. It never holds a password or token; secrets live in
// the per-account credential store. Format redacts every value but the scheme.
type ExchangeEwsAccountSettings struct {
	endpoint       string
	mailboxAddress string
	username       string
	authScheme     EwsAuthScheme
}

// NewExchangeEwsAccountSettings validates EWS connection settings.
//
// The endpoint must be an absolute https URL with a host and no user
// information or fragment, of at most 2 KiB. The mailbox address must be
// non-empty without spaces or control characters. The username, which may
// be empty only for bearer authentication, must not contain control
// characters. It returns ErrInvalidConnectionDetails otherwise. The EWS
// provider still validates the endpoint and identity against the server.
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

// ValidateExchangeEwsConnectIdentity applies, without any network call, the
// identity rules a connection enforces: a valid scheme, a mailbox address
// without spaces, a username without control characters (empty only for
// bearer authentication), and, for every other scheme, a password of
// 1..=4096 bytes. It returns ErrInvalidConnectionDetails otherwise.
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

// validEwsIdentity checks an already trimmed mailbox address and username.
func validEwsIdentity(mailboxAddress, username string, authScheme EwsAuthScheme) bool {
	return authScheme.Valid() &&
		mailboxAddress != "" && !strings.ContainsFunc(mailboxAddress, unicode.IsSpace) &&
		!strings.ContainsFunc(username, unicode.IsControl) &&
		(username != "" || authScheme == EwsAuthBearer)
}

// validEwsPassword reports whether password suits authScheme: bearer
// authentication takes none, every other scheme needs one of bounded size.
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

// Endpoint returns the EWS HTTPS endpoint.
func (s ExchangeEwsAccountSettings) Endpoint() string { return s.endpoint }

// MailboxAddress returns the primary SMTP address of the mailbox.
func (s ExchangeEwsAccountSettings) MailboxAddress() string { return s.mailboxAddress }

// Username returns the sign-in identity: DOMAIN\user, user@upn, or a bare user.
func (s ExchangeEwsAccountSettings) Username() string { return s.username }

// AuthScheme returns the configured authentication scheme.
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

// Format prints the redacted form for every verb.
func (s ExchangeEwsAccountSettings) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, s.String())
}

// ExchangeEwsAccountSettingsStore stores the non-secret EWS settings
// separately from the account's credentials. Implementations are safe for
// concurrent use and return ErrEwsSettingsUnavailable when storage fails.
type ExchangeEwsAccountSettingsStore interface {
	// LoadEwsSettings returns the saved settings, if an EWS account is saved.
	LoadEwsSettings(ctx context.Context) (ExchangeEwsAccountSettings, bool, error)
	// SaveEwsSettings saves validated settings. It never stores a secret.
	SaveEwsSettings(ctx context.Context, settings ExchangeEwsAccountSettings) error
	// DeleteEwsSettings removes the saved settings; removing absent settings succeeds.
	DeleteEwsSettings(ctx context.Context) error
}
