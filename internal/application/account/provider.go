package account

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
)

// ProviderKind is the provider that established a connected account.
type ProviderKind int

const (
	// ProviderMicrosoftGraph is Microsoft 365 through Microsoft Graph.
	ProviderMicrosoftGraph ProviderKind = iota + 1
	// ProviderExchangeEws is Exchange Server through Exchange Web Services.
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

// ConnectedAccount is a provider-independent profile and the provider that
// established it.
type ConnectedAccount struct {
	Profile      domainaccount.Profile
	ProviderKind ProviderKind
}

// ConnectionRequest selects the provider and sign-in details of a new account.
// Format redacts the EWS details.
type ConnectionRequest struct {
	kind ProviderKind
	ews  ExchangeEwsConnectionInput
}

// Microsoft365ConnectionRequest connects a Microsoft 365 account through
// delegated Microsoft Graph access.
func Microsoft365ConnectionRequest() ConnectionRequest {
	return ConnectionRequest{kind: ProviderMicrosoftGraph}
}

// ExchangeEwsConnectionRequest connects an Exchange Server account through EWS.
func ExchangeEwsConnectionRequest(input ExchangeEwsConnectionInput) ConnectionRequest {
	return ConnectionRequest{kind: ProviderExchangeEws, ews: input}
}

// Kind returns the provider the request selects.
func (r ConnectionRequest) Kind() ProviderKind { return r.kind }

// ExchangeEws returns the EWS details of an Exchange request.
func (r ConnectionRequest) ExchangeEws() (ExchangeEwsConnectionInput, bool) {
	return r.ews, r.kind == ProviderExchangeEws
}

// Format prints the redacted form for every verb.
func (r ConnectionRequest) Format(state fmt.State, _ rune) {
	if r.kind == ProviderExchangeEws {
		domainshared.WriteFormatted(state, "ExchangeEws(<redacted>)")
		return
	}
	domainshared.WriteFormatted(state, r.kind.String())
}

// ExchangeEwsConnectionInput is validated EWS settings plus the password the
// EWS provider uses to authenticate and stores in the credential store.
// Format redacts every value.
type ExchangeEwsConnectionInput struct {
	settings ExchangeEwsAccountSettings
	password string
}

// NewExchangeEwsConnectionInput pairs validated settings with a password.
// The password may be empty only for bearer authentication.
func NewExchangeEwsConnectionInput(
	settings ExchangeEwsAccountSettings,
	password string,
) (ExchangeEwsConnectionInput, error) {
	if password == "" && settings.AuthScheme() != EwsAuthBearer {
		return ExchangeEwsConnectionInput{}, ErrInvalidConnectionDetails
	}
	return ExchangeEwsConnectionInput{settings: settings, password: password}, nil
}

// Settings returns the non-secret settings to save after a successful connection.
func (i ExchangeEwsConnectionInput) Settings() ExchangeEwsAccountSettings { return i.settings }

// ExposePassword returns the password for authentication and credential storage only.
func (i ExchangeEwsConnectionInput) ExposePassword() string { return i.password }

// Format prints the redacted form for every verb.
func (i ExchangeEwsConnectionInput) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "ExchangeEwsConnectionInput(<redacted>)")
}

// ExchangeEwsDiscoveryCredentials holds optional credentials used only when an
// HTTPS Autodiscover server responds with an HTTP 401 authentication challenge.
// Format redacts every value except the scheme.
type ExchangeEwsDiscoveryCredentials struct {
	username   string
	password   string
	authScheme EwsAuthScheme
}

// NewExchangeEwsDiscoveryCredentials validates credentials for challenge-first
// Autodiscover. Username is trimmed; non-Bearer schemes require both a non-empty
// username and password.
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

// Username returns the sign-in identity for Autodiscover authentication.
func (c ExchangeEwsDiscoveryCredentials) Username() string { return c.username }

// ExposePassword returns the password for challenge-response authentication only.
func (c ExchangeEwsDiscoveryCredentials) ExposePassword() string { return c.password }

// AuthScheme returns the configured authentication scheme.
func (c ExchangeEwsDiscoveryCredentials) AuthScheme() EwsAuthScheme { return c.authScheme }

// Present reports whether c holds validated discovery credentials.
func (c ExchangeEwsDiscoveryCredentials) Present() bool { return c.authScheme.Valid() }

func (c ExchangeEwsDiscoveryCredentials) String() string {
	return fmt.Sprintf("ExchangeEwsDiscoveryCredentials{auth_scheme: %v}", c.authScheme)
}

// Format prints the redacted form for every verb.
func (c ExchangeEwsDiscoveryCredentials) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, c.String())
}

// ExchangeEwsDiscoveryConfirmation is a pending Autodiscover destination
// that needs the user's approval before the mailbox address is sent to it.
// Format redacts every value.
type ExchangeEwsDiscoveryConfirmation struct {
	challenge        uint64
	mailboxAddress   string
	destination      string
	sendsCredentials bool
}

// NewExchangeEwsDiscoveryConfirmation returns a confirmation request issued by a provider.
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

// WithSendsCredentials returns a copy marking whether continuing may send
// challenge-gated credentials after the destination receives an HTTP 401.
func (c ExchangeEwsDiscoveryConfirmation) WithSendsCredentials(sends bool) ExchangeEwsDiscoveryConfirmation {
	c.sendsCredentials = sends
	return c
}

// Challenge returns the provider-issued challenge identifier.
func (c ExchangeEwsDiscoveryConfirmation) Challenge() uint64 { return c.challenge }

// MailboxAddress returns the address that would be sent after confirmation.
func (c ExchangeEwsDiscoveryConfirmation) MailboxAddress() string { return c.mailboxAddress }

// Destination returns the HTTPS URL that would receive the address.
func (c ExchangeEwsDiscoveryConfirmation) Destination() string { return c.destination }

// SendsCredentials reports whether discovery has credentials that may be sent
// if the destination responds with HTTP 401.
func (c ExchangeEwsDiscoveryConfirmation) SendsCredentials() bool { return c.sendsCredentials }

// Format prints the redacted form for every verb.
func (c ExchangeEwsDiscoveryConfirmation) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, "ExchangeEwsDiscoveryConfirmation(<redacted>)")
}

// DiscoveryAction is what an Autodiscover request asks the provider to do.
type DiscoveryAction int

const (
	// DiscoveryStart starts unauthenticated endpoint discovery for a mailbox address.
	DiscoveryStart DiscoveryAction = iota + 1
	// DiscoveryContinue continues after the user approved the pending destination.
	DiscoveryContinue
	// DiscoveryCancel cancels the pending destination without contacting its host.
	DiscoveryCancel
)

// ExchangeEwsDiscoveryRequest starts Autodiscover or answers a pending
// confirmation. Format redacts its values.
type ExchangeEwsDiscoveryRequest struct {
	action         DiscoveryAction
	mailboxAddress string
	seedURL        string
	credentials    ExchangeEwsDiscoveryCredentials
	hasCredentials bool
	confirmation   ExchangeEwsDiscoveryConfirmation
}

// StartEwsDiscovery starts anonymous endpoint discovery for mailboxAddress.
func StartEwsDiscovery(mailboxAddress string) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryStart, mailboxAddress: mailboxAddress}
}

// StartEwsDiscoveryWithCredentials starts discovery for mailboxAddress with
// challenge-first credentials that are sent only after an HTTPS 401 challenge.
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

// WithSeedURL returns a copy that tries seedURL, an HTTPS Exchange homepage or
// Autodiscover URL, before the mailbox-domain candidates. The provider
// validates it and reports [ErrInvalidDiscoverySeed] when it is unusable.
func (r ExchangeEwsDiscoveryRequest) WithSeedURL(seedURL string) ExchangeEwsDiscoveryRequest {
	r.seedURL = seedURL
	return r
}

// ContinueEwsDiscovery continues after the user approved confirmation.
func ContinueEwsDiscovery(confirmation ExchangeEwsDiscoveryConfirmation) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryContinue, confirmation: confirmation}
}

// CancelEwsDiscovery cancels the pending confirmation.
func CancelEwsDiscovery(confirmation ExchangeEwsDiscoveryConfirmation) ExchangeEwsDiscoveryRequest {
	return ExchangeEwsDiscoveryRequest{action: DiscoveryCancel, confirmation: confirmation}
}

// Action returns what the request asks for.
func (r ExchangeEwsDiscoveryRequest) Action() DiscoveryAction { return r.action }

// MailboxAddress returns the address of a DiscoveryStart request.
func (r ExchangeEwsDiscoveryRequest) MailboxAddress() string { return r.mailboxAddress }

// SeedURL returns the optional Exchange homepage or Autodiscover URL of a DiscoveryStart request.
func (r ExchangeEwsDiscoveryRequest) SeedURL() string { return r.seedURL }

// Credentials returns any optional challenge-gated credentials on a start request.
func (r ExchangeEwsDiscoveryRequest) Credentials() (ExchangeEwsDiscoveryCredentials, bool) {
	return r.credentials, r.hasCredentials
}

// Confirmation returns the confirmation a DiscoveryContinue or DiscoveryCancel request answers.
func (r ExchangeEwsDiscoveryRequest) Confirmation() ExchangeEwsDiscoveryConfirmation {
	return r.confirmation
}

// Format prints the redacted form for every verb.
func (r ExchangeEwsDiscoveryRequest) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("ExchangeEwsDiscoveryRequest{action: %d}", r.action))
}

// DiscoveryResultKind is the outcome of an Autodiscover request.
type DiscoveryResultKind int

const (
	// DiscoveryEndpoint means discovery found a validated EWS HTTPS endpoint.
	DiscoveryEndpoint DiscoveryResultKind = iota + 1
	// DiscoveryConfirmationRequired means discovery paused before sending the
	// mailbox address to a destination that needs approval.
	DiscoveryConfirmationRequired
	// DiscoveryCancelled means the user cancelled the pending destination.
	DiscoveryCancelled
)

// ExchangeEwsDiscoveryResult is the outcome of an Autodiscover request.
// Format redacts its values.
type ExchangeEwsDiscoveryResult struct {
	Kind DiscoveryResultKind
	// Endpoint is the discovered endpoint of a DiscoveryEndpoint result.
	Endpoint string
	// Confirmation is the pending destination of a DiscoveryConfirmationRequired result.
	Confirmation ExchangeEwsDiscoveryConfirmation
}

// Format prints the redacted form for every verb.
func (r ExchangeEwsDiscoveryResult) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf("ExchangeEwsDiscoveryResult{kind: %d}", r.Kind))
}

// PermissionRequest is the delegated permissions a same-account
// authorization asks for.
type PermissionRequest int

const (
	// PermissionCurrent requests the permissions the account already uses.
	PermissionCurrent PermissionRequest = iota + 1
	// PermissionSendMail adds permission to send mail as the account.
	PermissionSendMail
	// PermissionMailReadWrite adds permission to read and change mail.
	PermissionMailReadWrite
	// PermissionCalendarReadWrite adds permission to read and change calendar events.
	PermissionCalendarReadWrite
)

// AccountProvider is the account operations the application needs from the
// selected provider. Implementations are safe for concurrent use.
type AccountProvider interface {
	// RestoreAccount restores the saved account, if a credential exists.
	RestoreAccount(ctx context.Context) (ConnectedAccount, bool, error)
	// SavedCredentialAccountID returns a verified account ID that can
	// identify the cache to remove. found is false when an unverified saved
	// credential, or no credential and no session, prevents safe removal.
	// Different saved and active identities are appshared.ErrAccountMismatch.
	SavedCredentialAccountID(ctx context.Context) (id domainshared.AccountID, found bool, err error)
	// ConnectAccount signs in a new account through the requested provider.
	// It calls cancellation.BeginCredentialCommit immediately before storing
	// a credential and returns ErrSignInCancelled when cancellation wins. A
	// provider that does not support request returns appshared.ErrUnsupportedOperation.
	ConnectAccount(
		ctx context.Context,
		request ConnectionRequest,
		cancellation *OperationCancellation,
	) (ConnectedAccount, error)
	// DiscoverExchangeEwsEndpoint runs Autodiscover and pauses before sending
	// the address (or optional challenge-gated credentials) to a destination
	// outside the mailbox domain that needs approval.
	DiscoverExchangeEwsEndpoint(
		ctx context.Context,
		request ExchangeEwsDiscoveryRequest,
	) (ExchangeEwsDiscoveryResult, error)
	// ReauthorizeAccount reviews permissions for the active account. It keeps
	// the existing credential when authorization is cancelled, denied, or
	// returns another account, and calls cancellation.BeginCredentialCommit
	// immediately before storing a replacement credential.
	ReauthorizeAccount(
		ctx context.Context,
		expected domainshared.AccountID,
		request PermissionRequest,
		cancellation *OperationCancellation,
	) (ConnectedAccount, error)
	// SignOut removes the provider's saved credential.
	SignOut(ctx context.Context) error
}
