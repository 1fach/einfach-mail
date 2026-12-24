package account

import (
	"strings"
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

func TestOnlyAnAccountThatCanReviewPermissionsOffersTheReview(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	working := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, tc := range []struct {
		name string
		caps domainaccount.Capabilities
		want bool
	}{
		{"without review", working, false},
		{"with review", domainaccount.FullAccessCapabilities(), true},
	} {
		tt, _ := connectedTester(t, tc.caps, false)
		if got := tt.HasText("Permissions"); got != tc.want {
			t.Errorf("%s: Permissions card shown = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTheSignOutWarningIsShownBeforeSigningOut(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	tt, _ := connectedTester(t, domainaccount.FullAccessCapabilities(), false)
	if !tt.HasText("Signing out removes the saved sign-in and encrypted account cache from this device.") {
		t.Errorf("no warning that signing out removes local data: %q", tt.Texts())
	}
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

func TestMicrosoft365SignInButtonNameStartsWithItsVisibleText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(Options{
		Services:           Services{Workflow: appaccount.NewAccountWorkflow(&fakeProvider{}), SessionFactory: &fakeRemover{}},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 700)
	const visible = "Sign in"
	if !tt.HasExactText(visible) {
		t.Fatalf("the card shows no %q text: %q", visible, tt.Texts())
	}
	var name string
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.Contains(info.Name, "Microsoft 365") {
			name = info.Name
		}
	}
	if !strings.HasPrefix(name, visible) {
		t.Errorf("the Microsoft 365 button is named %q, which does not start with its visible text %q", name, visible)
	}
}
