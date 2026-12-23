package account

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

type ProviderKind int

const (
	ProviderMicrosoftGraph ProviderKind = iota + 1
	ProviderExchangeEws
)

func (k ProviderKind) String() string {
	switch k {
	case ProviderMicrosoftGraph:
		return "MicrosoftGraph"
	case ProviderExchangeEws:
		return "ExchangeEws"
	default:
		return "ProviderKind(invalid)"
	}
}

type ConnectedAccount struct {
	Profile      domainaccount.Profile
	ProviderKind ProviderKind
}

type ConnectionRequest struct {
	kind ProviderKind
	ews  ExchangeEwsConnectionInput
}

// Microsoft365ConnectionRequest uses delegated Microsoft Graph access.
func Microsoft365ConnectionRequest() ConnectionRequest {
	return ConnectionRequest{kind: ProviderMicrosoftGraph}
}

func ExchangeEwsConnectionRequest(input ExchangeEwsConnectionInput) ConnectionRequest {
	return ConnectionRequest{kind: ProviderExchangeEws, ews: input}
}

func (r ConnectionRequest) Kind() ProviderKind { return r.kind }

func (r ConnectionRequest) ExchangeEws() (ExchangeEwsConnectionInput, bool) {
	return r.ews, r.kind == ProviderExchangeEws
}

func (r ConnectionRequest) Format(state fmt.State, _ rune) {
	if r.kind == ProviderExchangeEws {
		domainshared.WriteFormatted(state, "ExchangeEws(<redacted>)")
		return
	}
	domainshared.WriteFormatted(state, r.kind.String())
}

// ExchangeEwsConnectionInput carries the password that the EWS provider
// authenticates with and stores in the credential store.
type ExchangeEwsConnectionInput struct {
	settings ExchangeEwsAccountSettings
	password string
}

// NewExchangeEwsConnectionInput accepts an empty password only for bearer
// authentication.
func NewExchangeEwsConnectionInput(
	settings ExchangeEwsAccountSettings,
	password string,
) (ExchangeEwsConnectionInput, error) {
	if !validEwsPassword(password, settings.AuthScheme()) {
		return ExchangeEwsConnectionInput{}, ErrInvalidConnectionDetails
	}
	return ExchangeEwsConnectionInput{settings: settings, password: password}, nil
}

// Settings are the non-secret settings to save after a successful connection.
func (i ExchangeEwsConnectionInput) Settings() ExchangeEwsAccountSettings { return i.settings }

// ExposePassword is for authentication and credential storage only.
func (i ExchangeEwsConnectionInput) ExposePassword() string { return i.password }

func (i ExchangeEwsConnectionInput) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "ExchangeEwsConnectionInput(<redacted>)")
}

// ExchangeEwsDiscoveryCredentials are optional credentials used only when an
// HTTPS Autodiscover server responds with an HTTP 401 challenge.
type ExchangeEwsDiscoveryCredentials struct {
	username   string
	password   string
	authScheme EwsAuthScheme
}

func NewExchangeEwsDiscoveryCredentials(
	username string,
	password string,
	authScheme EwsAuthScheme,
) (ExchangeEwsDiscoveryCredentials, error) {
	trimmed := strings.TrimSpace(username)
	if !authScheme.Valid() ||
		strings.ContainsFunc(trimmed, unicode.IsControl) ||
		(authScheme != EwsAuthBearer && (trimmed == "" || password == "")) {
		return ExchangeEwsDiscoveryCredentials{}, ErrInvalidConnectionDetails
	}
	return ExchangeEwsDiscoveryCredentials{
		username:   trimmed,
		password:   password,
		authScheme: authScheme,
	}, nil
}

func (c ExchangeEwsDiscoveryCredentials) Username() string { return c.username }

// ExposePassword is for challenge-response authentication only.
func (c ExchangeEwsDiscoveryCredentials) ExposePassword() string { return c.password }

func (c ExchangeEwsDiscoveryCredentials) AuthScheme() EwsAuthScheme { return c.authScheme }

func (c ExchangeEwsDiscoveryCredentials) Present() bool { return c.authScheme.Valid() }

func (c ExchangeEwsDiscoveryCredentials) String() string {
	return fmt.Sprintf("ExchangeEwsDiscoveryCredentials{auth_scheme: %v}", c.authScheme)
}

func (c ExchangeEwsDiscoveryCredentials) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, c.String())
}

// ExchangeEwsDiscoveryConfirmation is a pending Autodiscover destination that
// needs the user's approval before the mailbox address is sent to it.
type ExchangeEwsDiscoveryConfirmation struct {
	challenge        uint64
	mailboxAddress   string
	destination      string
	sendsCredentials bool
}

func NewExchangeEwsDiscoveryConfirmation(
	challenge uint64,
	mailboxAddress string,
	destination string,
) ExchangeEwsDiscoveryConfirmation {
	return ExchangeEwsDiscoveryConfirmation{
		challenge:      challenge,
		mailboxAddress: mailboxAddress,
		destination:    destination,
	}
}

func (c ExchangeEwsDiscoveryConfirmation) WithSendsCredentials(sends bool) ExchangeEwsDiscoveryConfirmation {
	c.sendsCredentials = sends
	return c
}

func (c ExchangeEwsDiscoveryConfirmation) Challenge() uint64 { return c.challenge }

func (c ExchangeEwsDiscoveryConfirmation) MailboxAddress() string { return c.mailboxAddress }

// Destination is the HTTPS URL that would receive the address.
func (c ExchangeEwsDiscoveryConfirmation) Destination() string { return c.destination }

// SendsCredentials reports whether discovery may send its credentials if the
// destination responds with HTTP 401.
func (c ExchangeEwsDiscoveryConfirmation) SendsCredentials() bool { return c.sendsCredentials }

func (c ExchangeEwsDiscoveryConfirmation) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "ExchangeEwsDiscoveryConfirmation(<redacted>)")
}

type DiscoveryAction int

const (
	// DiscoveryStart starts unauthenticated endpoint discovery for a mailbox address.
	DiscoveryStart DiscoveryAction = iota + 1
	DiscoveryContinue
	// DiscoveryCancel cancels the pending destination without contacting its host.
	DiscoveryCancel
)

type ExchangeEwsDiscoveryRequest struct {
	action         DiscoveryAction
	mailboxAddress string
	seedURL        string
	credentials    ExchangeEwsDiscoveryCredentials
	hasCredentials bool
	confirmation   ExchangeEwsDiscoveryConfirmation
}

func StartEwsDiscovery(mailboxAddress string) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryStart, mailboxAddress: mailboxAddress}
}

// StartEwsDiscoveryWithCredentials sends the credentials only after an HTTPS
// 401 challenge.
func StartEwsDiscoveryWithCredentials(
	mailboxAddress string,
	creds ExchangeEwsDiscoveryCredentials,
) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{
		action:         DiscoveryStart,
		mailboxAddress: mailboxAddress,
		credentials:    creds,
		hasCredentials: creds.Present(),
	}
}

// WithSeedURL makes discovery try seedURL, an HTTPS Exchange homepage or
// Autodiscover URL, before the mailbox-domain candidates. The provider reports
// [ErrInvalidDiscoverySeed] when it is unusable.
func (r ExchangeEwsDiscoveryRequest) WithSeedURL(seedURL string) ExchangeEwsDiscoveryRequest {
	r.seedURL = seedURL
	return r
}

// ContinueEwsDiscovery continues after the user approved confirmation.
func ContinueEwsDiscovery(confirmation ExchangeEwsDiscoveryConfirmation) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryContinue, confirmation: confirmation}
}

func CancelEwsDiscovery(confirmation ExchangeEwsDiscoveryConfirmation) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryCancel, confirmation: confirmation}
}

func (r ExchangeEwsDiscoveryRequest) Action() DiscoveryAction { return r.action }

// MailboxAddress returns the address of a DiscoveryStart request.
func (r ExchangeEwsDiscoveryRequest) MailboxAddress() string { return r.mailboxAddress }

func (r ExchangeEwsDiscoveryRequest) SeedURL() string { return r.seedURL }

func (r ExchangeEwsDiscoveryRequest) Credentials() (ExchangeEwsDiscoveryCredentials, bool) {
	return r.credentials, r.hasCredentials
}

// Confirmation returns the confirmation a DiscoveryContinue or DiscoveryCancel request answers.
func (r ExchangeEwsDiscoveryRequest) Confirmation() ExchangeEwsDiscoveryConfirmation {
	return r.confirmation
}

func (r ExchangeEwsDiscoveryRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("ExchangeEwsDiscoveryRequest{action: %d}", r.action))
}

type DiscoveryResultKind int

const (
	// DiscoveryEndpoint means discovery found a validated EWS HTTPS endpoint.
	DiscoveryEndpoint DiscoveryResultKind = iota + 1
	// DiscoveryConfirmationRequired means discovery paused before sending the
	// mailbox address to a destination that needs approval.
	DiscoveryConfirmationRequired
	DiscoveryCancelled
)

type ExchangeEwsDiscoveryResult struct {
	Kind DiscoveryResultKind
	// Endpoint is the discovered endpoint of a DiscoveryEndpoint result.
	Endpoint string
	// Confirmation is the pending destination of a DiscoveryConfirmationRequired result.
	Confirmation ExchangeEwsDiscoveryConfirmation
}

func (r ExchangeEwsDiscoveryResult) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("ExchangeEwsDiscoveryResult{kind: %d}", r.Kind))
}

type PermissionRequest int

const (
	PermissionCurrent PermissionRequest = iota + 1
	PermissionSendMail
	PermissionMailReadWrite
	PermissionCalendarReadWrite
)

// AccountProvider implementations are safe for concurrent use.
type AccountProvider interface {
	RestoreAccount(ctx context.Context) (ConnectedAccount, bool, error)
	// SavedCredentialAccountID returns a verified account ID that can identify the
	// cache to remove. found is false when an unverified saved credential, or no
	// credential and no session, prevents safe removal. Different saved and active
	// identities are appshared.ErrAccountMismatch.
	SavedCredentialAccountID(ctx context.Context) (id domainshared.AccountID, found bool, err error)
	// ConnectAccount calls cancellation.BeginCredentialCommit immediately before
	// storing a credential and returns ErrSignInCancelled when cancellation wins. A
	// provider that does not support request returns
	// appshared.ErrUnsupportedOperation.
	ConnectAccount(
		ctx context.Context,
		request ConnectionRequest,
		cancellation *OperationCancellation,
	) (ConnectedAccount, error)
	// DiscoverExchangeEwsEndpoint pauses before sending the address, or optional
	// challenge-gated credentials, to a destination outside the mailbox domain that
	// needs approval.
	DiscoverExchangeEwsEndpoint(
		ctx context.Context,
		request ExchangeEwsDiscoveryRequest,
	) (ExchangeEwsDiscoveryResult, error)
	// ReauthorizeAccount keeps the existing credential when authorization is
	// cancelled, denied, or returns another account. It calls
	// cancellation.BeginCredentialCommit immediately before storing a replacement
	// credential.
	ReauthorizeAccount(
		ctx context.Context,
		expected domainshared.AccountID,
		request PermissionRequest,
		cancellation *OperationCancellation,
	) (ConnectedAccount, error)
	SignOut(ctx context.Context) error
}
