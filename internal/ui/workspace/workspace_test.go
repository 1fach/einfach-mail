package workspace

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	uisettings "einfach-mail/internal/ui/settings"
)

type countingSessionOpener struct {
	mu            sync.Mutex
	factory       *appaccount.AccountSessionFactory
	openCalls     atomic.Int32
	fallbackCalls atomic.Int32
	openErr       error
	openStarted   chan struct{}
	openGate      chan struct{}
}

func (o *countingSessionOpener) OpenSession(ctx context.Context, accountID domainshared.AccountID) (*appaccount.AccountSession, error) {
	o.openCalls.Add(1)
	o.mu.Lock()
	started := o.openStarted
	gate := o.openGate
	err := o.openErr
	o.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	return o.factory.OpenSession(ctx, accountID)
}

func (o *countingSessionOpener) RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error {
	o.fallbackCalls.Add(1)
	return o.factory.RemoveAccountCache(ctx, accountID)
}

type testFeaturePane struct {
	name   string
	args   FeatureViewArgs
	closed atomic.Bool
	folder string
	extra  func()
	// handed counts the accounts the workspace gave the pane after a review.
	handed int
}

func (p *testFeaturePane) FolderTitle() string { return p.folder }

func (p *testFeaturePane) BuildNavigation() {
	ui.Column().Key("test-nav-"+p.name).Style(s.Grow(1), s.Padding(8)).Children(func() {
		ui.Text(p.name + " sidebar")
	})
}

func (p *testFeaturePane) BuildContent(_ func() components.NavigationMode) {
	components.Page(components.PageSpec{
		ID:    "test-pane-" + p.name,
		Title: p.name + " Workspace",
	}, func() {
		ui.Text("Session bound to " + p.args.Account.Profile.Label())
		if p.extra != nil {
			p.extra()
		}
		ui.Button("Request write permission").Key("trigger-perm-" + p.name).OnClick(func() {
			if p.name == "Mail" {
				p.args.RequestPermission(appaccount.PermissionMailReadWrite)
			} else {
				p.args.RequestPermission(appaccount.PermissionCalendarReadWrite)
			}
		})
	})
}

func (p *testFeaturePane) Follow()               {}
func (p *testFeaturePane) CanNavigateAway() bool { return true }
func (p *testFeaturePane) Close()                { p.closed.Store(true) }
func (p *testFeaturePane) SetAccount(account appaccount.ConnectedAccount) {
	p.args.Account = account
	p.handed++
}

type workspaceTestCacheFactory struct {
	mu              sync.Mutex
	accountID       domainshared.AccountID
	sessionRemovals int
	removeErr       error
	// pendingSend makes every session report an unresolved send.
	pendingSend atomic.Bool
	// pendingCalendar makes every session report an unresolved event creation.
	pendingCalendar atomic.Bool
	// checkGate, when set, holds the unresolved-send check until it is closed.
	checkGate atomic.Pointer[chan struct{}]
	// checksEnded counts the checks that returned.
	checksEnded atomic.Int32
}

func (f *workspaceTestCacheFactory) OpenForAccount(_ context.Context, accountID domainshared.AccountID) (appaccount.SessionCache, error) {
	return &workspaceTestCache{parent: f, accountID: accountID}, nil
}

func (f *workspaceTestCacheFactory) RemoveForAccount(context.Context, domainshared.AccountID) error {
	return nil
}

type workspaceTestCache struct {
	previewSessionCache
	parent    *workspaceTestCacheFactory
	accountID domainshared.AccountID
}

func (c *workspaceTestCache) LoadPendingSend(ctx context.Context, _ domainshared.AccountID) (domainmail.PendingSend, bool, error) {
	defer c.parent.checksEnded.Add(1)
	if gate := c.parent.checkGate.Load(); gate != nil {
		select {
		case <-*gate:
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
	return domainmail.PendingSend{}, c.parent.pendingSend.Load(), nil
}

func (c *workspaceTestCache) PendingEventCreation(ctx context.Context, account domainshared.AccountID) (domaincalendar.PendingEventCreation, bool, error) {
	if !c.parent.pendingCalendar.Load() {
		return c.previewSessionCache.PendingEventCreation(ctx, account)
	}
	creation := applicationtest.Creation(applicationtest.View(account), "Synthetic event")
	return domaincalendar.UnresolvedEventCreation(creation), true, nil
}

func (c *workspaceTestCache) RemoveAccount(context.Context, domainshared.AccountID) error {
	c.parent.mu.Lock()
	defer c.parent.mu.Unlock()
	c.parent.sessionRemovals++
	return c.parent.removeErr
}

// confirmSignOut presses the Sign out button and then the confirmation's.
func confirmSignOut(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText(removalBodyText) }, "sign-out confirmation")
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm Sign out: %v", err)
	}
}

const removalBodyText = "The saved sign-in, the local mail and calendar, and your signature are removed from this device."

func waitWorkspaceUntil(t *testing.T, tt *ui.Tester, cond func() bool, desc string) {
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

func newConnectedTestWorkspace(t *testing.T, failSignOut bool) (*Workspace, *countingSessionOpener, *workspaceTestCacheFactory, *previewProvider) {
	t.Helper()
	account := previewAccount(PreviewFullAccess)
	provider := &previewProvider{account: account, restores: true}
	workflow := appaccount.NewAccountWorkflow(provider)
	_, found, err := workflow.RestoreAccount(context.Background())
	if err != nil || !found {
		t.Fatalf("restore preview account: found=%v err=%v", found, err)
	}
	cacheFactory := &workspaceTestCacheFactory{accountID: account.Profile.ID()}
	if failSignOut {
		cacheFactory.removeErr = appaccount.ErrPendingMailSend
	}
	appFactory := appaccount.NewAccountSessionFactory(provider, cacheFactory)
	opener := &countingSessionOpener{factory: appFactory}

	w := NewWorkspace(Options{
		Workflow:           workflow,
		SessionFactory:     opener,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		SkipInitialRestore: true,
	})
	w.Account().SetConnectedAccountForPreview(account)
	return w, opener, cacheFactory, provider
}

// waitLaunchSession is needed because the dialog over the launch screen cannot
// close before its session is there.
func waitLaunchSession(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitWorkspaceUntil(t, tt, func() bool {
		button, ok := tt.AccessByRole(ui.RoleButton, "Close settings")
		return ok && !button.Disabled
	}, "Settings that can close")
}

// closeSettingsToMail closes the Settings dialog that covers the launch
// screen. With no pane under it, closing opens Mail.
func closeSettingsToMail(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitLaunchSession(t, tt)
	if err := tt.Click("Close settings"); err != nil {
		t.Fatalf("close Settings: %v", err)
	}
}

func clickScrolling(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	var err error
	for range 12 {
		tt.Frame()
		if err = tt.Click(label); err == nil {
			return
		}
		tt.Scroll(ui.Point{X: 640, Y: 400}, 0, 200)
	}
	t.Fatalf("click %q: %v", label, err)
}

func newMailWorkspace(t *testing.T, width, height float32) (*Workspace, *ui.Tester) {
	t.Helper()
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	w.mailFactory = func(args FeatureViewArgs) FeaturePane { return &testFeaturePane{name: "Mail", args: args} }
	w.calendarFactory = func(args FeatureViewArgs) FeaturePane { return &testFeaturePane{name: "Calendar", args: args} }
	tt := newTester(t, w.Build, width, height)
	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail && tt.HasText("Mail Workspace") }, "Mail pane open")
	return w, tt
}

func TestWorkspaceResponsiveBreakpointsAndDrawer(t *testing.T) {
	w, tt := newMailWorkspace(t, 1280, 800)

	rail, ok := tt.AccessByRole(ui.RoleNavigation, "Destinations")
	if !ok || rail.Bounds.W != components.RailWidth || rail.Bounds.X != 0 {
		t.Fatalf("rail = %+v (ok=%t), want %v wide at the left edge", rail.Bounds, ok, components.RailWidth)
	}
	nav, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation")
	if !ok || nav.Bounds.W != components.ExpandedPaneWidth || nav.Bounds.X != components.RailWidth {
		t.Fatalf("sidebar = %+v (ok=%t), want %v wide beside the rail", nav.Bounds, ok, components.ExpandedPaneWidth)
	}
	for _, label := range []string{"Mail", "Calendar", "Address Book", "Settings"} {
		if _, found := tt.AccessByRole(ui.RoleButton, label); !found {
			t.Fatalf("missing destination button %q", label)
		}
	}
	mail, _ := tt.AccessByRole(ui.RoleButton, "Mail")
	if mail.Current != ui.CurrentPage {
		t.Fatalf("Mail current = %v, want CurrentPage", mail.Current)
	}

	tt.Resize(640, 720)
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); ok {
		t.Fatal("a compact window must not show the sidebar beside the content")
	}
	rail, _ = tt.AccessByRole(ui.RoleNavigation, "Destinations")
	if rail.Bounds.W != components.RailWidth {
		t.Fatalf("compact rail width = %v, want %v", rail.Bounds.W, components.RailWidth)
	}
	if err := tt.Click("Open navigation"); err != nil {
		t.Fatalf("open compact drawer: %v", err)
	}
	drawer, ok := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation")
	if !ok || drawer.Bounds.X < components.RailWidth {
		t.Fatalf("expected the drawer beside the rail, got %+v (ok=%t)", drawer.Bounds, ok)
	}
	if !tt.HasText("Mail sidebar") {
		t.Fatalf("the drawer must hold the pane's navigation; texts %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); ok {
		t.Fatal("Escape should close navigation drawer")
	}
	if !tt.Focused("Open navigation") {
		t.Fatal("closing drawer should restore focus to Open navigation toggle")
	}
	if err := tt.Click("Open navigation"); err != nil {
		t.Fatal(err)
	}
	tt.Resize(1280, 800)
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); ok || w.drawerOpen {
		t.Fatal("a wide window must close the drawer")
	}
}

func TestWorkspaceStartsOnSettingsAccountsWithoutAccountsDestination(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewFullAccess})
	tt := newTester(t, w.Build, 1280, 800)

	if w.Destination() != DestinationSettings {
		t.Fatalf("initial destination = %v, want Settings", w.Destination())
	}
	if got := w.Settings().State().Section(); got != uisettings.SectionAccounts {
		t.Fatalf("initial section = %v, want Accounts", got)
	}
	if !tt.HasText("Einfach Mail Preview") {
		t.Fatalf("expected Accounts body in Settings, texts=%q", tt.Texts())
	}

	if _, ok := tt.AccessByRole(ui.RoleDialog, "Settings"); !ok {
		t.Fatal("Settings must open as a dialog")
	}
	inDialog := map[string]bool{}
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleButton && node.Bounds.W > 0 {
			inDialog[node.Name] = true
		}
	}
	if inDialog["Mail"] || inDialog["Calendar"] {
		t.Fatalf("the rail behind the dialog must be inert, buttons = %v", inDialog)
	}
	for _, label := range []string{"Accounts", "Appearance", "Notifications", "Experimental", "Close settings"} {
		if !inDialog[label] {
			t.Fatalf("missing %q in the dialog, buttons = %v", label, inDialog)
		}
	}
	if section, ok := tt.AccessByRole(ui.RoleButton, "Accounts"); !ok || section.Current != ui.CurrentPage {
		t.Fatalf("Accounts section = %+v (ok=%t), want the current section", section, ok)
	}
}

func TestWorkspaceDestinationShortcutsAndLiveSettingsTheme(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewFullAccess})
	tt := newTester(t, w.Build, 1280, 800)

	waitLaunchSession(t, tt)
	tt.Key(ui.Cmd, ui.Key1)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Cmd+1 Mail")
	tt.Key(ui.Cmd, ui.Key4)
	if w.Destination() != DestinationSettings {
		t.Fatalf("Cmd+4 destination = %v, want Settings", w.Destination())
	}
	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("open Appearance section: %v", err)
	}
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("select Dark in Settings: %v", err)
	}
	if w.Settings().State().Settings().Theme != uisettings.ThemeDark {
		t.Fatalf("theme = %v, want Dark", w.Settings().State().Settings().Theme)
	}

	tt.Key(ui.Cmd, ui.Key1)
	waitWorkspaceUntil(t, tt, func() bool { return w.Destination() == DestinationMail }, "Cmd+1 Mail")
	tt.Key(ui.Cmd, ui.Key2)
	if w.Destination() != DestinationCalendar {
		t.Fatalf("Cmd+2 destination = %v, want Calendar", w.Destination())
	}
	tt.Key(ui.Cmd, ui.Key5)
	if w.Destination() != DestinationCalendar {
		t.Fatalf("Cmd+5 destination = %v, want unchanged Calendar", w.Destination())
	}
}

func TestWorkspaceReusesSingleSessionAcrossMailCalendarAndSignOutRetry(t *testing.T) {
	w, opener, cacheFactory, _ := newConnectedTestWorkspace(t, true)
	var mailPanes, calPanes []*testFeaturePane
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Mail", args: args}
		mailPanes = append(mailPanes, p)
		return p
	}
	w.calendarFactory = func(args FeatureViewArgs) FeaturePane {
		p := &testFeaturePane{name: "Calendar", args: args}
		calPanes = append(calPanes, p)
		return p
	}

	tt := newTester(t, w.Build, 1280, 800)

	closeSettingsToMail(t, tt)
	waitWorkspaceUntil(t, tt, func() bool {
		return w.Destination() == DestinationMail && tt.HasText("Mail Workspace")
	}, "Mail pane open")

	firstSession := w.Session()
	if firstSession == nil {
		t.Fatal("expected non-nil AccountSession after opening Mail")
	}
	if opener.openCalls.Load() != 1 {
		t.Fatalf("openCalls = %d, want 1", opener.openCalls.Load())
	}

	if err := tt.Click("Calendar"); err != nil {
		t.Fatalf("open Calendar: %v", err)
	}
	if w.Destination() != DestinationCalendar || !tt.HasText("Calendar Workspace") {
		t.Fatalf("expected Calendar Workspace, dest=%v texts=%q", w.Destination(), tt.Texts())
	}
	if !mailPanes[0].closed.Load() {
		t.Fatal("expected previous Mail pane Closed on switch to Calendar")
	}
	if w.Session() != firstSession || opener.openCalls.Load() != 1 {
		t.Fatalf("expected shared session reused without reopening (openCalls=%d)", opener.openCalls.Load())
	}

	// Settings was last left on another section.
	w.Settings().State().SetSection(uisettings.SectionExperimental)
	if err := tt.Click("Request write permission"); err != nil {
		t.Fatalf("click request permission: %v", err)
	}
	if w.Destination() != DestinationSettings || w.Settings().State().Section() != uisettings.SectionAccounts {
		t.Fatalf("expected Settings > Accounts on permission request, got %v / %v",
			w.Destination(), w.Settings().State().Section())
	}
	if req, ok := w.Account().PendingPermissionReview(); !ok || req != appaccount.PermissionCalendarReadWrite {
		t.Fatalf("pending permission review = (%v, %v), want CalendarReadWrite", req, ok)
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("cancel permission review: %v", err)
	}

	confirmSignOut(t, tt)
	waitWorkspaceUntil(t, tt, func() bool {
		return tt.HasText(uiaccount.CacheRemovalErrorMessage(appaccount.ErrPendingMailSend))
	}, "pending mail send error on sign-out")
	if w.Session() != firstSession {
		t.Fatal("expected AccountSession retained when sign-out cache removal fails")
	}
	if opener.fallbackCalls.Load() != 0 {
		t.Fatalf("fallback RemoveAccountCache calls = %d, want 0 while session retained", opener.fallbackCalls.Load())
	}

	cacheFactory.mu.Lock()
	cacheFactory.removeErr = nil
	cacheFactory.mu.Unlock()
	confirmSignOut(t, tt)
	waitWorkspaceUntil(t, tt, func() bool {
		return w.Account().Status().Kind == uiaccount.StatusDisconnected && w.Session() == nil
	}, "sign out completed and session released")

	cacheFactory.mu.Lock()
	removals := cacheFactory.sessionRemovals
	cacheFactory.mu.Unlock()
	if removals != 2 {
		t.Fatalf("session cache removals = %d, want 2 (failure + retry)", removals)
	}
}

func TestWorkspaceSessionOpenErrorSurfaceAndStaleGuard(t *testing.T) {
	w, opener, _, _ := newConnectedTestWorkspace(t, false)
	opener.mu.Lock()
	opener.openErr = appshared.ErrCacheMissingEncryptionKey
	opener.mu.Unlock()

	tt := newTester(t, w.Build, 1280, 800)

	tt.Key(ui.Cmd, ui.Key2)
	waitWorkspaceUntil(t, tt, func() bool {
		return w.SessionOpenError() != nil && tt.HasText(uiaccount.CacheOpenErrorMessage(appshared.ErrCacheMissingEncryptionKey))
	}, "session open error surface")

	alert, ok := tt.AccessByRole(ui.RoleAlert, uiaccount.CacheOpenErrorMessage(appshared.ErrCacheMissingEncryptionKey))
	if !ok || alert.Bounds.W == 0 {
		t.Fatalf("expected visible alert InfoBar for cache open error: %+v, ok=%v", alert, ok)
	}
	if w.Destination() != DestinationSettings || w.Settings().State().Section() != uisettings.SectionAccounts {
		t.Fatalf("cache open error should surface in Settings > Accounts, got %v / %v",
			w.Destination(), w.Settings().State().Section())
	}

	// A stale open error must be ignored after the account changes.
	opener.mu.Lock()
	opener.openErr = appshared.ErrCacheInvalidData
	opener.openStarted = make(chan struct{}, 1)
	opener.openGate = make(chan struct{})
	opener.mu.Unlock()

	tt.Key(ui.Cmd, ui.Key1)
	<-opener.openStarted

	otherID, _ := domainshared.NewAccountID("other-account")
	otherProfile, _ := domainaccount.NewProfile(otherID, domainaccount.Identity{
		DisplayName:    "Lin Example",
		MailboxAddress: "lin@example.test",
	}, domainaccount.FullAccessCapabilities())
	w.Account().SetConnectedAccountForPreview(appaccount.ConnectedAccount{
		Profile:      otherProfile,
		ProviderKind: appaccount.ProviderMicrosoftGraph,
	})
	close(opener.openGate)
	time.Sleep(25 * time.Millisecond)
	tt.Frame()

	if w.SessionOpenError() != nil {
		t.Fatalf("stale open error should be discarded after account changed, got %v", w.SessionOpenError())
	}
}

func TestWorkspacePlaceholderPanesAndPreviewScenarios(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scenario PreviewScenario
		dest     Destination
		dark     bool
		wantText string
	}{
		{name: "standard-settings-accounts-light", scenario: PreviewStandard, dest: DestinationSettings, dark: false, wantText: "Einfach Mail Preview"},
		{name: "full-access-mail-dark", scenario: PreviewFullAccess, dest: DestinationMail, dark: true, wantText: "Mail view is not configured."},
		{name: "full-access-calendar-light", scenario: PreviewFullAccess, dest: DestinationCalendar, dark: false, wantText: "Calendar view is not configured."},
		{name: "disconnected-light", scenario: PreviewDisconnected, dest: DestinationSettings, dark: false, wantText: "Work, school or Outlook.com"},
		{name: "exchange-form-dark", scenario: PreviewExchangeForm, dest: DestinationSettings, dark: true, wantText: "Mail server (optional)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := NewPreviewWorkspace(PreviewOptions{
				Scenario:           tc.scenario,
				InitialDestination: tc.dest,
			})
			tt := newTester(t, w.Build, 1280, 800, ui.TesterOptions{Dark: tc.dark})
			if !tt.HasText(tc.wantText) {
				t.Fatalf("expected %q in preview texts=%q", tc.wantText, tt.Texts())
			}
		})
	}
}

func TestWorkspaceDrawsEveryMenuInTheWindow(t *testing.T) {
	w := NewPreviewWorkspace(PreviewOptions{Scenario: PreviewExchangeForm})
	tt := newTester(t, w.Build, 1280, 800)
	field, ok := tt.AccessByRole(ui.RoleTextField, "Mailbox address")
	if !ok {
		t.Fatalf("missing the mailbox field; texts %q", tt.Texts())
	}
	tt.RightClickAt(center(field.Bounds))
	tt.Frame()
	if !slices.ContainsFunc(tt.AccessAll(), func(info ui.AccessInfo) bool { return info.Role == ui.RoleMenu }) {
		t.Fatal("the field's editing menu is not drawn in the window, with the app theme")
	}
}

func TestAnUnresolvedSendBlocksSignOutOnTheCardBeforeAnyConfirmation(t *testing.T) {
	w, _, cacheFactory, _ := newConnectedTestWorkspace(t, false)
	cacheFactory.pendingSend.Store(true)
	tt := newTester(t, w.Build, 1280, 800)
	waitLaunchSession(t, tt)

	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool {
		return tt.HasText(uiaccount.CacheRemovalErrorMessage(appaccount.ErrPendingMailSend))
	}, "the block")
	if tt.HasText(removalBodyText) {
		t.Error("a confirmation opened although a send is unresolved")
	}
	cacheFactory.mu.Lock()
	removals := cacheFactory.sessionRemovals
	cacheFactory.mu.Unlock()
	if removals != 0 || w.Account().Status().Kind != uiaccount.StatusConnected {
		t.Errorf("sign-out went ahead: removals %d, status %v", removals, w.Account().Status().Kind)
	}
}

func TestACacheThatCannotOpenIsSaidInTheAccountCard(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	tt := newTester(t, w.Build, 1280, 800)
	waitLaunchSession(t, tt)
	w.commit(func() { w.sessionOpenErr = appshared.ErrCacheMissingEncryptionKey })
	tt.Frame()

	message := uiaccount.CacheOpenErrorMessage(appshared.ErrCacheMissingEncryptionKey)
	card, ok := tt.AccessByRole(ui.RoleGroup, "Einfach Mail Preview")
	if !ok {
		t.Fatalf("no account card; texts %q", tt.Texts())
	}
	at, found := tt.Find(message)
	if !found || at.Y < card.Bounds.Y || at.Y+at.H > card.Bounds.Y+card.Bounds.H {
		t.Errorf("the message is not inside the account card: %+v in %+v (found=%v)", at, card.Bounds, found)
	}
}

func TestClosingSettingsClosesAnOpenSignOutConfirmation(t *testing.T) {
	w, _, _, _ := newConnectedTestWorkspace(t, false)
	tt := newTester(t, w.Build, 1280, 800)
	waitLaunchSession(t, tt)
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, tt, func() bool { return tt.HasText(removalBodyText) }, "confirmation")

	w.commit(func() { w.destination = DestinationMail })
	w.NavigateTo(DestinationSettings)
	tt.Frame()
	if tt.HasText(removalBodyText) {
		t.Error("Settings opened again with the confirmation of the last time")
	}
}

func TestClosingSettingsDuringTheCheckLeavesNoConfirmationForLater(t *testing.T) {
	w, _, cacheFactory, _ := newConnectedTestWorkspace(t, false)
	gate := make(chan struct{})
	cacheFactory.checkGate.Store(&gate)
	tt := newTester(t, w.Build, 1280, 800)
	waitLaunchSession(t, tt)
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}

	w.commit(func() { w.destination = DestinationMail })
	close(gate)
	waitWorkspaceUntil(t, tt, func() bool { return cacheFactory.checksEnded.Load() > 0 }, "the check to end")
	marker := make(chan struct{})
	w.postUI(func() { close(marker) })
	waitWorkspaceUntil(t, tt, func() bool {
		select {
		case <-marker:
			return true
		default:
			return false
		}
	}, "the result of the check to be applied")
	w.NavigateTo(DestinationSettings)
	tt.Frame()
	if tt.HasText(removalBodyText) {
		t.Error("a confirmation opened by itself after Settings was closed and shown again")
	}
}

func TestSwitchingSectionDuringTheCheckLeavesNoConfirmationForLater(t *testing.T) {
	w, _, cacheFactory, _ := newConnectedTestWorkspace(t, false)
	gate := make(chan struct{})
	cacheFactory.checkGate.Store(&gate)
	tt := newTester(t, w.Build, 1280, 800)
	waitLaunchSession(t, tt)
	if err := tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}

	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("click Appearance: %v", err)
	}
	close(gate)
	waitWorkspaceUntil(t, tt, func() bool { return cacheFactory.checksEnded.Load() > 0 }, "the check to end")
	marker := make(chan struct{})
	w.postUI(func() { close(marker) })
	waitWorkspaceUntil(t, tt, func() bool {
		select {
		case <-marker:
			return true
		default:
			return false
		}
	}, "the result of the check to be applied")
	if err := tt.Click("Accounts"); err != nil {
		t.Fatalf("click Accounts: %v", err)
	}
	tt.Frame()
	if tt.HasText(removalBodyText) {
		t.Error("a confirmation opened by itself after another section was shown and Accounts came back")
	}
}
