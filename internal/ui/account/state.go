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
	DiscoveryCancelling
	DiscoveryFound
	DiscoveryFailed
)

func (d DiscoveryStatus) allowsStart() bool {
	return d == DiscoveryIdle || d == DiscoveryFailed || d == DiscoveryFound
}

func (d DiscoveryStatus) isBusy() bool {
	return d == DiscoverySearching || d == DiscoveryCancelling
}

// EwsFormState holds the user's editable Exchange Server connection inputs.
type EwsFormState struct {
	Endpoint string
	// DiscoverySeed is an optional Exchange homepage or Autodiscover URL that
	// discovery contacts before the mailbox domain.
	DiscoverySeed   string
	MailboxAddress  string
	Username        string
	Password        string
	AuthScheme      appaccount.EwsAuthScheme
	DiscoveryStatus DiscoveryStatus
	DiscoveryError  string
	Confirmation    *appaccount.ExchangeEwsDiscoveryConfirmation
	secretSession   uint64
	// usernameSynced keeps Username equal to MailboxAddress until the user
	// edits Username, so a custom UPN or DOMAIN\user is never overwritten.
	usernameSynced bool
}

func newEwsFormState(session uint64) *EwsFormState {
	return &EwsFormState{
		AuthScheme:     appaccount.EwsAuthNTLM,
		secretSession:  session,
		usernameSynced: true,
	}
}

// mailboxEdited keeps Username following MailboxAddress until Username is edited.
func (f *EwsFormState) mailboxEdited() {
	if f.usernameSynced {
		f.Username = f.MailboxAddress
	}
}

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

	mu             sync.Mutex
	servicesReady  bool
	uiServices     ui.Services
	pendingUpdates []func()

	// Persistent focus handles for key controls.
	connectM365Focus   ui.Handle
	connectEwsFocus    ui.Handle
	signOutFocus       ui.Handle
	retryFocus         ui.Handle
	discoverFocus      ui.Handle
	ewsSubmitFocus     ui.Handle
	ewsCancelFocus     ui.Handle
	approveFocus       ui.Handle
	cancelConfirmFocus ui.Handle
}

// NewView creates an Accounts view and kicks off initial account restore unless
// SkipInitialRestore is set.
func NewView(opts Options) *View {
	v := &View{
		services: opts.Services,
		hooks:    opts.Hooks,
		status:   Status{Kind: StatusDisconnected},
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
	v.workspaceOpening = opening
}

// ClearCacheRemovalError clears the last sign-out cache removal error.
func (v *View) ClearCacheRemovalError() {
	v.cacheRemovalError = nil
}

// SetConnectedAccountForPreview transitions the view to StatusConnected without
// running a network restore, used by offline previews and tests.
func (v *View) SetConnectedAccountForPreview(account appaccount.ConnectedAccount) {
	v.status = Status{Kind: StatusConnected, Account: &account}
	v.ewsForm = nil
	v.cacheRemovalError = nil
	v.pendingPermissionReview = nil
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

func (v *View) captureServices(c *ui.Context) {
	svc := c.Services()
	v.mu.Lock()
	v.uiServices = svc
	v.servicesReady = true
	v.mu.Unlock()
}

func (v *View) flushUpdates() {
	v.mu.Lock()
	if len(v.pendingUpdates) == 0 {
		v.mu.Unlock()
		return
	}
	updates := v.pendingUpdates
	v.pendingUpdates = nil
	v.mu.Unlock()

	for _, fn := range updates {
		fn()
	}
}

func (v *View) postUI(fn func()) {
	if v.hooks.PostUI != nil {
		v.hooks.PostUI(fn)
		return
	}
	v.mu.Lock()
	v.pendingUpdates = append(v.pendingUpdates, fn)
	ready := v.servicesReady
	svc := v.uiServices
	v.mu.Unlock()
	if ready {
		svc.Invalidate()
	}
}
