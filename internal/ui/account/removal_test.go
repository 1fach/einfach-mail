package account

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

// removalFixture is a connected account whose sign-out the test can watch.
type removalFixture struct {
	tt       *ui.Tester
	view     *View
	provider *fakeProvider
	remover  *fakeRemover
}

func (f *removalFixture) removals() int {
	f.remover.mu.Lock()
	defer f.remover.mu.Unlock()
	return len(f.remover.removed)
}

func newRemovalFixture(t *testing.T, hooks Hooks) *removalFixture {
	t.Helper()
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	id := acc.Profile.ID()
	provider := &fakeProvider{restoreAccount: &acc, savedID: &id}
	remover := &fakeRemover{}
	view := NewView(Options{
		Services: Services{Workflow: appaccount.NewAccountWorkflow(provider), SessionFactory: remover},
		Hooks:    hooks,
	})
	tt := newTester(t, renderAccount(view), 1000, 800)
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")
	return &removalFixture{tt: tt, view: view, provider: provider, remover: remover}
}

func (f *removalFixture) open(t *testing.T) {
	t.Helper()
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitUntil(t, f.tt, func() bool { return f.tt.HasText(removalBody) }, "confirmation")
}

func (f *removalFixture) assertNothingRemoved(t *testing.T) {
	t.Helper()
	f.tt.Frame()
	if f.view.Status().Kind != StatusConnected || f.removals() != 0 || f.provider.signOutCount.Load() != 0 {
		t.Fatalf("something was removed: status %v, cache removals %d, credential removals %d",
			f.view.Status().Kind, f.removals(), f.provider.signOutCount.Load())
	}
}

func TestOneClickOnSignOutRemovesNothingAndAsksFirst(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	f.assertNothingRemoved(t)
	if !f.tt.HasText("Sign out of Ada Example?") {
		t.Errorf("the question does not name the account: %q", f.tt.Texts())
	}
}

func TestTheConfirmationIsADialogNamedByItsQuestionWithCancelFocused(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	if _, ok := f.tt.AccessByRole(ui.RoleAlertDialog, "Sign out of Ada Example?"); !ok {
		t.Errorf("no alert dialog named by its question: %+v", f.tt.AccessAll())
	}
	if !f.tt.Focused("Cancel") {
		t.Error("Cancel does not have the focus when the dialog opens")
	}
}

func TestCancelEscapeAndAClickOutsideChangeNothingAndReturnTheFocus(t *testing.T) {
	for name, dismiss := range map[string]func(*removalFixture){
		"cancel": func(f *removalFixture) {
			if err := f.tt.Click("Cancel"); err != nil {
				t.Fatalf("click Cancel: %v", err)
			}
		},
		"escape":  func(f *removalFixture) { f.tt.Key(0, ui.KeyEscape) },
		"outside": func(f *removalFixture) { f.tt.ClickAt(ui.Point{X: 4, Y: 4}) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t, Hooks{})
			if err := f.tt.Focus("Sign out"); err != nil {
				t.Fatalf("focus Sign out: %v", err)
			}
			f.open(t)
			dismiss(f)
			waitUntil(t, f.tt, func() bool { return !f.tt.HasText(removalBody) }, "dialog closed")
			f.assertNothingRemoved(t)
			if !f.tt.Focused("Sign out") {
				t.Error("the focus did not return to the Sign out button")
			}
		})
	}
}

func TestConfirmingSignsOutOnceHoweverOftenItIsPressed(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	for range 3 {
		_ = f.tt.Click("Sign out")
	}
	waitUntil(t, f.tt, func() bool { return f.view.Status().Kind == StatusDisconnected }, "signed out")
	if got := f.removals(); got != 1 {
		t.Errorf("cache removals = %d, want 1", got)
	}
	if got := f.provider.signOutCount.Load(); got != 1 {
		t.Errorf("credential removals = %d, want 1", got)
	}
}

func TestAnUnresolvedSendBlocksSignOutOnTheCardAndOpensNoDialog(t *testing.T) {
	f := newRemovalFixture(t, Hooks{SignOutBlock: func() func(context.Context) error {
		return func(context.Context) error { return appaccount.ErrPendingMailSend }
	}})
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	message := CacheRemovalErrorMessage(appaccount.ErrPendingMailSend)
	waitUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the block")
	if f.tt.HasText(removalBody) {
		t.Error("a confirmation opened although a send is unresolved")
	}
	f.assertNothingRemoved(t)
}

func TestASendThatBecomesUnresolvedWhileTheDialogIsOpenStillBlocksConfirming(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	f.remover.mu.Lock()
	f.remover.err = appaccount.ErrPendingMailSend
	f.remover.mu.Unlock()
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	message := CacheRemovalErrorMessage(appaccount.ErrPendingMailSend)
	waitUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the refusal")
	if f.view.Status().Kind != StatusConnected || f.provider.signOutCount.Load() != 0 {
		t.Errorf("the account was signed out although the removal refused: status %v", f.view.Status().Kind)
	}
}

func TestRemoveSavedSignInAsksFirstWithTheSameQuestionBody(t *testing.T) {
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	id := acc.Profile.ID()
	provider := &fakeProvider{restoreErr: appaccount.ErrSignInExpired, savedID: &id}
	remover := &fakeRemover{}
	view := NewView(Options{Services: Services{
		Workflow: appaccount.NewAccountWorkflow(provider), SessionFactory: remover,
	}})
	tt := newTester(t, renderAccount(view), 1000, 800)
	waitUntil(t, tt, func() bool { return tt.HasText("Remove saved sign-in") }, "restore failure")

	if err := tt.Click("Remove saved sign-in"); err != nil {
		t.Fatalf("click Remove saved sign-in: %v", err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText(removalBody) }, "confirmation")
	if !tt.HasText("Remove the saved sign-in?") {
		t.Errorf("wrong question: %q", tt.Texts())
	}
	remover.mu.Lock()
	removed := len(remover.removed)
	remover.mu.Unlock()
	if removed != 0 || view.Status().Kind != StatusFailed {
		t.Fatalf("one click removed something: removals %d, status %v", removed, view.Status().Kind)
	}
	if err := tt.Click("Remove"); err != nil {
		t.Fatalf("confirm Remove: %v", err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusDisconnected }, "removed")
}

func TestThereIsNoPermanentSignOutWarning(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	if f.tt.HasText("Signing out removes") {
		t.Errorf("the warning row is still there: %q", f.tt.Texts())
	}
}

func TestTheConfirmationActionReadsAtFourAndAHalfToOneInBothAppearances(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		if got := theme.ContrastRatio(p.Danger.Base, p.DangerSoft.Over(p.Card)); got < 4.5 {
			t.Errorf("dark=%v: red on its fill has contrast %.2f, want at least 4.5", dark, got)
		}
	}
}

func TestTheConfirmationClosesWhenTheAccountIsNoLongerThere(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	f.view.commit(func() { f.view.status = Status{Kind: StatusDisconnected} })
	f.tt.Frame()
	if f.tt.HasText(removalBody) {
		t.Error("the confirmation stays open for an account that is gone")
	}
}

func TestTheOldBlockLineGoesWhenTheConfirmationOpens(t *testing.T) {
	var blocked atomic.Bool
	blocked.Store(true)
	f := newRemovalFixture(t, Hooks{SignOutBlock: func() func(context.Context) error {
		return func(context.Context) error {
			if blocked.Load() {
				return appaccount.ErrPendingMailSend
			}
			return nil
		}
	}})
	message := CacheRemovalErrorMessage(appaccount.ErrPendingMailSend)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the block")

	blocked.Store(false)
	f.open(t)
	if f.tt.HasText(message) {
		t.Error("the old block line stays next to the confirmation")
	}
	if err := f.tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	f.tt.Frame()
	if f.tt.HasText(message) {
		t.Error("the old block line is back after Cancel")
	}
}

func TestACheckThatEndsAfterSettingsClosedOpensNoConfirmation(t *testing.T) {
	gate := make(chan struct{})
	f := newRemovalFixture(t, Hooks{SignOutBlock: func() func(context.Context) error {
		return func(context.Context) error { <-gate; return nil }
	}})
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	f.view.DeclineRemoval()
	close(gate)
	waitUntil(t, f.tt, func() bool { return !f.view.busy }, "the check to end")
	if f.tt.HasText(removalBody) || f.view.removal.kind != removalNone {
		t.Error("a confirmation opened after the person had left")
	}
}

func TestAnEscapedConfirmationDoesNotComeBackAtTheNextChange(t *testing.T) {
	f := newRemovalFixture(t, Hooks{})
	f.open(t)
	f.tt.Key(0, ui.KeyEscape)
	waitUntil(t, f.tt, func() bool { return !f.tt.HasText(removalBody) }, "dialog closed")
	f.view.SetWorkspaceOpening(true)
	f.view.SetWorkspaceOpening(false)
	f.tt.Frame()
	if f.tt.HasText(removalBody) || f.view.removal.kind != removalNone {
		t.Error("the confirmation came back after Escape")
	}
}

func TestSignOutIsNotRequestedWhereItCannotRun(t *testing.T) {
	for name, change := range map[string]func(v *View){
		"a connected account":        nil,
		"while another removal runs": func(v *View) { v.busy = true },
		"while the workspace opens":  func(v *View) { v.workspaceOpening = true },
		"while signing out":          func(v *View) { v.status = Status{Kind: StatusSigningOut} },
		"with nothing saved":         func(v *View) { v.status = Status{Kind: StatusDisconnected} },
	} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			f := newRemovalFixture(t, Hooks{OnSignOutRequest: func() { requests.Add(1) }})
			if change != nil {
				f.view.commit(func() { change(f.view) })
			}
			f.view.RequestSignOut()
			want := int32(0)
			if change == nil {
				want = 1
			}
			if got := requests.Load(); got != want {
				t.Errorf("%d requests, want %d", got, want)
			}
		})
	}
}

const unsavedNotice = "The message you are writing is closed and not saved."

func TestTheConfirmationSaysAnUnsavedMessageIsClosedAndFollowsTheState(t *testing.T) {
	unsaved := ui.NewSignal(false)
	f := newRemovalFixture(t, Hooks{UnsavedInput: unsaved.Get})
	f.open(t)
	if f.tt.HasText(unsavedNotice) {
		t.Fatal("the notice is shown with nothing unsaved")
	}
	unsaved.Set(true)
	f.tt.Frame()
	if !f.tt.HasText(unsavedNotice) || !f.tt.HasText(removalBody) {
		t.Errorf("the notice does not join the text once input is unsaved: %q", f.tt.Texts())
	}
	unsaved.Set(false)
	f.tt.Frame()
	if f.tt.HasText(unsavedNotice) {
		t.Error("the notice stays after the message was saved or closed")
	}
	f.assertNothingRemoved(t)
}

func TestTheConfirmationOpensWithTheNoticeWhenInputIsAlreadyUnsaved(t *testing.T) {
	f := newRemovalFixture(t, Hooks{UnsavedInput: func() bool { return true }})
	f.open(t)
	if !f.tt.HasText(unsavedNotice) {
		t.Errorf("no notice: %q", f.tt.Texts())
	}
}

// signOutProbe is a SignOutBlock whose check answers with blocked, and a
// OnSignOutRequest that records how often the panes were told to close.
type signOutProbe struct {
	blocked atomic.Pointer[error]
	checks  atomic.Int32
	closed  atomic.Int32
}

func (p *signOutProbe) hooks() Hooks {
	return Hooks{
		SignOutBlock: func() func(context.Context) error {
			return func(context.Context) error {
				p.checks.Add(1)
				if err := p.blocked.Load(); err != nil {
					return *err
				}
				return nil
			}
		},
		OnSignOutRequest: func() { p.closed.Add(1) },
	}
}

func (p *signOutProbe) block(err error) { p.blocked.Store(&err) }

func TestAnUnresolvedWriteFoundAtTheConfirmationClosesNothing(t *testing.T) {
	for _, blocked := range []error{appaccount.ErrPendingMailSend, appaccount.ErrPendingCalendarEventCreation} {
		t.Run(blocked.Error(), func(t *testing.T) {
			probe := &signOutProbe{}
			f := newRemovalFixture(t, probe.hooks())
			f.open(t)
			probe.block(blocked)

			if err := f.tt.Click("Sign out"); err != nil {
				t.Fatalf("confirm: %v", err)
			}
			message := CacheRemovalErrorMessage(blocked)
			waitUntil(t, f.tt, func() bool { return f.tt.HasText(message) }, "the refusal")
			if got := probe.closed.Load(); got != 0 {
				t.Errorf("the panes were told to close %d times although the sign-out was refused", got)
			}
			if f.view.busy {
				t.Error("the view stays busy after the refusal")
			}
			f.assertNothingRemoved(t)
			if err := f.tt.Click("Sign out"); err != nil {
				t.Errorf("the card cannot ask again after a refusal: %v", err)
			}
		})
	}
}

func TestTheCheckEndsBeforeThePanesAreToldToClose(t *testing.T) {
	gate := make(chan struct{})
	var order []string
	var mu sync.Mutex
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, what)
	}
	var checks atomic.Int32
	f := newRemovalFixture(t, Hooks{
		SignOutBlock: func() func(context.Context) error {
			return func(context.Context) error {
				if checks.Add(1) == 2 {
					<-gate
					note("check")
				}
				return nil
			}
		},
		OnSignOutRequest: func() { note("close") },
	})
	f.open(t)
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	waitUntil(t, f.tt, func() bool { return checks.Load() == 2 }, "the check at the confirmation")
	mu.Lock()
	early := len(order)
	mu.Unlock()
	if early != 0 {
		t.Fatalf("the panes were told to close while the check was running: %v", order)
	}
	close(gate)
	waitUntil(t, f.tt, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) == 2
	}, "the close")
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "check" || order[1] != "close" {
		t.Errorf("order = %v, want the check and then the close", order)
	}
}

func TestPressingConfirmAgainDuringTheCheckSignsOutOnce(t *testing.T) {
	gate := make(chan struct{})
	var checks atomic.Int32
	f := newRemovalFixture(t, Hooks{SignOutBlock: func() func(context.Context) error {
		return func(context.Context) error {
			if checks.Add(1) == 2 {
				<-gate
			}
			return nil
		}
	}})
	f.open(t)
	for range 3 {
		_ = f.tt.Click("Sign out")
	}
	close(gate)
	waitUntil(t, f.tt, func() bool { return f.view.Status().Kind == StatusDisconnected }, "signed out")
	if got := f.removals(); got != 1 {
		t.Errorf("cache removals = %d, want 1", got)
	}
}
