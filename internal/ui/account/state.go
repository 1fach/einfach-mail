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

type Services struct {
	Workflow               *appaccount.AccountWorkflow
	SessionFactory         appaccount.AccountCacheRemover
	Microsoft365SetupIssue SetupIssue
}

type SavedCredentialState int

const (
	// CredentialAbsent means none is known to remain.
	CredentialAbsent SavedCredentialState = iota
	// CredentialMayExist means a saved credential may still exist and should be
	// restored or removed.
	CredentialMayExist
)

func savedCredentialAfterError(err error) SavedCredentialState {
	if errors.Is(err, appaccount.ErrSavedAccountIdentityUnavailable) ||
		errors.Is(err, appshared.ErrAccountMismatch) {
		return CredentialMayExist
	}
	return CredentialAbsent
}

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

type Status struct {
	Kind                 StatusKind
	Account              *appaccount.ConnectedAccount
	Cancellation         *appaccount.OperationCancellation
	Error                error
	SavedCredentialState SavedCredentialState
	// Provider is the one a connection attempt was for, so its card or form
	// says what went wrong.
	Provider appaccount.ProviderKind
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

func (d DiscoveryStatus) isConfirming() bool {
	return d == DiscoveryConfirmation || d == DiscoveryConfirmEndpoint
}

type EwsFormState struct {
	// MailServer is the optional hostname or HTTPS URL that discovery contacts
	// before the mailbox domain.
	MailServer string
	// ManualEndpoint skips Autodiscover when it is not blank.
	ManualEndpoint     string
	AdvancedOpen       bool
	DiscoveredEndpoint string
	// PendingEndpoint is on an unapproved origin and waits for the user's
	// confirmation.
	PendingEndpoint string
	MailboxAddress  string
	Username        string
	Password        string
	AuthScheme      appaccount.EwsAuthScheme
	DiscoveryStatus DiscoveryStatus
	DiscoveryError  string
	// MailServerError is why Connect refused the mail server. The field says
	// it in place of its hint until the server is edited.
	MailServerError string
	Confirmation    *appaccount.ExchangeEwsDiscoveryConfirmation
	secretSession   uint64
	// approvedOrigins holds the exact-origin keys discovery may connect to
	// without asking: the mailbox domain, its autodiscover host, the mail
	// server, and every destination the user approved.
	approvedOrigins map[string]bool
	// usernameSynced keeps Username equal to MailboxAddress until the user
	// edits Username, so a custom UPN or DOMAIN\user is never overwritten.
	usernameSynced bool
	// The controls edit inputs. The fields above are what is submitted.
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

func (f *EwsFormState) failDiscovery(err error) {
	if errors.Is(err, appaccount.ErrInvalidDiscoverySeed) {
		f.refuseMailServer(err)
		return
	}
	f.DiscoveryStatus = DiscoveryFailed
	f.DiscoveryError = OperationErrorMessage(err)
	if errors.Is(err, appaccount.ErrAutodiscoverFailed) || errors.Is(err, appaccount.ErrAutodiscoverAuthRequired) {
		f.AdvancedOpen = true
	}
}

// refuseMailServer says an unusable mail server at its field. The search never
// started, so the form is idle.
func (f *EwsFormState) refuseMailServer(err error) {
	f.DiscoveryStatus = DiscoveryIdle
	f.DiscoveryError = ""
	f.MailServerError = OperationErrorMessage(err)
}

func (f *EwsFormState) discoveryInputEdited() { f.DiscoveredEndpoint = "" }

func (f *EwsFormState) mailServerEdited() {
	f.MailServerError = ""
	f.discoveryInputEdited()
}

func (f *EwsFormState) usernameEdited() { f.usernameSynced = false }

// SignOutDisposition tells the workspace whether to release or retain the
// AccountSession.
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
	// OnAccountUpdated runs on the main thread when a permission review ends
	// with the same account and new capabilities.
	OnAccountUpdated func(appaccount.ConnectedAccount)
	// SignOutBlock runs on the main thread when a sign-out is asked for. It may
	// return a check that runs off it and returns the error that already blocks
	// the removal. It runs before the confirmation opens, and again once the
	// person confirmed and before anything is closed, so a refusal leaves the
	// panes as they were. The removal itself still refuses by the same rule.
	SignOutBlock func() func(context.Context) error
	// UnsavedInput reports whether signing out would close a message that was
	// being written and not saved. The confirmation says so, so it is read in a
	// binding and must follow the workspace's own state.
	UnsavedInput func() bool
	// UnsavedNotice names what signing out would lose, in the confirmation. Read
	// in a binding. Nil names a message.
	UnsavedNotice func() string
	// CacheOpenError is the error that kept the account's cache from opening, or
	// nil. OpeningLabel names what the workspace is opening, or is empty. Both
	// are read in bindings, so they must follow the workspace's own state.
	CacheOpenError func() error
	OpeningLabel   func() string
	PostUI         func(func())
}

type Options struct {
	Services Services
	Hooks    Hooks
	// SkipInitialRestore starts disconnected without probing saved credentials.
	SkipInitialRestore bool
}

// View owns the Accounts UI state. Its plain fields change only on the main
// thread through commit, and bindings read them after [View.Follow].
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

	// removal is the confirmation Sign out or Remove saved sign-in asked for, and
	// is zero while none is open.
	removal removalPrompt
	// askSeq numbers the checks before a confirmation. A check opens its
	// confirmation only while no later ask or decline has happened.
	askSeq uint64

	rev components.Revision
	// destinationPrompt, endpointPrompt and removalPrompt are zero while there is
	// nothing to confirm. commit sets them, and a dialog the user dismisses sets
	// its own back to zero.
	destinationPrompt *ui.Signal[*appaccount.ExchangeEwsDiscoveryConfirmation]
	endpointPrompt    *ui.Signal[string]
	removalPrompt     *ui.Signal[removalPrompt]

	// mu guards window and results, which background work shares with the view.
	mu      sync.Mutex
	window  *ui.Context
	results []func()
}

func NewView(opts Options) *View {
	v := &View{
		services:          opts.Services,
		hooks:             opts.Hooks,
		status:            Status{Kind: StatusDisconnected},
		destinationPrompt: ui.NewSignal[*appaccount.ExchangeEwsDiscoveryConfirmation](nil),
		endpointPrompt:    ui.NewSignal(""),
		removalPrompt:     ui.NewSignal(removalPrompt{}),
	}
	if !opts.SkipInitialRestore && opts.Services.Workflow != nil {
		v.StartRestore()
	}
	return v
}

func (v *View) ConnectedAccount() (appaccount.ConnectedAccount, bool) {
	if v.status.Kind != StatusConnected || v.status.Account == nil {
		return appaccount.ConnectedAccount{}, false
	}
	return *v.status.Account, true
}

func (v *View) NavigationProfile() (domainaccount.Profile, bool) {
	return v.status.connectedProfile()
}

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

func (v *View) CalendarIsAvailable() bool {
	profile, ok := v.status.connectedProfile()
	if !ok {
		return false
	}
	return profile.Capabilities().Calendar().Supports(domainaccount.CalendarActionViewEvents)
}

func (v *View) IsConnectedTo(accountID domainshared.AccountID) bool {
	acc, ok := v.ConnectedAccount()
	return ok && acc.Profile.ID() == accountID
}

func (v *View) Status() Status { return v.status }

func (v *View) CacheRemovalError() error { return v.cacheRemovalError }

func (v *View) SetWorkspaceOpening(opening bool) {
	if v.workspaceOpening != opening {
		v.commit(func() { v.workspaceOpening = opening })
	}
}

func (v *View) ClearCacheRemovalError() {
	if v.cacheRemovalError != nil {
		v.commit(func() { v.cacheRemovalError = nil })
	}
}

// SetConnectedAccountForPreview skips the network restore, for offline
// previews and tests.
func (v *View) SetConnectedAccountForPreview(account appaccount.ConnectedAccount) {
	v.commit(func() {
		v.status = Status{Kind: StatusConnected, Account: &account}
		v.ewsForm = nil
		v.cacheRemovalError = nil
		v.pendingPermissionReview = nil
	})
}

func (v *View) OpenExchangeFormForPreview() {
	v.OpenEwsForm()
}

func (v *View) PendingPermissionReview() (appaccount.PermissionRequest, bool) {
	if v.pendingPermissionReview == nil {
		return 0, false
	}
	return *v.pendingPermissionReview, true
}
