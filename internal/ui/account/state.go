package account

import (
	"context"
	"errors"
	"sync"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// Services supplies the application-layer dependencies needed by the Accounts view.
type Services struct {
	Workflow               *appaccount.AccountWorkflow
	SessionFactory         appaccount.AccountCacheRemover
	Microsoft365SetupIssue SetupIssue
}

// SavedCredentialState tracks whether a saved credential may still exist on disk/keyring.
type SavedCredentialState int

const (
	// CredentialAbsent means no saved credential is known to remain.
	CredentialAbsent SavedCredentialState = iota
	// CredentialMayExist means a saved credential may still exist and should be restored or removed.
	CredentialMayExist
)

func savedCredentialAfterError(err error) SavedCredentialState {
	if errors.Is(err, appaccount.ErrSavedAccountIdentityUnavailable) ||
		errors.Is(err, appshared.ErrAccountMismatch) {
		return CredentialMayExist
	}
	return CredentialAbsent
}

// StatusKind identifies the phase of the single-active-account lifecycle.
type StatusKind int

const (
	StatusRestoring StatusKind = iota
	StatusDisconnected
	StatusConnecting
	StatusCancellingConnect
	StatusSigningOut
	StatusConnected
	StatusReauthorizing
	StatusCancellingReauthorization
	StatusReauthorizationFailed
	StatusSignOutFailed
	StatusFailed
)

// Status holds the current account phase and any associated profile, error, or cancellation handle.
type Status struct {
	Kind                 StatusKind
	Account              *appaccount.ConnectedAccount
	Cancellation         *appaccount.OperationCancellation
	Error                error
	SavedCredentialState SavedCredentialState
}

func (s Status) connectedAccount() (appaccount.ConnectedAccount, bool) {
	if s.Account == nil {
		return appaccount.ConnectedAccount{}, false
	}
	switch s.Kind {
	case StatusConnected,
		StatusReauthorizing,
		StatusCancellingReauthorization,
		StatusReauthorizationFailed,
		StatusSigningOut,
		StatusSignOutFailed:
		return *s.Account, true
	default:
		return appaccount.ConnectedAccount{}, false
	}
}

func (s Status) connectedProfile() (domainaccount.Profile, bool) {
	acc, ok := s.connectedAccount()
	if !ok {
		return domainaccount.Profile{}, false
	}
	return acc.Profile, true
}

func (s Status) savedCredentialState() SavedCredentialState {
	switch s.Kind {
	case StatusDisconnected, StatusConnecting, StatusCancellingConnect:
		return CredentialAbsent
	case StatusFailed:
		return s.SavedCredentialState
	default:
		return CredentialMayExist
	}
}

// DiscoveryStatus tracks the EWS Autodiscover state machine.
type DiscoveryStatus int

const (
	DiscoveryIdle DiscoveryStatus = iota
	DiscoverySearching
	DiscoveryConfirmation
	DiscoveryConfirmEndpoint
	DiscoveryCancelling
	DiscoveryFailed
)

func (d DiscoveryStatus) isBusy() bool {
	return d == DiscoverySearching || d == DiscoveryCancelling
}

// isConfirming reports whether discovery waits for the user to approve a
// destination or a discovered endpoint.
func (d DiscoveryStatus) isConfirming() bool {
	return d == DiscoveryConfirmation || d == DiscoveryConfirmEndpoint
}

// EwsFormState holds the user's editable Exchange Server connection inputs.
type EwsFormState struct {
	// MailServer is the optional hostname or HTTPS URL that discovery contacts
	// before the mailbox domain.
	MailServer string
	// ManualEndpoint is the optional EWS endpoint under Advanced. A non-blank
	// value skips Autodiscover.
	ManualEndpoint string
	// AdvancedOpen expands the Advanced disclosure; a failed Autodiscover opens it.
	AdvancedOpen bool
	// DiscoveredEndpoint is the last endpoint Autodiscover found, shown read-only
	// until the mailbox, mail server or manual endpoint changes.
	DiscoveredEndpoint string
	// PendingEndpoint is a discovered endpoint on an unapproved origin that
	// waits for the user's confirmation in DiscoveryConfirmEndpoint.
	PendingEndpoint string
	MailboxAddress  string
	Username        string
	Password        string
	AuthScheme      appaccount.EwsAuthScheme
	DiscoveryStatus DiscoveryStatus
	DiscoveryError  string
	Confirmation    *appaccount.ExchangeEwsDiscoveryConfirmation
	secretSession   uint64
	// approvedOrigins holds the exact-origin keys discovery may connect to
	// without asking: the mailbox domain, its autodiscover host, the mail
	// server, and every destination the user approved.
	approvedOrigins map[string]bool
	// usernameSynced keeps Username equal to MailboxAddress until the user
	// edits Username, so a custom UPN or DOMAIN\user is never overwritten.
	usernameSynced bool
	// inputs are what the form's controls edit. The fields above are what is
	// submitted; syncInputs copies them here.
	inputs ewsInputs
}

type ewsInputs struct {
	mailServer, manualEndpoint, mailbox, username, password *ui.Signal[string]
	authScheme                                              *ui.Signal[int]
	advancedOpen                                            *ui.Signal[bool]
}

func (f *EwsFormState) syncInputs() {
	f.inputs.mailServer.Set(f.MailServer)
	f.inputs.manualEndpoint.Set(f.ManualEndpoint)
	f.inputs.mailbox.Set(f.MailboxAddress)
	f.inputs.username.Set(f.Username)
	f.inputs.password.Set(f.Password)
	f.inputs.authScheme.Set(ewsAuthIndex(f.AuthScheme))
	f.inputs.advancedOpen.Set(f.AdvancedOpen)
}

func newEwsFormState(session uint64) *EwsFormState {
	return &EwsFormState{
		AuthScheme:     appaccount.EwsAuthBasic,
		secretSession:  session,
		usernameSynced: true,
		inputs: ewsInputs{
			mailServer:     ui.NewSignal(""),
			manualEndpoint: ui.NewSignal(""),
			mailbox:        ui.NewSignal(""),
			username:       ui.NewSignal(""),
			password:       ui.NewSignal(""),
			authScheme:     ui.NewSignal(ewsAuthIndex(appaccount.EwsAuthBasic)),
			advancedOpen:   ui.NewSignal(false),
		},
	}
}

// mailboxEdited keeps Username following MailboxAddress until Username is
// edited, and drops the stale discovered endpoint.
func (f *EwsFormState) mailboxEdited() {
	f.DiscoveredEndpoint = ""
	if f.usernameSynced {
		f.Username = f.MailboxAddress
	}
}

// approveOrigin trusts the origin of rawURL for the rest of this connection attempt.
func (f *EwsFormState) approveOrigin(rawURL string) {
	origin, ok := appaccount.ExchangeEwsOriginKey(rawURL)
	if !ok {
		return
	}
	if f.approvedOrigins == nil {
		f.approvedOrigins = map[string]bool{}
	}
	f.approvedOrigins[origin] = true
}

// failDiscovery records a discovery failure. When Autodiscover found nothing or
// needs credentials it opens Advanced, where the endpoint can be entered by hand.
func (f *EwsFormState) failDiscovery(err error) {
	f.DiscoveryStatus = DiscoveryFailed
	f.DiscoveryError = OperationErrorMessage(err)
	if errors.Is(err, appaccount.ErrAutodiscoverFailed) || errors.Is(err, appaccount.ErrAutodiscoverAuthRequired) {
		f.AdvancedOpen = true
	}
}

// discoveryInputEdited drops the discovered endpoint that the edited mail
// server or manual endpoint no longer describes.
func (f *EwsFormState) discoveryInputEdited() { f.DiscoveredEndpoint = "" }

// usernameEdited stops Username from following MailboxAddress.
func (f *EwsFormState) usernameEdited() { f.usernameSynced = false }

// SignOutDisposition tells the owning workspace whether to release or retain the AccountSession.
type SignOutDisposition int

const (
	SignOutRetain SignOutDisposition = iota
	SignOutRelease
)

// Hooks connects the Accounts view with the owning Workspace without importing workspace.
type Hooks struct {
	OnRestoreStarted  func()
	OnSignOutRequest  func()
	OnSignOutFinished func(SignOutDisposition)
	PostUI            func(func())
}

// Options configures a new Accounts view.
type Options struct {
	Services Services
	Hooks    Hooks
	// SkipInitialRestore starts in StatusDisconnected without probing saved
	// credentials, useful for deterministic UI tests or preview scenarios.
	SkipInitialRestore bool
}

// View owns the Accounts UI state and drives [appaccount.AccountWorkflow].
//
// The state is plain fields, changed only on the main thread and only through
// commit. Bindings read it after [View.Follow].
type View struct {
	services Services
	hooks    Hooks

	status                  Status
	pendingPermissionReview *appaccount.PermissionRequest
	cacheRemovalError       error
	ewsForm                 *EwsFormState
	ewsFormSession          uint64
	workspaceOpening        bool
	busy                    bool
	discoveryGen            uint64
	discoveryCancel         context.CancelFunc

	rev components.Revision
	// destinationPrompt and endpointPrompt are what the two confirmation
	// dialogs show, zero while there is nothing to confirm. commit sets them;
	// a dialog the user dismisses sets its own back to zero.
	destinationPrompt *ui.Signal[*appaccount.ExchangeEwsDiscoveryConfirmation]
	endpointPrompt    *ui.Signal[string]

	// mu guards window and results, which background work shares with the view.
	mu      sync.Mutex
	window  *ui.Context
	results []func()
}

// NewView creates an Accounts view and kicks off initial account restore unless
// SkipInitialRestore is set.
func NewView(opts Options) *View {
	v := &View{
		services:          opts.Services,
		hooks:             opts.Hooks,
		status:            Status{Kind: StatusDisconnected},
		destinationPrompt: ui.NewSignal[*appaccount.ExchangeEwsDiscoveryConfirmation](nil),
		endpointPrompt:    ui.NewSignal(""),
	}
	if !opts.SkipInitialRestore && opts.Services.Workflow != nil {
		v.StartRestore()
	}
	return v
}

// ConnectedAccount returns the connected account only when the account is ready
// for Workspace Mail and Calendar navigation.
func (v *View) ConnectedAccount() (appaccount.ConnectedAccount, bool) {
	if v.status.Kind != StatusConnected || v.status.Account == nil {
		return appaccount.ConnectedAccount{}, false
	}
	return *v.status.Account, true
}

// NavigationProfile returns the active profile for display in the workspace navigation header.
func (v *View) NavigationProfile() (domainaccount.Profile, bool) {
	return v.status.connectedProfile()
}

// NavigationDisabledReason returns a non-empty reason if Mail/Calendar cannot be opened.
func (v *View) NavigationDisabledReason() string {
	if v.services.Workflow == nil {
		if msg := v.services.Microsoft365SetupIssue.Message(); msg != "" {
			return msg
		}
		return "The account workflow is unavailable."
	}
	switch v.status.Kind {
	case StatusConnected:
		return ""
	case StatusDisconnected:
		return "Connect an account to use this section."
	default:
		return "Open Accounts in Settings to resolve the account status before using this section."
	}
}

// CalendarIsAvailable reports whether the connected account supports viewing calendar events.
func (v *View) CalendarIsAvailable() bool {
	profile, ok := v.status.connectedProfile()
	if !ok {
		return false
	}
	return profile.Capabilities().Calendar().Supports(domainaccount.CalendarActionViewEvents)
}

// IsConnectedTo reports whether accountID is the currently connected account.
func (v *View) IsConnectedTo(accountID domainshared.AccountID) bool {
	acc, ok := v.ConnectedAccount()
	return ok && acc.Profile.ID() == accountID
}

// Status returns the current account lifecycle status snapshot.
func (v *View) Status() Status { return v.status }

// CacheRemovalError returns any error from the last cache removal during sign-out.
func (v *View) CacheRemovalError() error { return v.cacheRemovalError }

// SetWorkspaceOpening marks whether the Workspace is currently opening a Mail/Calendar session.
func (v *View) SetWorkspaceOpening(opening bool) {
	if v.workspaceOpening != opening {
		v.commit(func() { v.workspaceOpening = opening })
	}
}

// ClearCacheRemovalError clears the last sign-out cache removal error.
func (v *View) ClearCacheRemovalError() {
	if v.cacheRemovalError != nil {
		v.commit(func() { v.cacheRemovalError = nil })
	}
}

// SetConnectedAccountForPreview transitions the view to StatusConnected without
// running a network restore, used by offline previews and tests.
func (v *View) SetConnectedAccountForPreview(account appaccount.ConnectedAccount) {
	v.commit(func() {
		v.status = Status{Kind: StatusConnected, Account: &account}
		v.ewsForm = nil
		v.cacheRemovalError = nil
		v.pendingPermissionReview = nil
	})
}

// OpenExchangeFormForPreview opens the Exchange Server form immediately.
func (v *View) OpenExchangeFormForPreview() {
	v.OpenEwsForm()
}

// PendingPermissionReview returns the pending permission review request, if any.
func (v *View) PendingPermissionReview() (appaccount.PermissionRequest, bool) {
	if v.pendingPermissionReview == nil {
		return 0, false
	}
	return *v.pendingPermissionReview, true
}
