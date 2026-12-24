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

// The app cannot tell which scopes a sign-in was granted, so every account that
// can review its permissions offers the review, and the composer's "Review
// permissions in Accounts" has somewhere to lead.
func TestAMicrosoft365AccountWithFullCapabilitiesCanReachThePermissionReview(t *testing.T) {
	provider := &fakeProvider{}
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	provider.restoreAccount = &acc
	view := NewView(Options{Services: Services{
		Workflow: appaccount.NewAccountWorkflow(provider), SessionFactory: &fakeRemover{},
	}})
	tt := newTester(t, renderAccount(view), 1000, 800)
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "restored account")
	if err := tt.Click("Review sign-in permissions"); err != nil {
		t.Fatalf("a full account cannot start the permission review: %v", err)
	}
	if !tt.HasText("Continue to Microsoft") {
		t.Fatalf("the review did not open: %q", tt.Texts())
	}
	if err := tt.Click("Continue to Microsoft"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool {
		provider.mu.Lock()
		defer provider.mu.Unlock()
		return provider.lastReauthReq != nil
	}, "the review reaches the provider")
	provider.mu.Lock()
	got := *provider.lastReauthReq
	provider.mu.Unlock()
	if got != appaccount.PermissionCurrent {
		t.Errorf("the review asked for %v, want the current permissions", got)
	}
}

func TestAnAccountThatCannotReviewItsPermissionsShowsNoPermissionsCard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	tt, _ := connectedTester(t, domainaccount.NewCapabilities(
		domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()), false)
	if tt.HasExactText("Permissions") {
		t.Error("an account with no review shows the Permissions card")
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

// Microsoft shows what signing in asks for on its own consent page, so no card
// of ours says it a second time.
func TestThereIsNoRequestedAccessCardAndMicrosoft365SitsAboveExchange(t *testing.T) {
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
	for _, openForm := range []bool{false, true} {
		tt := newTester(t, renderAccount(newView(SetupIssueNone)), 1000, 2000)
		if openForm {
			if err := tt.Click("Connect Exchange Server…"); err != nil {
				t.Fatal(err)
			}
		}
		for _, gone := range []string{"Requested access", "Lets the app read, send and manage your mail and calendar, and suggest contacts."} {
			if tt.HasText(gone) {
				t.Errorf("form=%v: %q is still shown: %q", openForm, gone, tt.Texts())
			}
		}
		microsoft, ok := tt.Find("Work, school or Outlook.com")
		if !ok {
			t.Fatalf("no Microsoft 365 card: %q", tt.Texts())
		}
		exchange := "Your organization's own server"
		if openForm {
			exchange = "Mailbox address"
		}
		below, ok := tt.Find(exchange)
		if !ok || microsoft.Y >= below.Y {
			t.Errorf("form=%v: Microsoft 365 is at y=%v and Exchange at y=%v, want Microsoft 365 first", openForm, microsoft.Y, below.Y)
		}
	}
}

func TestASetupIssueIsSaidInTheMicrosoft365CardWithNoSignInButton(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(Options{
		Services: Services{
			Workflow: appaccount.NewAccountWorkflow(&fakeProvider{}), SessionFactory: &fakeRemover{},
			Microsoft365SetupIssue: SetupIssueMissingClientID,
		},
		SkipInitialRestore: true,
	})
	tt := newTester(t, renderAccount(view), 1000, 900)
	card, ok := tt.AccessByRole(ui.RoleGroup, "Microsoft 365")
	at, found := tt.Find(SetupIssueMissingClientID.Message())
	if !ok || !found || at.Y < card.Bounds.Y || at.Y+at.H > card.Bounds.Y+card.Bounds.H {
		t.Errorf("the setup issue is not in the Microsoft 365 card: %+v in %+v", at, card.Bounds)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Sign in to Microsoft 365"); ok {
		t.Error("Sign in shows although Microsoft 365 cannot sign in")
	}
}

func disabledButton(t *testing.T, tt *ui.Tester, name string) bool {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no %q button: %q", name, tt.Texts())
	}
	return info.Disabled
}

func TestBothProvidersWaitWithNoWorkflow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	view := NewView(Options{SkipInitialRestore: true})
	tt := newTester(t, renderAccount(view), 1000, 700)
	for _, name := range []string{"Sign in to Microsoft 365", "Connect Exchange Server…"} {
		if !disabledButton(t, tt, name) {
			t.Errorf("%q can be pressed with no account workflow", name)
		}
	}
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
