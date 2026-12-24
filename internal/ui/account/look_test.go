package account

import (
	"errors"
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

func TestThePermissionsCardShowsOnlyWhereAPermissionIsMissingOrTheUserMustAct(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	review := func(mail domainaccount.MailCapabilities, calendar domainaccount.CalendarCapabilities) domainaccount.Capabilities {
		return domainaccount.NewCapabilities(mail, calendar).WithWritePermissionReview()
	}
	noSend := domainaccount.NewMailCapabilities(
		domainaccount.MailActionSetReadState, domainaccount.MailActionMove, domainaccount.MailActionDelete)
	full, fullCalendar := domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()
	for _, tc := range []struct {
		name string
		caps domainaccount.Capabilities
		want bool
		act  func(*View, *fakeProvider, *ui.Tester)
	}{
		{name: "full permissions", caps: review(full, fullCalendar), want: false},
		{name: "no review to offer", caps: domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, fullCalendar), want: false},
		{name: "mail is read only", caps: review(domainaccount.MailCapabilities{}, fullCalendar), want: true},
		{name: "mail cannot send", caps: review(noSend, fullCalendar), want: true},
		{name: "calendar is view only", caps: review(full, domainaccount.ViewOnlyCalendarCapabilities()), want: true},
		{
			name: "a review waits for the user", caps: review(full, fullCalendar), want: true,
			act: func(v *View, _ *fakeProvider, tt *ui.Tester) {
				v.PreparePermissionReview(appaccount.PermissionCalendarReadWrite)
				tt.Frame()
			},
		},
		{
			name: "a review failed", caps: review(full, fullCalendar), want: true,
			act: func(v *View, p *fakeProvider, tt *ui.Tester) {
				p.mu.Lock()
				p.reauthErr = errors.New("synthetic failure")
				p.mu.Unlock()
				v.PreparePermissionReview(appaccount.PermissionCalendarReadWrite)
				tt.Frame()
				if err := tt.Click("Continue to Microsoft"); err != nil {
					t.Fatal(err)
				}
				waitUntil(t, tt, func() bool { return v.Status().Kind == StatusReauthorizationFailed }, "the review failed")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, tc.caps)
			provider := &fakeProvider{restoreAccount: &acc}
			view := NewView(Options{Services: Services{
				Workflow: appaccount.NewAccountWorkflow(provider), SessionFactory: &fakeRemover{},
			}})
			tt := newTester(t, renderAccount(view), 1000, 800)
			waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")
			if tc.act != nil {
				tc.act(view, provider, tt)
			}
			if got := tt.HasExactText("Permissions"); got != tc.want {
				t.Errorf("Permissions card shown = %v, want %v", got, tc.want)
			}
		})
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

func TestWhatSigningInAsksForSitsUnderTheMicrosoft365CardAboveExchange(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	newView := func(issue SetupIssue) *View {
		return NewView(Options{
			Services: Services{
				Workflow: appaccount.NewAccountWorkflow(&fakeProvider{}), SessionFactory: &fakeRemover{},
				Microsoft365SetupIssue: issue,
			},
			SkipInitialRestore: true,
		})
	}
	// order is the vertical place of the first text with each name.
	order := func(t *testing.T, tt *ui.Tester, names ...string) []float32 {
		ys := make([]float32, len(names))
		for i, name := range names {
			r, ok := tt.Find(name)
			if !ok {
				t.Fatalf("no %q on the page: %q", name, tt.Texts())
			}
			ys[i] = r.Y
		}
		return ys
	}
	t.Run("providers and form", func(t *testing.T) {
		for _, openForm := range []bool{false, true} {
			tt := newTester(t, renderAccount(newView(SetupIssueNone)), 1000, 2000)
			if openForm {
				if err := tt.Click("Connect Exchange Server…"); err != nil {
					t.Fatal(err)
				}
			}
			ys := order(t, tt, "Work, school or Outlook.com", "Lets the app read, send and manage your mail and calendar, and suggest contacts.")
			exchange := "Your organization's own server"
			if openForm {
				exchange = "Mailbox address"
			}
			ys = append(ys, order(t, tt, exchange)...)
			if !(ys[0] < ys[1] && ys[1] < ys[2]) {
				t.Errorf("form=%v: Microsoft 365, requested access and Exchange are at y=%v, want that order", openForm, ys)
			}
		}
	})
	t.Run("a setup issue replaces it", func(t *testing.T) {
		tt := newTester(t, renderAccount(newView(SetupIssueMissingClientID)), 1000, 900)
		if tt.HasText("Requested access") {
			t.Error("Requested access shows although Microsoft 365 cannot sign in")
		}
		if !tt.HasText(SetupIssueMissingClientID.Message()) {
			t.Errorf("the setup issue is not shown: %q", tt.Texts())
		}
	})
}

func disabledButton(t *testing.T, tt *ui.Tester, name string) bool {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no %q button: %q", name, tt.Texts())
	}
	return info.Disabled
}

func TestSignOutAndReviewWaitWhileTheWorkspaceOpens(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	limited := domainaccount.NewCapabilities(
		domainaccount.MailCapabilities{}, domainaccount.FullCalendarCapabilities()).WithWritePermissionReview()
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, limited)
	view := NewView(Options{Services: Services{
		Workflow: appaccount.NewAccountWorkflow(&fakeProvider{restoreAccount: &acc}), SessionFactory: &fakeRemover{},
	}})
	tt := newTester(t, renderAccount(view), 1000, 800)
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")
	for _, name := range []string{"Sign out", "Review sign-in permissions"} {
		if disabledButton(t, tt, name) {
			t.Errorf("%q is disabled with nothing running", name)
		}
	}
	view.SetWorkspaceOpening(true)
	tt.Frame()
	for _, name := range []string{"Sign out", "Review sign-in permissions"} {
		if !disabledButton(t, tt, name) {
			t.Errorf("%q can be pressed while the workspace opens", name)
		}
	}
}

func TestSigningInWaitsWhileExchangeLooksForItsServer(t *testing.T) {
	provider := &fakeProvider{discoveryGate: make(chan struct{})}
	view, tt := exchangeFormWithSecret(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if disabledButton(t, tt, "Sign in to Microsoft 365") || disabledButton(t, tt, "Connect") {
		t.Fatal("a control is disabled before anything runs")
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.busy }, "Autodiscover is running")
	tt.Frame()
	if !disabledButton(t, tt, "Sign in to Microsoft 365") {
		t.Error("Microsoft 365 sign-in can start while Exchange looks for its server")
	}
	if !disabledButton(t, tt, "Connecting…") {
		t.Error("Connect can be pressed again while Exchange looks for its server")
	}
	close(provider.discoveryGate)
}
