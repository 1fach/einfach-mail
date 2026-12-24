package account

import (
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

func connectedTester(t *testing.T, caps domainaccount.Capabilities, dark bool) (*ui.Tester, appaccount.ConnectedAccount) {
	t.Helper()
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, caps)
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(&fakeProvider{restoreAccount: &acc}),
			SessionFactory: &fakeRemover{},
		},
	})
	tt := newTester(t, renderAccount(view), 1000, 700, ui.TesterOptions{Dark: dark})
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")
	return tt, acc
}

func TestAWorkingAccountShowsNoAccessNoteButALimitedOneDoes(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	t.Run("working", func(t *testing.T) {
		tt, acc := connectedTester(t, domainaccount.NewCapabilities(
			domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()), false)
		caps := acc.Profile.Capabilities()
		if tt.HasText(MailAccessSummary(caps.Mail())) {
			t.Errorf("a working account names its access: %q", tt.Texts())
		}
		if !tt.HasText("Microsoft 365") || !tt.HasText("ada@example.test") {
			t.Errorf("the account row lacks its provider or address: %q", tt.Texts())
		}
	})
	t.Run("limited", func(t *testing.T) {
		tt, acc := connectedTester(t, domainaccount.NewCapabilities(
			domainaccount.MailCapabilities{}, domainaccount.FullCalendarCapabilities()), false)
		caps := acc.Profile.Capabilities()
		if !tt.HasText(MailAccessSummary(caps.Mail()) + " " + CalendarActionsSummary(caps.Calendar())) {
			t.Errorf("a read-only account does not say so: %q", tt.Texts())
		}
	})
}

func TestSignOutIsAQuietButtonNotADangerOne(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	tt, _ := connectedTester(t, domainaccount.NewCapabilities(
		domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()), false)
	btn, ok := tt.AccessByRole(ui.RoleButton, "Sign out")
	if !ok {
		t.Fatal("no Sign out button")
	}
	got := tt.Image().RGBAAt(int(btn.Bounds.X+10), int(btn.Bounds.Y+btn.Bounds.H/2))
	card := theme.For(false).Card
	if got.R != card.R || got.G != card.G || got.B != card.B {
		t.Errorf("Sign out fill = %v, want the card surface %v", got, card)
	}
}
