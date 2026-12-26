package workspace

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
)

// Each Mail and Calendar pane holds a cache handle of its own, so a pane that
// outlives its session shows up as a handle that blocks the removal.
type keptPairFixture struct {
	t         *testing.T
	w         *Workspace
	tt        *ui.Tester
	caches    *leaseCacheFactory
	mails     []*heldPane
	calendars []*heldPane
}

func newKeptPairFixture(t *testing.T) *keptPairFixture {
	t.Helper()
	return newPairFixture(t, DestinationAddressBook)
}

func newPairFixture(t *testing.T, dest Destination) *keptPairFixture {
	t.Helper()
	w, _, caches, _ := newLeaseWorkspace(t)
	f := &keptPairFixture{t: t, w: w, caches: caches}
	w.mailFactory = f.holder("Mail", &f.mails)
	w.calendarFactory = f.holder("Calendar", &f.calendars)
	f.tt = newTester(t, w.Build, 1280, 800)
	closeSettingsToMail(t, f.tt)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.activePane != nil }, "Mail pane open")
	w.NavigateTo(DestinationCalendar)
	waitWorkspaceUntil(t, f.tt, func() bool { return w.Destination() == DestinationCalendar && len(w.kept) == 1 }, "Calendar open, Mail kept")
	if dest != DestinationCalendar {
		w.NavigateTo(dest)
		kept := 1
		if dest == DestinationAddressBook {
			kept = 2
		}
		waitWorkspaceUntil(t, f.tt, func() bool {
			return w.pageDest == dest && w.activePane != nil && len(w.kept) == kept
		}, "destination open with its hidden panes")
	}
	return f
}

func (f *keptPairFixture) holder(name string, panes *[]*heldPane) func(FeatureViewArgs) FeaturePane {
	return func(args FeatureViewArgs) FeaturePane {
		lease, err := f.caches.OpenForAccount(context.Background(), args.Account.Profile.ID())
		if err != nil {
			f.t.Fatalf("open the %s pane's handle: %v", name, err)
		}
		pane := &heldPane{testFeaturePane: &testFeaturePane{name: name, args: args}, lease: lease}
		*panes = append(*panes, pane)
		return pane
	}
}

// UnsavedComposerEdit reports an edit while the pane holds a message, as the Mail
// pane does for the update restart guard.
func (p *heldPane) UnsavedComposerEdit() (uimail.ComposerEdit, bool) {
	return uimail.ComposerEdit{}, p.unsaved
}

func (f *keptPairFixture) mail() *heldPane     { return f.mails[0] }
func (f *keptPairFixture) calendar() *heldPane { return f.calendars[0] }

// askCloseWindow opens the window's close question and requires it to say notice.
func (f *keptPairFixture) askCloseWindow(notice string) {
	f.t.Helper()
	f.w.AskWindowClose()
	f.tt.Frame()
	dlg, ok := f.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
	if !ok {
		f.t.Fatalf("missing %q alert dialog; texts=%q", windowCloseHeadingText, f.tt.Texts())
	}
	if dlg.Description != notice {
		f.t.Errorf("dialog description = %q, want %q", dlg.Description, notice)
	}
	if !f.tt.HasText(notice) {
		f.t.Errorf("dialog missing notice %q; texts=%q", notice, f.tt.Texts())
	}
}

func TestMailAndCalendarBothStayHiddenThroughAddressBook(t *testing.T) {
	f := newKeptPairFixture(t)
	if f.mail().hides != 1 || f.calendar().hides != 1 || f.mail().closed.Load() || f.calendar().closed.Load() {
		t.Fatalf("mail hides %d, calendar hides %d: a pane was not kept", f.mail().hides, f.calendar().hides)
	}

	f.w.NavigateTo(DestinationCalendar)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.activePane == FeaturePane(f.calendar()) }, "Calendar back")
	if f.calendar().shows != 1 || len(f.w.kept) != 1 || f.w.kept[DestinationMail] == nil {
		t.Errorf("calendar shows %d, kept %d: Mail should stay hidden alone", f.calendar().shows, len(f.w.kept))
	}

	f.w.NavigateTo(DestinationMail)
	waitWorkspaceUntil(t, f.tt, func() bool { return f.w.activePane == FeaturePane(f.mail()) }, "Mail back")
	if f.mail().shows != 1 || f.calendar().hides != 2 || len(f.w.kept) != 1 || f.w.kept[DestinationCalendar] == nil {
		t.Errorf("mail shows %d, calendar hides %d, kept %d: Calendar should be hidden again", f.mail().shows, f.calendar().hides, len(f.w.kept))
	}
	if len(f.mails) != 1 || len(f.calendars) != 1 {
		t.Errorf("a pane was built again: mail %d, calendar %d", len(f.mails), len(f.calendars))
	}
}

func TestTheRestartGuardSeesAnUnsavedMessageWhileMailAndCalendarAreBothHidden(t *testing.T) {
	f := newKeptPairFixture(t)
	if edits := f.w.UnsavedComposerEdits(); len(edits) != 0 {
		t.Fatalf("%d edits with nothing unsaved", len(edits))
	}
	f.mail().setUnsaved(true)
	if edits := f.w.UnsavedComposerEdits(); len(edits) != 1 {
		t.Fatalf("the restart guard saw %d edits, want the hidden message's", len(edits))
	}
}

func TestClosingTheWindowNamesAHiddenEventAndCancelKeepsIt(t *testing.T) {
	f := newKeptPairFixture(t)
	closeCalls := 0
	f.w.controls.Close = func() { closeCalls++ }
	f.calendar().setUnsaved(true)

	if !f.w.ShouldConfirmWindowClose() {
		t.Fatal("a hidden unsaved event should require close confirmation")
	}
	f.askCloseWindow(components.UnsavedEventNotice)

	if err := f.tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	f.tt.Advance(500 * time.Millisecond)
	f.tt.Frame()
	if f.tt.HasText(windowCloseHeadingText) || closeCalls != 0 {
		t.Fatalf("Cancel left the question open or closed the window %d times", closeCalls)
	}
	if f.calendar().closed.Load() || len(f.w.kept) != 2 || !f.calendar().unsaved {
		t.Errorf("Cancel dropped the hidden event: closed %v, kept %d, unsaved %v", f.calendar().closed.Load(), len(f.w.kept), f.calendar().unsaved)
	}
}

func TestClosingTheWindowNamesTheMessageAndTheEventWhenBothHoldInput(t *testing.T) {
	f := newKeptPairFixture(t)
	f.mail().setUnsaved(true)
	f.calendar().setUnsaved(true)

	f.askCloseWindow(components.UnsavedMailAndEventNotice)
	if err := f.tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	f.tt.Advance(500 * time.Millisecond)
	f.tt.Frame()
	if f.mail().closed.Load() || f.calendar().closed.Load() || !f.mail().unsaved || !f.calendar().unsaved {
		t.Errorf("Cancel dropped input: mail closed %v, calendar closed %v", f.mail().closed.Load(), f.calendar().closed.Load())
	}

	// Once the message is saved, the question names the event alone.
	f.askCloseWindow(components.UnsavedMailAndEventNotice)
	f.mail().setUnsaved(false)
	waitWorkspaceUntil(t, f.tt, func() bool {
		dlg, ok := f.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
		return ok && dlg.Description == components.UnsavedEventNotice
	}, "the question to name the event alone")
}

func TestSignOutNamesAHiddenEventAndRemovesBothHiddenPanesCache(t *testing.T) {
	f := newKeptPairFixture(t)
	f.calendar().setUnsaved(true)
	f.w.NavigateTo(DestinationSettings)
	f.tt.Frame()

	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.tt.HasText(removalBodyText) && f.tt.HasText(components.UnsavedEventNotice)
	}, "the sign-out question with the event notice")
	if f.tt.HasText(components.UnsavedMessageNotice) {
		t.Error("sign-out names a message for a hidden event")
	}
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.w.Account().Status().Kind == uiaccount.StatusDisconnected || f.w.Account().CacheRemovalError() != nil
	}, "the sign-out outcome")

	if err := f.w.Account().CacheRemovalError(); err != nil {
		t.Fatalf("the removal failed: %v", err)
	}
	if !f.mail().closed.Load() || !f.calendar().closed.Load() || len(f.w.kept) != 0 || f.w.Session() != nil {
		t.Errorf("a pane or the session outlived the sign-out: mail %v, calendar %v, kept %d",
			f.mail().closed.Load(), f.calendar().closed.Load(), len(f.w.kept))
	}
}

func TestAppShutdownClosesBothHiddenPanesAndReleasesTheirHandles(t *testing.T) {
	f := newKeptPairFixture(t)
	if f.caches.openHandles() < 3 {
		t.Fatalf("open handles %d: the session and both panes should hold one", f.caches.openHandles())
	}

	f.w.Close()
	waitWorkspaceUntil(t, f.tt, func() bool { return f.mail().closed.Load() && f.calendar().closed.Load() }, "both hidden panes to close")
	if len(f.w.kept) != 0 || f.w.Session() != nil {
		t.Errorf("kept %d, session %v after shutdown", len(f.w.kept), f.w.Session() != nil)
	}
	if n := f.caches.openHandles(); n != 0 {
		t.Errorf("%d cache handles stayed open after shutdown", n)
	}
}

func TestClosingTheWindowSaysWhatTheMountedAndHiddenPanesKeep(t *testing.T) {
	tests := []struct {
		name            string
		mail, keeps     bool
		calendarUnsaved bool
		want            string
	}{
		{"a kept message", true, true, false, components.KeptMessageNotice},
		{"a message that is not kept", true, false, false, components.UnsavedMessageNotice},
		{"an event alone", false, false, true, components.UnsavedEventNotice},
		{"a kept message and an event", true, true, true, components.KeptMailAndUnsavedEventNotice},
		{"a message that is not kept and an event", true, false, true, components.UnsavedMailAndEventNotice},
	}
	for _, layout := range []struct {
		name string
		dest Destination
	}{
		{"both hidden", DestinationAddressBook},
		{"Mail mounted", DestinationMail},
		{"Calendar mounted", DestinationCalendar},
	} {
		for _, tc := range tests {
			t.Run(layout.name+"/"+tc.name, func(t *testing.T) {
				f := newPairFixture(t, layout.dest)
				f.mail().keeps = tc.keeps
				f.mail().setUnsaved(tc.mail)
				f.calendar().setUnsaved(tc.calendarUnsaved)
				f.askCloseWindow(tc.want)
			})
		}
	}
}

func TestTheQuestionFollowsWhetherTheHiddenMessageIsKept(t *testing.T) {
	f := newKeptPairFixture(t)
	f.mail().keeps = true
	f.mail().setUnsaved(true)
	f.calendar().setUnsaved(true)
	f.askCloseWindow(components.KeptMailAndUnsavedEventNotice)

	f.mail().keeps = false
	f.mail().rev.Bump()
	waitWorkspaceUntil(t, f.tt, func() bool {
		dlg, ok := f.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
		return ok && dlg.Description == components.UnsavedMailAndEventNotice
	}, "the question to stop saying the message is kept")
}

func TestSignOutForgetsTheMessageOfAHiddenMailPaneBehindTheAddressBook(t *testing.T) {
	f := newKeptPairFixture(t)
	f.mail().keeps = true
	f.mail().setUnsaved(true)
	f.w.NavigateTo(DestinationSettings)
	f.tt.Frame()

	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("click Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.tt.HasText(removalBodyText) && f.tt.HasText(components.UnsavedMessageNotice)
	}, "the sign-out question, which says the message is not saved")
	if f.tt.HasText(components.KeptMessageNotice) {
		t.Error("sign-out says the message is kept, and it removes it")
	}
	if f.mail().forgotten.Load() != 0 {
		t.Fatal("the message was forgotten before the sign-out was confirmed")
	}
	if err := f.tt.Click("Sign out"); err != nil {
		t.Fatalf("confirm Sign out: %v", err)
	}
	waitWorkspaceUntil(t, f.tt, func() bool {
		return f.w.Account().Status().Kind == uiaccount.StatusDisconnected || f.w.Account().CacheRemovalError() != nil
	}, "the sign-out outcome")
	if got := f.mail().forgotten.Load(); got != 1 {
		t.Fatalf("the hidden Mail pane was told to forget %d times, want once", got)
	}
}

func TestAQuitLeavesTheHiddenMailPaneItsMessage(t *testing.T) {
	f := newKeptPairFixture(t)
	f.mail().keeps = true
	f.mail().setUnsaved(true)
	f.w.Close()
	waitWorkspaceUntil(t, f.tt, func() bool { return f.mail().closed.Load() }, "the hidden Mail pane to close")
	if got := f.mail().forgotten.Load(); got != 0 {
		t.Fatalf("a quit told the hidden Mail pane to forget %d times, want none", got)
	}
}
