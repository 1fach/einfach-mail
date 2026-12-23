package account

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type fakeProvider struct {
	mu sync.Mutex

	restoreAccount *appaccount.ConnectedAccount
	restoreErr     error
	savedID        *domainshared.AccountID
	savedIDErr     error

	connectErr         error
	connectGate        chan struct{}
	connectStarted     chan struct{}
	commitGate         chan struct{}
	commitStarted      chan struct{}
	lastConnectRequest *appaccount.ConnectionRequest
	connectCount       atomic.Int32

	discoveryResults []appaccount.ExchangeEwsDiscoveryResult
	discoveryErr     error
	discoveryCalls   []appaccount.ExchangeEwsDiscoveryRequest

	reauthErr     error
	reauthGate    chan struct{}
	reauthStarted chan struct{}
	lastReauthReq *appaccount.PermissionRequest

	signOutErr   error
	signOutCount atomic.Int32
}

func syntheticAccount(provider appaccount.ProviderKind, caps domainaccount.Capabilities) appaccount.ConnectedAccount {
	id, err := domainshared.NewAccountID("synthetic-account-1")
	if err != nil {
		panic(err)
	}
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:       "Ada Example",
		MailboxAddress:    "ada@example.test",
		UserPrincipalName: "ada@tenant.example.test",
	}, caps)
	if err != nil {
		panic(err)
	}
	return appaccount.ConnectedAccount{
		Profile:      profile,
		ProviderKind: provider,
	}
}

func (f *fakeProvider) RestoreAccount(context.Context) (appaccount.ConnectedAccount, bool, error) {
	f.mu.Lock()
	err := f.restoreErr
	acc := f.restoreAccount
	f.mu.Unlock()
	if err != nil {
		return appaccount.ConnectedAccount{}, false, err
	}
	if acc == nil {
		return appaccount.ConnectedAccount{}, false, nil
	}
	return *acc, true, nil
}

func (f *fakeProvider) SavedCredentialAccountID(context.Context) (domainshared.AccountID, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.savedIDErr != nil {
		return domainshared.AccountID{}, false, f.savedIDErr
	}
	if f.savedID == nil {
		return domainshared.AccountID{}, false, nil
	}
	return *f.savedID, true, nil
}

func (f *fakeProvider) ConnectAccount(
	ctx context.Context,
	request appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	f.connectCount.Add(1)
	f.mu.Lock()
	reqCopy := request
	f.lastConnectRequest = &reqCopy
	err := f.connectErr
	cGate := f.connectGate
	cStarted := f.connectStarted
	cmGate := f.commitGate
	cmStarted := f.commitStarted
	f.mu.Unlock()

	if cStarted != nil {
		select {
		case cStarted <- struct{}{}:
		default:
		}
	}
	if cGate != nil {
		select {
		case <-cGate:
		case <-cancellation.Done():
			return appaccount.ConnectedAccount{}, appaccount.ErrSignInCancelled
		case <-ctx.Done():
			return appaccount.ConnectedAccount{}, ctx.Err()
		}
	}
	if err := cancellation.BeginCredentialCommit(); err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	if cmStarted != nil {
		select {
		case cmStarted <- struct{}{}:
		default:
		}
	}
	if cmGate != nil {
		<-cmGate
	}
	if err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	caps := domainaccount.FullAccessCapabilities()
	if request.Kind() == appaccount.ProviderExchangeEws {
		caps = domainaccount.NewCapabilities(
			domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState),
			domainaccount.ViewOnlyCalendarCapabilities(),
		)
	}
	acc := syntheticAccount(request.Kind(), caps)
	id := acc.Profile.ID()
	f.mu.Lock()
	f.savedID = &id
	f.mu.Unlock()
	return acc, nil
}

func (f *fakeProvider) DiscoverExchangeEwsEndpoint(
	_ context.Context,
	request appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discoveryCalls = append(f.discoveryCalls, request)
	if request.Action() == appaccount.DiscoveryCancel {
		return appaccount.ExchangeEwsDiscoveryResult{Kind: appaccount.DiscoveryCancelled}, nil
	}
	if f.discoveryErr != nil {
		return appaccount.ExchangeEwsDiscoveryResult{}, f.discoveryErr
	}
	if len(f.discoveryResults) == 0 {
		return appaccount.ExchangeEwsDiscoveryResult{
			Kind:     appaccount.DiscoveryEndpoint,
			Endpoint: "https://exchange.example.test/EWS/Exchange.asmx",
		}, nil
	}
	res := f.discoveryResults[0]
	f.discoveryResults = f.discoveryResults[1:]
	return res, nil
}

func (f *fakeProvider) ReauthorizeAccount(
	ctx context.Context,
	expected domainshared.AccountID,
	request appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	f.mu.Lock()
	reqCopy := request
	f.lastReauthReq = &reqCopy
	err := f.reauthErr
	gate := f.reauthGate
	started := f.reauthStarted
	f.mu.Unlock()

	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		select {
		case <-gate:
		case <-cancellation.Done():
			return appaccount.ConnectedAccount{}, appaccount.ErrSignInCancelled
		case <-ctx.Done():
			return appaccount.ConnectedAccount{}, ctx.Err()
		}
	}
	if err := cancellation.BeginCredentialCommit(); err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	if err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	if acc.Profile.ID() != expected {
		return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
	}
	return acc, nil
}

func (f *fakeProvider) SignOut(context.Context) error {
	f.signOutCount.Add(1)
	f.mu.Lock()
	err := f.signOutErr
	f.mu.Unlock()
	return err
}

type fakeRemover struct {
	mu      sync.Mutex
	err     error
	removed []domainshared.AccountID
}

func (r *fakeRemover) RemoveAccountCache(_ context.Context, id domainshared.AccountID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removed = append(r.removed, id)
	return r.err
}

func waitUntil(t *testing.T, tt *ui.Tester, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
}

func renderAccount(v *View) func() {
	return func() {
		c := ui.Current()
		theme.Install(false)
		// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
		w, _ := c.Size()
		v.Build(components.NavigationModeFor(w))
	}
}

func TestMicrosoft365ConnectCancelAndPermissionReview(t *testing.T) {
	provider := &fakeProvider{
		connectGate:    make(chan struct{}),
		connectStarted: make(chan struct{}, 1),
	}
	remover := &fakeRemover{}
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: remover,
		},
		SkipInitialRestore: true,
	})
	tt := ui.NewTester(renderAccount(view), 1000, 800)

	if err := tt.Click("Connect Microsoft 365 account"); err != nil {
		t.Fatalf("click connect M365: %v", err)
	}
	<-provider.connectStarted
	waitUntil(t, tt, func() bool { return tt.HasText("Cancel sign-in") }, "cancel sign-in button")

	if err := tt.Click("Cancel sign-in"); err != nil {
		t.Fatalf("click cancel sign-in: %v", err)
	}
	waitUntil(t, tt, func() bool {
		return view.Status().Kind == StatusFailed && tt.HasText("Sign-in was cancelled.")
	}, "cancelled status")

	// Clear gate and connect cleanly.
	provider.mu.Lock()
	provider.connectGate = nil
	provider.connectStarted = nil
	provider.mu.Unlock()

	if err := tt.Click("Connect Microsoft 365 account"); err != nil {
		t.Fatalf("retry connect M365: %v", err)
	}
	waitUntil(t, tt, func() bool {
		return view.Status().Kind == StatusConnected && tt.HasText("Ada Example")
	}, "connected account")

	// Incremental permission review flow.
	view.PreparePermissionReview(appaccount.PermissionMailReadWrite)
	tt.Frame()
	if !tt.HasText("Continue to Microsoft") {
		t.Fatalf("expected permission review prompt, texts=%q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel permission review: %v", err)
	}
	if _, pending := view.PendingPermissionReview(); pending {
		t.Fatal("pending permission review should clear on Cancel")
	}

	view.PreparePermissionReview(appaccount.PermissionMailReadWrite)
	tt.Frame()
	if err := tt.Click("Continue to Microsoft"); err != nil {
		t.Fatalf("continue permission review: %v", err)
	}
	waitUntil(t, tt, func() bool {
		return view.Status().Kind == StatusConnected && !tt.HasText("Continue to Microsoft")
	}, "completed permission review")

	provider.mu.Lock()
	gotReq := provider.lastReauthReq
	provider.mu.Unlock()
	if gotReq == nil || *gotReq != appaccount.PermissionMailReadWrite {
		t.Fatalf("reauth request = %v, want PermissionMailReadWrite", gotReq)
	}
}

func TestExchangeEwsAutodiscoverApprovalAndEndpointConfirmation(t *testing.T) {
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(
		42,
		"ada@example.test",
		"https://autodiscover.partner.example.test/autodiscover/autodiscover.xml",
	)
	queue := func(provider *fakeProvider) {
		provider.mu.Lock()
		defer provider.mu.Unlock()
		provider.discoveryResults = []appaccount.ExchangeEwsDiscoveryResult{
			{Kind: appaccount.DiscoveryConfirmationRequired, Confirmation: confirmation},
			{Kind: appaccount.DiscoveryEndpoint, Endpoint: "https://mail.partner.example.test/EWS/Exchange.asmx"},
		}
	}
	provider := &fakeProvider{}
	queue(provider)
	view := NewView(Options{
		Services: Services{
			Workflow:               appaccount.NewAccountWorkflow(provider),
			SessionFactory:         &fakeRemover{},
			Microsoft365SetupIssue: SetupIssueMissingClientID,
		},
		SkipInitialRestore: true,
	})
	tt := ui.NewTester(renderAccount(view), 1000, 900)

	// M365 button is disabled/hidden with setup warning, while EWS remains available.
	if _, ok := tt.AccessByRole(ui.RoleButton, "Connect Microsoft 365 account"); ok {
		t.Fatal("M365 connect button must be absent when setup issue is present")
	}
	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}

	// Password input must be masked and never expose plaintext in accessibility value.
	pwInfo, ok := tt.AccessByRole(ui.RoleTextField, "Password")
	if !ok || !pwInfo.Password {
		t.Fatalf("password field must be RoleTextField with Password=true: %+v, ok=%v", pwInfo, ok)
	}

	// An empty mailbox is refused before any Autodiscover call.
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("click connect with empty mailbox: %v", err)
	}
	if view.Status().Kind != StatusFailed || !errors.Is(view.Status().Error, appaccount.ErrInvalidConnectionDetails) {
		t.Fatalf("empty mailbox status = %+v, want invalid details", view.Status())
	}
	if n := len(provider.discoveryCalls); n != 0 {
		t.Fatalf("empty mailbox started %d discovery calls", n)
	}

	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if err := tt.Click("Basic"); err != nil {
		t.Fatalf("select Basic auth scheme: %v", err)
	}
	// The username defaults to the mailbox address, so it needs no typing.
	if view.ewsForm.Username != "ada@example.test" {
		t.Fatalf("username = %q, want the mailbox address", view.ewsForm.Username)
	}
	typeInto(t, tt, "Password", "synthetic-secret")

	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("start discovery: %v", err)
	}
	waitUntil(t, tt, func() bool {
		_, hasDialog := tt.AccessByRole(ui.RoleDialog, "")
		return hasDialog && tt.HasText("https://autodiscover.partner.example.test/autodiscover/autodiscover.xml")
	}, "autodiscover confirmation modal")

	// Cancel confirmation, then re-probe and approve.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel autodiscover confirmation: %v", err)
	}
	waitUntil(t, tt, func() bool {
		_, hasDialog := tt.AccessByRole(ui.RoleDialog, "")
		return !hasDialog
	}, "modal closed after cancel")
	waitUntil(t, tt, func() bool {
		return view.ewsForm.DiscoveryStatus == DiscoveryIdle && tt.HasText("Connect")
	}, "discovery cancelled")
	queue(provider)

	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("re-start discovery: %v", err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Approve") }, "approve button")
	if err := tt.Click("Approve"); err != nil {
		t.Fatalf("approve autodiscover destination: %v", err)
	}

	// The discovered host is not the mailbox domain or an approved destination,
	// so the form asks before connecting.
	waitUntil(t, tt, func() bool {
		return tt.HasText("Confirm Exchange Server endpoint") &&
			tt.HasText("Allow Einfach Mail to connect to https://mail.partner.example.test/EWS/Exchange.asmx with ada@example.test and your sign-in credentials?")
	}, "endpoint confirmation modal")
	if provider.connectCount.Load() != 0 {
		t.Fatal("an unapproved discovered endpoint must not be connected to automatically")
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("approve discovered endpoint: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "EWS connected")

	provider.mu.Lock()
	req := provider.lastConnectRequest
	provider.mu.Unlock()
	if req == nil {
		t.Fatal("missing connection request")
	}
	ewsIn, ok := req.ExchangeEws()
	if !ok {
		t.Fatal("expected ExchangeEws connection request")
	}
	if ewsIn.Settings().AuthScheme() != appaccount.EwsAuthBasic {
		t.Fatalf("auth scheme = %v, want Basic", ewsIn.Settings().AuthScheme())
	}
	if ewsIn.Settings().Endpoint() != "https://mail.partner.example.test/EWS/Exchange.asmx" {
		t.Fatalf("endpoint = %q, want the discovered endpoint", ewsIn.Settings().Endpoint())
	}
	if strings.Contains(fmtRedactedCheck(ewsIn), "synthetic-secret") {
		t.Fatal("ExchangeEwsConnectionInput Format leaked password")
	}
}

func fmtRedactedCheck(v any) string {
	return strings.TrimSpace(func() string {
		if f, ok := v.(interface{ String() string }); ok {
			return f.String()
		}
		return ""
	}())
}

func TestEwsBearerAllowsEmptyPasswordAndCancelWipesPassword(t *testing.T) {
	provider := &fakeProvider{}
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	tt := ui.NewTester(renderAccount(view), 1000, 900)

	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}
	if err := tt.Click("Password"); err != nil {
		t.Fatalf("focus password: %v", err)
	}
	tt.Type("temp-secret")
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel EWS form: %v", err)
	}
	if view.ewsForm != nil {
		t.Fatal("expected EWS form closed")
	}

	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("reopen EWS form: %v", err)
	}
	if view.ewsForm.Password != "" {
		t.Fatal("expected password cleared on reopen")
	}
	if err := tt.Click("Bearer"); err != nil {
		t.Fatalf("select Bearer: %v", err)
	}
	if err := tt.Click("Mailbox address"); err != nil {
		t.Fatalf("focus mailbox: %v", err)
	}
	tt.Type("ada@example.test")
	if err := tt.Click("Advanced"); err != nil {
		t.Fatalf("expand Advanced: %v", err)
	}
	settleAdvanced(tt)
	typeInto(t, tt, "EWS endpoint (optional)", "https://ews.example.test/EWS/Exchange.asmx")
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("submit Bearer EWS: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "Bearer EWS connected")
}

func TestRestoreRetryAndSignOutPendingWriteErrors(t *testing.T) {
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	id := acc.Profile.ID()
	provider := &fakeProvider{
		restoreErr: appaccount.ErrSignInExpired,
		savedID:    &id,
	}
	remover := &fakeRemover{err: appaccount.ErrPendingMailSend}

	var dispositions []SignOutDisposition
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: remover,
		},
		Hooks: Hooks{
			OnSignOutFinished: func(d SignOutDisposition) {
				dispositions = append(dispositions, d)
			},
		},
	})
	tt := ui.NewTester(renderAccount(view), 1000, 900)

	waitUntil(t, tt, func() bool {
		return view.Status().Kind == StatusFailed && tt.HasText("Retry account restore")
	}, "restore failed with retry")

	// Retry restore after provider recovers.
	provider.mu.Lock()
	provider.restoreErr = nil
	provider.restoreAccount = &acc
	provider.mu.Unlock()

	if err := tt.Click("Retry account restore"); err != nil {
		t.Fatalf("click retry restore: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")

	// Pending mail send blocks sign-out with explicit error feedback.
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click sign out (pending send): %v", err)
	}
	waitUntil(t, tt, func() bool {
		return tt.HasText(CacheRemovalErrorMessage(appaccount.ErrPendingMailSend))
	}, "pending mail send error feedback")
	if view.Status().Kind != StatusConnected {
		t.Fatalf("status after blocked sign-out = %v, want StatusConnected", view.Status().Kind)
	}

	// Pending calendar event creation blocks sign-out with explicit error feedback.
	remover.mu.Lock()
	remover.err = appaccount.ErrPendingCalendarEventCreation
	remover.mu.Unlock()
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click sign out (pending creation): %v", err)
	}
	waitUntil(t, tt, func() bool {
		return tt.HasText(CacheRemovalErrorMessage(appaccount.ErrPendingCalendarEventCreation))
	}, "pending calendar creation error feedback")

	// Clear removal error, fail credential removal once to verify Retry sign out, then succeed.
	remover.mu.Lock()
	remover.err = nil
	remover.mu.Unlock()
	provider.mu.Lock()
	provider.signOutErr = appshared.ErrCredentialStoreUnavailable
	provider.mu.Unlock()

	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click sign out (cred failure): %v", err)
	}
	waitUntil(t, tt, func() bool {
		return view.Status().Kind == StatusSignOutFailed && tt.HasText("Retry sign out")
	}, "retry sign out state")

	provider.mu.Lock()
	provider.signOutErr = nil
	provider.mu.Unlock()
	if err := tt.Click("Retry sign out"); err != nil {
		t.Fatalf("click retry sign out: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusDisconnected }, "signed out")

	if len(dispositions) != 4 ||
		dispositions[0] != SignOutRetain ||
		dispositions[1] != SignOutRetain ||
		dispositions[2] != SignOutRetain ||
		dispositions[3] != SignOutRelease {
		t.Fatalf("sign-out dispositions = %v, want [Retain Retain Retain Release]", dispositions)
	}
}

func TestAccountViewResponsiveAndDarkTheme(t *testing.T) {
	provider := &fakeProvider{}
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	for _, tc := range []struct {
		name  string
		dark  bool
		width int
	}{
		{name: "wide-light", dark: false, width: 1280},
		{name: "compact-dark", dark: true, width: 640},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTesterWith(renderAccount(view), tc.width, 800, ui.TesterOptions{Dark: tc.dark})
			btn, ok := tt.AccessByRole(ui.RoleButton, "Connect Microsoft 365 account")
			if !ok {
				t.Fatalf("missing connect button; texts=%q", tt.Texts())
			}
			if btn.Bounds.X+btn.Bounds.W > float32(tc.width) {
				t.Fatalf("connect button overflows %dpx width: %+v", tc.width, btn.Bounds)
			}
		})
	}
}

func TestExchangeEwsAutodiscoverForwardsCredentialsAndSurfacesAuthRequired(t *testing.T) {
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(
		99,
		"alice@rwth-test.invalid",
		"https://mail.rwth-test.invalid",
	).WithSendsCredentials(true)
	provider := &fakeProvider{
		discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
			{Kind: appaccount.DiscoveryConfirmationRequired, Confirmation: confirmation},
			{Kind: appaccount.DiscoveryEndpoint, Endpoint: "https://mail.rwth-test.invalid/EWS/Exchange.asmx"},
		},
	}
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	tt := ui.NewTester(renderAccount(view), 1000, 900)

	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}
	typeInto(t, tt, "Mailbox address", "alice@rwth-test.invalid")
	if err := tt.Click("Basic"); err != nil {
		t.Fatalf("select Basic auth scheme: %v", err)
	}
	if view.ewsForm.Username != "alice@rwth-test.invalid" {
		t.Fatalf("username = %q, want the mailbox address", view.ewsForm.Username)
	}
	// A server that wants DOMAIN\user replaces the default and keeps it.
	typeInto(t, tt, "Username", `RWTH\alice`)
	typeInto(t, tt, "Password", "synthetic-secret")

	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("start discovery with credentials: %v", err)
	}
	waitUntil(t, tt, func() bool {
		_, hasDialog := tt.AccessByRole(ui.RoleDialog, "")
		return hasDialog && tt.HasText("Allow Autodiscover to contact https://mail.rwth-test.invalid with alice@rwth-test.invalid and your sign-in credentials if requested?")
	}, "credential-aware confirmation prompt")

	provider.mu.Lock()
	var startReq appaccount.ExchangeEwsDiscoveryRequest
	if len(provider.discoveryCalls) > 0 {
		startReq = provider.discoveryCalls[0]
	}
	provider.mu.Unlock()
	creds, hasCreds := startReq.Credentials()
	if !hasCreds || creds.AuthScheme() != appaccount.EwsAuthBasic || creds.Username() != `RWTH\alice` || creds.ExposePassword() != "synthetic-secret" {
		t.Fatalf("discovery creds = (%+v, %t), want Basic RWTH\\alice", creds, hasCreds)
	}

	// Approving the destination also approves the endpoint it serves, so the
	// form connects without a second prompt.
	if err := tt.Click("Approve"); err != nil {
		t.Fatalf("approve autodiscover destination: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected to the approved destination")
	provider.mu.Lock()
	req := provider.lastConnectRequest
	provider.mu.Unlock()
	if in, ok := req.ExchangeEws(); !ok || in.Settings().Endpoint() != "https://mail.rwth-test.invalid/EWS/Exchange.asmx" {
		t.Fatalf("connect request = %+v, want the discovered endpoint", req)
	}
}

func TestExchangeEwsAutodiscoverAuthRequiredOpensAdvancedWithGuidance(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrAutodiscoverAuthRequired}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("start discovery without credentials: %v", err)
	}
	waitUntil(t, tt, func() bool {
		return tt.HasText("This server requires your username and password for Autodiscover. Check them above and try again, or enter the HTTPS EWS endpoint under Advanced.")
	}, "auth-required guidance message")
	if !view.ewsForm.AdvancedOpen {
		t.Fatal("an authentication-required failure must open Advanced")
	}
}

func TestPendingCalendarCreationSignOutCopyIsProviderNeutral(t *testing.T) {
	const want = "A calendar event may already exist on the calendar server. Open Calendar and resolve the saved operation before signing out."
	if got := CacheRemovalErrorMessage(appaccount.ErrPendingCalendarEventCreation); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestPermissionReviewRequestsGatedOnAccountCapability(t *testing.T) {
	kinds := []struct {
		name    string
		request appaccount.PermissionRequest
	}{
		{"current", appaccount.PermissionCurrent},
		{"mail read/write", appaccount.PermissionMailReadWrite},
		{"calendar read/write", appaccount.PermissionCalendarReadWrite},
		{"send mail", appaccount.PermissionSendMail},
	}
	accounts := []struct {
		name              string
		provider          appaccount.ProviderKind
		caps              domainaccount.Capabilities
		wantReachProvider bool
	}{
		{"ews without permission review", appaccount.ProviderExchangeEws,
			domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()), false},
		{"graph with permission review", appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities(), true},
	}
	for _, a := range accounts {
		for _, k := range kinds {
			t.Run(a.name+"/"+k.name, func(t *testing.T) {
				acc := syntheticAccount(a.provider, a.caps)
				provider := &fakeProvider{restoreAccount: &acc}
				view := NewView(Options{
					Services: Services{
						Workflow:       appaccount.NewAccountWorkflow(provider),
						SessionFactory: &fakeRemover{},
					},
				})
				tt := ui.NewTester(renderAccount(view), 1000, 800)
				waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")

				view.PreparePermissionReview(k.request)
				if _, pending := view.PendingPermissionReview(); pending != a.wantReachProvider {
					t.Fatalf("pending after Prepare = %v, want %v", pending, a.wantReachProvider)
				}

				// Continue must hold its own gate even when a request is already pending.
				reqCopy := k.request
				view.pendingPermissionReview = &reqCopy
				view.ContinuePermissionReview()
				if !a.wantReachProvider {
					provider.mu.Lock()
					got := provider.lastReauthReq
					provider.mu.Unlock()
					if got != nil {
						t.Fatalf("provider received %v on account without permission review", *got)
					}
					return
				}
				waitUntil(t, tt, func() bool {
					provider.mu.Lock()
					defer provider.mu.Unlock()
					return provider.lastReauthReq != nil
				}, "provider reauthorization request")
			})
		}
	}
}
