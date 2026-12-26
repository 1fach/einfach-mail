package workspace

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

type sendingPreviewProvider struct {
	*previewProvider
}

func (*sendingPreviewProvider) SendMail(context.Context, domainshared.AccountID, domainmail.Draft) error {
	return nil
}

func newSendingKeepFixture(t *testing.T) *keepFixture {
	t.Helper()
	account := previewAccount(PreviewFullAccess)
	now := time.Now().UTC()
	folders, messages, bodies := previewSeedMail(account.Profile.ID(), now)
	base := &previewProvider{account: account, restores: true, seededAt: now, folders: folders, bodies: bodies}
	provider := &sendingPreviewProvider{previewProvider: base}
	cache := newPreviewSessionCache(account.Profile.ID(), now, folders, messages, bodies)
	sessions := appaccount.NewAccountSessionFactory(provider, &previewCacheFactory{accountID: account.Profile.ID(), cache: cache})
	workflow := appaccount.NewAccountWorkflow(provider)
	if _, _, err := workflow.RestoreAccount(context.Background()); err != nil {
		t.Fatalf("restore: %v", err)
	}
	f := &keepFixture{t: t, host: &keepPopoutHost{}}
	f.w = NewWorkspace(Options{
		Workflow:           workflow,
		SessionFactory:     sessions,
		SettingsStore:      uisettings.NewMemoryStore(uisettings.AppearanceSettings{}),
		SkipInitialRestore: true,
		PopoutHost:         f.host,
		MailViewFactory: func(args FeatureViewArgs) FeaturePane {
			view := uimail.NewView(uimail.Options{
				Account:           args.Account,
				Workflow:          args.Session.Mail(),
				RequestPermission: args.RequestPermission,
				PostUI:            args.PostUI,
				SetUnread:         args.SetUnread,
				PopoutHost:        args.PopoutHost,
				Covered:           args.Covered,
				InitialComposeTo:  args.InitialComposeTo,
			})
			f.mails = append(f.mails, view)
			return view
		},
	})
	f.w.Account().SetConnectedAccountForPreview(account)
	f.tt = newTester(t, f.w.Build, 1400, 900)
	closeSettingsToMail(t, f.tt)
	f.waitFor("the first sync", func() bool { return f.tt.HasText("Q4 release checklist") })
	f.settle()
	return f
}

const windowCloseHeadingText = "Close Einfach Mail?"

func settleCloseDialog(tt *ui.Tester) {
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
}

func requireWindowCloseDialogOpen(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Frame()
	dlg, ok := tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
	if !ok {
		t.Fatalf("missing %q alert dialog; texts=%q", windowCloseHeadingText, tt.Texts())
	}
	if dlg.Description != keptNoticeText {
		t.Errorf("dialog description = %q, want %q", dlg.Description, keptNoticeText)
	}
	if !tt.HasText(keptNoticeText) {
		t.Errorf("dialog missing the notice %q; texts=%q", keptNoticeText, tt.Texts())
	}
	if !tt.Focused("Cancel") {
		t.Error("Cancel button does not have initial focus")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Close"); !ok {
		t.Errorf("missing Close button; texts=%q", tt.Texts())
	}
}

func TestWindowCloseConfirmInlineCancelAndConfirm(t *testing.T) {
	f := newKeepFixture(t)
	closeCalls := 0
	f.w.controls.Close = func() { closeCalls++ }

	f.compose()
	if !f.w.ShouldConfirmWindowClose() {
		t.Fatal("unsaved inline message should require close confirmation")
	}

	f.w.AskWindowClose()
	requireWindowCloseDialogOpen(t, f.tt)

	f.click("Cancel")
	settleCloseDialog(f.tt)
	if f.tt.HasText(windowCloseHeadingText) {
		t.Fatal("Cancel left the close confirmation dialog open")
	}
	if closeCalls != 0 {
		t.Fatalf("Cancel invoked Close %d times, want 0", closeCalls)
	}
	if !f.w.ShouldConfirmWindowClose() {
		t.Fatal("Cancel cleared close confirmation requirement")
	}
	if f.field("Subject") != "Synthetic plan" || f.field("Message") != "Alpha beta" {
		t.Fatalf("Cancel changed the composer: subject=%q body=%q", f.field("Subject"), f.field("Message"))
	}

	f.w.AskWindowClose()
	requireWindowCloseDialogOpen(t, f.tt)
	f.click("Close")
	settleCloseDialog(f.tt)
	if f.tt.HasText(windowCloseHeadingText) {
		t.Fatal("Close left the confirmation dialog open")
	}
	if closeCalls != 1 {
		t.Fatalf("Close invoked controls.Close %d times, want 1", closeCalls)
	}
	if f.w.ShouldConfirmWindowClose() {
		t.Fatal("confirmed close still asks again")
	}
}

func TestWindowCloseConfirmDismissInputsKeepEverythingIntact(t *testing.T) {
	cases := map[string]func(tt *ui.Tester){
		"Escape": func(tt *ui.Tester) {
			tt.Key(0, ui.KeyEscape)
		},
		"outside click": func(tt *ui.Tester) {
			tt.ClickAt(ui.Point{X: 10, Y: 10})
		},
		"Enter on focused Cancel": func(tt *ui.Tester) {
			tt.Key(0, ui.KeyEnter)
		},
	}
	for name, dismiss := range cases {
		t.Run(name, func(t *testing.T) {
			f := newKeepFixture(t)
			closeCalls := 0
			f.w.controls.Close = func() { closeCalls++ }
			f.compose()

			f.w.AskWindowClose()
			requireWindowCloseDialogOpen(t, f.tt)

			dismiss(f.tt)
			settleCloseDialog(f.tt)
			if f.tt.HasText(windowCloseHeadingText) {
				t.Fatalf("%s left the close confirmation open", name)
			}
			if closeCalls != 0 {
				t.Fatalf("%s invoked Close %d times, want 0", name, closeCalls)
			}
			if !f.w.ShouldConfirmWindowClose() {
				t.Fatalf("%s cleared confirmation requirement", name)
			}
			if f.field("Subject") != "Synthetic plan" || f.field("Message") != "Alpha beta" {
				t.Fatalf("%s altered the message", name)
			}
			// An unrelated workspace commit after dismissal must not reopen the dialog
			// or leave the pane marked covered.
			if f.w.paneCovered() {
				t.Fatalf("%s left paneCovered true", name)
			}
			f.w.ToggleSidebar()
			f.tt.Frame()
			if f.tt.HasText(windowCloseHeadingText) {
				t.Fatalf("unrelated commit after %s reopened the close dialog", name)
			}
			// Asking again still works after dismissal.
			f.w.AskWindowClose()
			requireWindowCloseDialogOpen(t, f.tt)
		})
	}
}

func TestWindowCloseConfirmDoesNothingWhenNothingUnsaved(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *keepFixture)
	}{
		{
			name:  "no composer",
			setup: func(*keepFixture) {},
		},
		{
			name: "empty composer",
			setup: func(f *keepFixture) {
				f.click("New mail")
			},
		},
		{
			name: "discarded draft",
			setup: func(f *keepFixture) {
				f.compose()
				f.click("Discard")
			},
		},
		{
			name: "sent message",
			setup: func(f *keepFixture) {
				f.compose()
				f.click("Send")
				f.waitFor("message sent", func() bool { return !f.mail().HasUnsavedComposer() })
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSendingKeepFixture(t)
			tc.setup(f)
			f.tt.Frame()
			if f.w.ShouldConfirmWindowClose() {
				t.Fatalf("%s unexpectedly reported unsaved message", tc.name)
			}
			f.w.AskWindowClose()
			f.tt.Frame()
			if f.tt.HasText(windowCloseHeadingText) {
				t.Fatalf("%s opened a close confirmation dialog", tc.name)
			}
		})
	}
}

func TestWindowCloseConfirmCoversPopoutAndOtherDestinations(t *testing.T) {
	cases := []struct {
		name   string
		popout bool
		dest   Destination
	}{
		{name: "inline in Calendar", dest: DestinationCalendar},
		{name: "inline in Address Book", dest: DestinationAddressBook},
		{name: "inline in Settings", dest: DestinationSettings},
		{name: "pop-out in Mail", popout: true, dest: DestinationMail},
		{name: "pop-out in Calendar", popout: true, dest: DestinationCalendar},
		{name: "pop-out in Settings", popout: true, dest: DestinationSettings},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKeepFixture(t)
			closeCalls := 0
			f.w.controls.Close = func() { closeCalls++ }

			f.compose()
			if tc.popout {
				f.click("Pop out")
				if f.host.open() != 1 {
					t.Fatalf("open pop-outs = %d, want 1", f.host.open())
				}
			}
			if tc.dest != DestinationMail {
				f.goTo(tc.dest)
			}

			if !f.w.ShouldConfirmWindowClose() {
				t.Fatalf("%s should require close confirmation", tc.name)
			}
			f.w.AskWindowClose()
			requireWindowCloseDialogOpen(t, f.tt)

			f.click("Cancel")
			settleCloseDialog(f.tt)
			if closeCalls != 0 || f.w.Destination() != tc.dest {
				t.Fatalf("Cancel changed state: closeCalls=%d dest=%v", closeCalls, f.w.Destination())
			}
			if tc.popout && f.host.open() != 1 {
				t.Fatalf("Cancel closed pop-out: open=%d", f.host.open())
			}
			if !f.w.hasUnsavedInput() {
				t.Fatal("Cancel lost the unsaved message")
			}

			f.w.AskWindowClose()
			requireWindowCloseDialogOpen(t, f.tt)
			f.click("Close")
			settleCloseDialog(f.tt)
			if closeCalls != 1 || f.w.ShouldConfirmWindowClose() {
				t.Fatalf("Close did not confirm: closeCalls=%d shouldConfirm=%v", closeCalls, f.w.ShouldConfirmWindowClose())
			}
		})
	}
}

func TestWindowCloseDialogDismissesWhenUnsavedInputClears(t *testing.T) {
	f := newSignOutFixture(t)
	f.pane.setUnsaved(true)
	f.tt.Frame()

	f.w.AskWindowClose()
	requireWindowCloseDialogOpen(t, f.tt)

	// Clearing unsaved input (for example Discard or Send in a pop-out) dismisses
	// the dialog without marking close confirmed.
	f.pane.setUnsaved(false)
	settleCloseDialog(f.tt)
	if f.tt.HasText(windowCloseHeadingText) {
		t.Fatal("dialog stayed open after unsaved input cleared")
	}

	// Typing a new message later asks again.
	f.pane.setUnsaved(true)
	f.tt.Frame()
	if !f.w.ShouldConfirmWindowClose() {
		t.Fatal("clearing unsaved input unexpectedly marked close confirmed")
	}
	f.w.AskWindowClose()
	requireWindowCloseDialogOpen(t, f.tt)
}

// Docking the compose window back builds the message in the main window, which
// the close question covers, so it must not take the keyboard from Cancel.
func TestDockingBackUnderTheCloseQuestionKeepsTheFocusOnCancel(t *testing.T) {
	f := newKeepFixture(t)
	f.compose()
	f.click("Pop out")
	win := f.host.windows[0]
	f.w.AskWindowClose()
	requireWindowCloseDialogOpen(t, f.tt)
	if !f.w.paneCovered() {
		t.Fatal("the pane is not covered while the close question is open")
	}

	win.userClose()
	f.settle()

	if !win.closed.Load() || f.host.open() != 0 {
		t.Fatalf("the compose window stayed open: %d", f.host.open())
	}
	if !f.mail().HasUnsavedComposer() {
		t.Fatal("docking back lost the message")
	}
	requireWindowCloseDialogOpen(t, f.tt)

	f.click("Cancel")
	settleCloseDialog(f.tt)
	if f.field("Subject") != "Synthetic plan" || f.field("Message") != "Alpha beta" {
		t.Errorf("the docked message changed: subject=%q body=%q", f.field("Subject"), f.field("Message"))
	}
}

func TestWindowCloseQuestionSaysKeptOnlyForAMessageThePaneKeeps(t *testing.T) {
	for name, keeps := range map[string]bool{"kept": true, "not kept": false} {
		t.Run(name, func(t *testing.T) {
			f := newSignOutFixture(t)
			f.pane.setUnsaved(true)
			f.pane.setKeeps(keeps)
			f.w.AskWindowClose()
			f.tt.Frame()
			want, other := keptNoticeText, unsavedNoticeText
			if !keeps {
				want, other = other, want
			}
			dlg, ok := f.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
			if !ok || dlg.Description != want || !f.tt.HasText(want) || f.tt.HasText(other) {
				t.Fatalf("question = %+v, want only %q; texts=%q", dlg, want, f.tt.Texts())
			}

			// The answer follows the pane while the question is open.
			f.pane.setKeeps(!keeps)
			f.tt.Frame()
			dlg, _ = f.tt.AccessByRole(ui.RoleAlertDialog, windowCloseHeadingText)
			if dlg.Description != other || !f.tt.HasText(other) || f.tt.HasText(want) {
				t.Fatalf("question after the change = %+v, want only %q; texts=%q", dlg, other, f.tt.Texts())
			}
		})
	}
}
