package account

import (
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
)

func TestPostedResultsRunOnceWhetherOrNotTheViewIsMounted(t *testing.T) {
	view := NewView(Options{SkipInitialRestore: true})
	mounted := ui.NewSignal(true)
	render := func() {
		installTheme()
		ui.Show(mounted, view.Build)
	}
	runs := 0
	post := func() { view.postUI(func() { runs++ }) }
	wantRuns := func(tt *ui.Tester, want int, when string) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if runs != want {
			t.Fatalf("%s: results ran %d times, want %d", when, runs, want)
		}
	}

	post()
	if runs != 0 {
		t.Fatal("a result must wait for a window")
	}
	first := newTester(t, render, 1000, 800)
	wantRuns(first, 1, "posted before the first build")

	mounted.Set(false)
	acc := syntheticAccount(appaccount.ProviderMicrosoftGraph, domainaccount.FullAccessCapabilities())
	view.postUI(func() {
		runs++
		view.status = Status{Kind: StatusConnected, Account: &acc}
	})
	wantRuns(first, 2, "posted while unmounted")
	mounted.Set(true)
	wantRuns(first, 2, "mounted again")
	if !first.HasText("Ada Example") {
		t.Fatalf("the remounted view must show the result, texts=%q", first.Texts())
	}

	first.Close()
	post()
	if runs != 2 {
		t.Fatal("a result must not run in a closed window")
	}
	second := newTester(t, render, 1000, 800)
	wantRuns(second, 3, "left by a closed window")
}

func TestPostUIHookReceivesResultsInPlaceOfTheWindow(t *testing.T) {
	var queued []func()
	view := NewView(Options{
		SkipInitialRestore: true,
		Hooks:              Hooks{PostUI: func(fn func()) { queued = append(queued, fn) }},
	})
	tt := newTester(t, renderAccount(view), 1000, 800)

	view.postUI(func() {
		view.status = Status{Kind: StatusFailed, Error: appaccount.ErrSignInExpired, SavedCredentialState: CredentialMayExist}
		view.cacheRemovalError = appaccount.ErrPendingMailSend
	})
	tt.Frame()
	want := CacheRemovalErrorMessage(appaccount.ErrPendingMailSend)
	if len(queued) != 1 || tt.HasText(want) {
		t.Fatalf("the hook must hold the result: queued %d, texts=%q", len(queued), tt.Texts())
	}
	queued[0]()
	tt.Frame()
	if !tt.HasText(want) {
		t.Fatalf("running the hooked result must update the view, texts=%q", tt.Texts())
	}
}

func TestPostedResultKeepsTheFocusedFormField(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	typeInto(t, tt, "Mailbox address", "ada@example")

	view.postUI(func() { view.cacheRemovalError = appaccount.ErrPendingMailSend })
	tt.Frame()
	tt.Type(".test")

	if view.ewsForm.MailboxAddress != "ada@example.test" {
		t.Fatalf("mailbox = %q, want the typing to go on in the same field", view.ewsForm.MailboxAddress)
	}
}

func TestEwsClosingTheFormClearsTheTypedPassword(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	typeInto(t, tt, "Password", "synthetic-secret")
	form := view.ewsForm

	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if form.Password != "" || form.inputs.password.Peek() != "" {
		t.Fatal("closing the form must clear the password and its input")
	}
}

func TestEwsFormReturnsAsTypedAfterACancelledSignIn(t *testing.T) {
	provider := &fakeProvider{connectGate: make(chan struct{}), connectStarted: make(chan struct{}, 1)}
	view, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Password", "synthetic-secret")
	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	settleAdvanced(tt)
	typeInto(t, tt, "Server URL (optional)", "https://manual.example.test/EWS/Exchange.asmx")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	<-provider.connectStarted
	if err := tt.Click("Cancel sign-in"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusFailed }, "cancelled sign-in")

	password, ok := tt.AccessByRole(ui.RoleTextField, "Password")
	if !ok || !password.Password {
		t.Fatalf("password field = %+v (ok=%t), want it back and masked", password, ok)
	}
	if !tt.HasText("ada@example.test") || !tt.HasText("https://manual.example.test/EWS/Exchange.asmx") {
		t.Fatalf("the form must come back as typed, texts=%q", tt.Texts())
	}
	if view.ewsForm.inputs.password.Peek() != view.ewsForm.Password || view.ewsForm.Password == "" {
		t.Fatal("the password input and the form must still agree")
	}
	if tt.HasText(view.ewsForm.Password) {
		t.Fatal("the password must stay masked")
	}
}

func TestEwsDestinationConfirmationEscapeDeclines(t *testing.T) {
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(7, "ada@example.test", "https://other.example.test")
	provider := &fakeProvider{discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
		{Kind: appaccount.DiscoveryConfirmationRequired, Confirmation: confirmation},
	}}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Confirm Autodiscover destination") }, "destination confirmation")

	tt.Key(0, ui.KeyEscape)

	waitUntil(t, tt, func() bool {
		return view.ewsForm.DiscoveryStatus == DiscoveryIdle && !tt.HasText("Confirm Autodiscover destination")
	}, "declined by Escape")
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if n := len(provider.discoveryCalls); n != 2 || provider.discoveryCalls[1].Action() != appaccount.DiscoveryCancel {
		t.Fatalf("discovery calls = %d, want the start and the decline only", n)
	}
	if n := provider.connectCount.Load(); n != 0 {
		t.Fatalf("Escape must not connect (connects %d)", n)
	}
}
