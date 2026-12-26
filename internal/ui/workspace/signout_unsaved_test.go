package workspace

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
)

// The Mail pane the app builds is what the sign-out confirmation asks.
var (
	_ UnsavedInputReporter = (*uimail.View)(nil)
	_ KeptInputReporter    = (*uimail.View)(nil)
)

const (
	unsavedNoticeText = "The message you are writing is closed and not saved."
	// keptNoticeText is the window-close question, which a quit answers by keeping
	// the message for the next start.
	keptNoticeText = "The message you are writing is kept on this computer. Einfach Mail offers it again when it starts."
)

// composingPane is a Mail pane that reports unsaved input as the test sets it.
// It keeps the state in a plain field, as the Mail pane does, so only the
// pane's Follow tells a binding that it changed.
type composingPane struct {
	*testFeaturePane
	unsaved bool
	// keeps is whether the pane's recovery holds the unsaved message.
	keeps bool
	rev   components.Revision
	// forgotten is when the pane was told to remove the message it keeps, and
	// closedAtForget says whether it was still open then.
	forgotten      atomic.Int32
	closedAtForget atomic.Bool
}

func (p *composingPane) ForgetComposerRecovery() {
	p.forgotten.Add(1)
	p.closedAtForget.Store(p.closed.Load())
}

func (p *composingPane) Follow()                    { p.rev.Follow() }
func (p *composingPane) HasUnsavedComposer() bool   { return p.unsaved }
func (p *composingPane) KeepsUnsavedComposer() bool { return p.keeps }

func (p *composingPane) setKeeps(keeps bool) {
	p.keeps = keeps
	p.rev.Bump()
}

func (p *composingPane) setUnsaved(unsaved bool) {
	p.unsaved = unsaved
	p.rev.Bump()
}

type signOutFixture struct {
	w            *Workspace
	tt           *ui.Tester
	cacheFactory *workspaceTestCacheFactory
	pane         *composingPane
}

func newSignOutFixture(t *testing.T) *signOutFixture {
	t.Helper()
	w, _, cacheFactory, _ := newConnectedTestWorkspace(t, false)
	f := &signOutFixture{w: w, cacheFactory: cacheFactory}
	w.mailFactory = func(args FeatureViewArgs) FeaturePane {
		f.pane = &composingPane{
			testFeaturePane: &testFeaturePane{name: "Mail", args: args},
			keeps:           true,
		}
		return f.pane
	}
	f.tt = newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.activePane != nil }, "Mail pane open")
	w.NavigateTo(DestinationSettings)
	f.tt.Frame()
	return f
}

func (f *signOutFixture) askSignOut(t *testing.T) {
	t.Helper()
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(removalBodyText) }, "sign-out confirmation")
}

func (f *signOutFixture) removals() int {
	f.cacheFactory.mu.Lock()
	defer f.cacheFactory.mu.Unlock()
	return f.cacheFactory.sessionRemovals
}

func TestTheSignOutConfirmationNamesAnUnsavedMessageOnlyWhileThereIsOne(t *testing.T) {
	f := newSignOutFixture(t)
	f.askSignOut(t)
	if f.tt.HasText(unsavedNoticeText) {
		t.Fatal("the notice is shown with nothing unsaved")
	}
	f.pane.setUnsaved(true)
	f.tt.Frame()
	if !f.tt.HasText(unsavedNoticeText) {
		t.Errorf("the notice did not follow the composer: %q", f.tt.Texts())
	}
	f.pane.setUnsaved(false)
	f.tt.Frame()
	if f.tt.HasText(unsavedNoticeText) {
		t.Error("the notice stayed after the message was saved")
	}
}

func TestAWriteMadeUnresolvedWhileTheDialogIsOpenRefusesBeforeAnyPaneCloses(t *testing.T) {
	for name, block := range map[string]struct {
		set func(*workspaceTestCacheFactory)
		err error
	}{
		"send":     {func(c *workspaceTestCacheFactory) { c.pendingSend.Store(true) }, appaccount.ErrPendingMailSend},
		"calendar": {func(c *workspaceTestCacheFactory) { c.pendingCalendar.Store(true) }, appaccount.ErrPendingCalendarEventCreation},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignOutFixture(t)
			pane := f.pane
			f.askSignOut(t)
			f.pane.setUnsaved(true)
			block.set(f.cacheFactory)

			if err := f.tt.Click("Sign out"); err != nil {
				t.Fatalf("confirm: %v", err)
			}
			message := uiaccount.CacheRemovalErrorMessage(block.err)
			waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the refusal")
			if pane.closed.Load() || f.w.activePane != FeaturePane(pane) {
				t.Error("the pane was closed although the sign-out was refused")
			}
			if f.removals() != 0 || f.w.Account().Status().Kind != uiaccount.StatusConnected {
				t.Errorf("sign-out went ahead: removals %d, status %v", f.removals(), f.w.Account().Status().Kind)
			}
			if f.w.Session() == nil {
				t.Error("the session was released")
			}
		})
	}
}

func TestAnUnresolvedCalendarCreationBlocksSignOutOnTheCardBeforeAnyConfirmation(t *testing.T) {
	f := newSignOutFixture(t)
	f.cacheFactory.pendingCalendar.Store(true)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	message := uiaccount.CacheRemovalErrorMessage(appaccount.ErrPendingCalendarEventCreation)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the block")
	if f.tt.HasText(removalBodyText) {
		t.Error("a confirmation opened although an event creation is unresolved")
	}
	if f.pane.closed.Load() {
		t.Error("the pane was closed")
	}
}

func TestAConfirmedSignOutClosesThePaneOnceTheCheckPassed(t *testing.T) {
	f := newSignOutFixture(t)
	pane := f.pane
	f.askSignOut(t)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool { return f.removals() == 1 }, "the cache removal")
	if !pane.closed.Load() {
		t.Error("the pane was not closed by the sign-out")
	}
}

func TestAConfirmedSignOutTellsThePaneToForgetItsKeptMessageBeforeClosing(t *testing.T) {
	f := newSignOutFixture(t)
	pane := f.pane
	f.askSignOut(t)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool { return f.removals() == 1 }, "the cache removal")
	if got := pane.forgotten.Load(); got != 1 {
		t.Fatalf("forget calls = %d, want one", got)
	}
	if pane.closedAtForget.Load() {
		t.Error("the pane was already closed when it was told to forget")
	}
}

func TestARefusedSignOutKeepsTheMessageTheCacheHolds(t *testing.T) {
	f := newSignOutFixture(t)
	f.cacheFactory.pendingSend.Store(true)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	message := uiaccount.CacheRemovalErrorMessage(appaccount.ErrPendingMailSend)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the block")
	if got := f.pane.forgotten.Load(); got != 0 {
		t.Fatalf("forget calls = %d after a sign-out that never began, want none", got)
	}
}

func TestAQuitClosesThePaneWithoutForgettingItsKeptMessage(t *testing.T) {
	f := newSignOutFixture(t)
	f.pane.setUnsaved(true)
	f.w.Close()
	if !f.pane.closed.Load() {
		t.Fatal("the quit did not close the pane")
	}
	if got := f.pane.forgotten.Load(); got != 0 {
		t.Fatalf("forget calls = %d on a quit, want none: the message is kept for the next start", got)
	}
}
