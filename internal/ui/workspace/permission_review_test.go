package workspace

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	uiaccount "einfach-mail/internal/ui/account"
)

const reviewSendAction = "Review Microsoft send permission…"

// reviewedName marks the account a review handed over. Graph returns the same
// capabilities after a real review, so the name is the only thing that changes.
const reviewedName = "Preview Reviewed"

// grantedAccount is the preview account after a review: the same identifier and
// capabilities, review offer included, under another display name.
func grantedAccount(t *testing.T) appaccount.ConnectedAccount {
	t.Helper()
	account := previewAccount(PreviewFullAccess)
	profile, err := domainaccount.NewProfile(account.Profile.ID(), domainaccount.Identity{
		DisplayName:       reviewedName,
		MailboxAddress:    "preview@example.test",
		UserPrincipalName: account.Profile.UserPrincipalName(),
		Aliases:           []string{"billing@example.test", "support@example.test"},
	}, account.Profile.Capabilities())
	if err != nil {
		t.Fatalf("granted profile: %v", err)
	}
	account.Profile = profile
	return account
}

// handed reports whether acc is the account a review handed over.
func handed(acc appaccount.ConnectedAccount) bool {
	return acc.Profile.DisplayName() == reviewedName
}

// sendDenied composes a message and sends it, so the composer says the send
// permission is missing.
func (f *keepFixture) sendDenied() {
	f.t.Helper()
	f.provider.denySend.Store(true)
	f.compose()
	f.click("Send")
	f.waitFor("the send permission notice", func() bool { return f.tt.HasText(reviewSendAction) })
}

// continueReview presses Continue in Settings, which ends with the account the
// provider grants.
func (f *keepFixture) continueReview() {
	f.t.Helper()
	g := grantedAccount(f.t)
	f.provider.granted.Store(&g)
	f.click("Continue to Microsoft")
	f.waitFor("the review to end", func() bool {
		kind := f.w.Account().Status().Kind
		return kind == uiaccount.StatusConnected || kind == uiaccount.StatusReauthorizationFailed
	})
	f.settle()
}

func (f *keepFixture) closeSettings() {
	f.t.Helper()
	f.click("Close settings")
	f.settle()
	if f.w.Destination() != DestinationMail {
		f.t.Fatalf("destination = %v after Settings closed, want Mail", f.w.Destination())
	}
}

func (f *keepFixture) assertMessageIntact() {
	f.t.Helper()
	if len(f.mails) != 1 {
		f.t.Fatalf("%d Mail views were made, want the one that was open", len(f.mails))
	}
	if !f.mail().HasUnsavedComposer() {
		f.t.Fatal("the message is gone")
	}
	if got := f.field("Subject"); got != "Synthetic plan" {
		f.t.Errorf("subject = %q", got)
	}
	if got := f.field("Message"); got != "Alpha beta" {
		f.t.Errorf("body = %q", got)
	}
	if !f.tt.HasText("bob@example.test") {
		f.t.Errorf("the recipient is gone; texts=%q", f.tt.Texts())
	}
}

func TestAPermissionReviewFromTheComposerKeepsTheInlineMessage(t *testing.T) {
	f := newKeepFixture(t)
	f.sendDenied()
	mail := f.mail()

	f.click(reviewSendAction)
	f.settle()
	if f.w.Destination() != DestinationSettings || f.w.activePane != FeaturePane(mail) || len(f.mails) != 1 {
		t.Fatalf("destination %v, pane kept %v, %d views", f.w.Destination(), f.w.activePane == FeaturePane(mail), len(f.mails))
	}
	if req, ok := f.w.Account().PendingPermissionReview(); !ok || req != appaccount.PermissionSendMail {
		t.Fatalf("pending review = (%v, %v), want PermissionSendMail", req, ok)
	}
	if !mail.HasUnsavedComposer() {
		t.Fatal("asking for the review dropped the message")
	}

	f.continueReview()
	if !handed(f.w.paneAccount) {
		t.Error("the pane was not handed the account the review ended with")
	}
	f.closeSettings()

	f.assertMessageIntact()
	if f.tt.HasText(reviewSendAction) || f.tt.HasText("The mail service denied send permission.") {
		t.Errorf("the permission notice is still there; texts=%q", f.tt.Texts())
	}
	if send, ok := f.tt.AccessNamed("Send"); !ok || send.Disabled {
		t.Errorf("Send = %+v (found %v), want it enabled", send, ok)
	}
	f.click("Message")
	f.tt.Key(ui.Cmd, ui.KeyZ)
	f.tt.Frame()
	if f.field("Message") == "Alpha beta" {
		t.Error("undo did nothing after the review")
	}
}

func TestAPermissionReviewKeepsTheComposeWindowAndTheMessageInIt(t *testing.T) {
	f := newKeepFixture(t)
	f.sendDenied()
	f.click("Pop out")
	win := f.host.windows[0]

	// The window's notice asks for the review through the workspace as well.
	f.w.reviewPermission(appaccount.PermissionSendMail)
	f.settle()
	if win.closed.Load() || f.host.open() != 1 || f.w.activePane != FeaturePane(f.mail()) {
		t.Fatalf("the window closed: %v, open %d", win.closed.Load(), f.host.open())
	}

	f.continueReview()
	if win.closed.Load() || f.host.open() != 1 || !f.mail().HasUnsavedComposer() {
		t.Fatalf("the review ended the message: window closed %v", win.closed.Load())
	}
	f.closeSettings()
	if f.host.open() != 1 {
		t.Fatalf("%d windows are open after Settings closed, want 1", f.host.open())
	}

	// The message goes back to the main window whole and ready to send.
	win.userClose()
	f.settle()
	f.assertMessageIntact()
	if f.tt.HasText(reviewSendAction) {
		t.Errorf("the permission notice is still there; texts=%q", f.tt.Texts())
	}
	if send, ok := f.tt.AccessNamed("Send"); !ok || send.Disabled {
		t.Errorf("Send = %+v (found %v), want it enabled", send, ok)
	}
}

func TestEveryPermissionReviewKeepsTheMessageAndTheWindow(t *testing.T) {
	requests := map[string]appaccount.PermissionRequest{
		"mail write":     appaccount.PermissionMailReadWrite,
		"calendar write": appaccount.PermissionCalendarReadWrite,
		"current":        appaccount.PermissionCurrent,
	}
	for name, req := range requests {
		for _, popped := range []bool{false, true} {
			where := "inline"
			if popped {
				where = "compose window"
			}
			t.Run(name+"/"+where, func(t *testing.T) {
				f := newKeepFixture(t)
				f.compose()
				if popped {
					f.click("Pop out")
				}
				mail := f.mail()

				f.w.reviewPermission(req)
				f.settle()
				f.continueReview()

				if f.w.activePane != FeaturePane(mail) || len(f.mails) != 1 || !mail.HasUnsavedComposer() {
					t.Fatalf("the message did not stay: %d views, unsaved %v", len(f.mails), mail.HasUnsavedComposer())
				}
				if popped && f.host.open() != 1 {
					t.Errorf("%d compose windows are open, want 1", f.host.open())
				}
				if !handed(f.w.paneAccount) {
					t.Error("the pane was not handed the new account")
				}
				f.closeSettings()
				if !popped {
					f.assertMessageIntact()
				}
			})
		}
	}
}

func TestClosingOrCancellingAPermissionReviewKeepsTheMessage(t *testing.T) {
	ways := map[string]func(f *keepFixture){
		"close Settings": func(f *keepFixture) { f.closeSettings() },
		"cancel":         func(f *keepFixture) { f.click("Cancel"); f.closeSettings() },
		"review fails": func(f *keepFixture) {
			err := errors.New("synthetic failure")
			f.provider.reviewErr.Store(&err)
			f.click("Continue to Microsoft")
			f.waitFor("the review to fail", func() bool {
				return f.w.Account().Status().Kind == uiaccount.StatusReauthorizationFailed
			})
			f.closeSettings()
		},
	}
	for name, end := range ways {
		t.Run(name, func(t *testing.T) {
			f := newKeepFixture(t)
			f.sendDenied()
			f.click(reviewSendAction)
			f.settle()

			end(f)

			f.assertMessageIntact()
			if handed(f.w.paneAccount) {
				t.Error("the pane took an account the review did not end with")
			}
			if !f.tt.HasText(reviewSendAction) {
				t.Errorf("the notice went though nothing was granted; texts=%q", f.tt.Texts())
			}
		})
	}
}

// The Settings card starts a review for the account of the panes under it.
func TestAReviewFromTheSettingsCardHandsTheNewAccountToMailOnScreenOrHidden(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		name := "mail on screen"
		if hidden {
			name = "mail hidden under Calendar"
		}
		t.Run(name, func(t *testing.T) {
			f := newKeepFixture(t)
			f.sendDenied()
			if hidden {
				f.goTo(DestinationCalendar)
			}
			mail := f.mail()
			f.w.NavigateTo(DestinationSettings)
			f.settle()

			f.click("Review sign-in permissions")
			f.continueReview()

			if !hidden && !handed(f.w.paneAccount) || hidden && (len(f.w.kept) == 0 || !handed(f.w.kept[DestinationMail].account)) {
				t.Errorf("the workspace did not take the account: hidden %v", hidden)
			}
			f.w.CloseSettings()
			f.settle()
			if hidden {
				f.goTo(DestinationMail)
			}
			if f.mail() != mail {
				t.Fatal("Mail was made again")
			}
			f.assertMessageIntact()
			if f.tt.HasText(reviewSendAction) {
				t.Errorf("the permission notice is still there; texts=%q", f.tt.Texts())
			}
		})
	}
}

func TestAnUpdateOfAnotherAccountReleasesTheSessionAndEveryPaneCleanly(t *testing.T) {
	f := newHeldFixture(t)
	hidden := f.pane()
	if f.w.activePane == nil || len(f.w.kept) == 0 || f.w.Session() == nil {
		t.Fatal("the fixture does not hold two panes and a session")
	}

	f.w.onAccountUpdated(otherPreviewAccount(t))

	if !hidden.closed.Load() || f.w.activePane != nil || len(f.w.kept) > 0 {
		t.Errorf("a pane outlived the update of another account: hidden closed %v, active %v, kept %v",
			hidden.closed.Load(), f.w.activePane != nil, len(f.w.kept) > 0)
	}
	if f.w.Session() != nil {
		t.Error("the session outlived the update of another account")
	}
	if open := f.caches.openHandles(); open != 0 {
		t.Errorf("%d cache handles are still open", open)
	}
}

func TestAReviewAsksTheWindowToComeForward(t *testing.T) {
	f := newKeepFixture(t)
	focused := 0
	f.w.controls.Focus = func() { focused++ }

	f.w.reviewPermission(appaccount.PermissionSendMail)

	if focused != 1 {
		t.Errorf("the window was brought forward %d times, want 1", focused)
	}
}

func TestAnUpdateOfTheSameAccountReachesThePaneOnScreenAndTheHiddenOne(t *testing.T) {
	f := newHeldFixture(t)
	hidden := f.pane()
	active, ok := f.w.activePane.(*placeholderPane)
	if !ok {
		t.Fatalf("the active pane is %T", f.w.activePane)
	}

	updated := grantedAccount(t)
	f.w.onAccountUpdated(updated)

	if hidden.handed != 1 || hidden.closed.Load() || f.w.activePane != FeaturePane(active) || len(f.w.kept) == 0 {
		t.Errorf("handed %d, hidden closed %v", hidden.handed, hidden.closed.Load())
	}
	if !handed(f.w.paneAccount) || !handed(f.w.kept[DestinationMail].account) {
		t.Error("the workspace holds the old account for a pane")
	}
	if !sameAccount(hidden.args.Account, updated) || !sameAccount(active.account, updated) {
		t.Error("a pane was not handed the new account")
	}
}
