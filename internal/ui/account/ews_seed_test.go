package account

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
)

const (
	seedPreviewPrefix = "Autodiscover will contact "
	seedInvalidHint   = "Enter an HTTPS URL such as https://mail.example.com."
	seedInvalidNotice = "Enter a valid HTTPS Exchange homepage or Autodiscover URL, or leave it blank."
)

func openEwsForm(t *testing.T, provider *fakeProvider) (*View, *ui.Tester) {
	t.Helper()
	view := NewView(Options{
		Services: Services{
			Workflow:       appaccount.NewAccountWorkflow(provider),
			SessionFactory: &fakeRemover{},
		},
		SkipInitialRestore: true,
	})
	tt := ui.NewTester(renderAccount(view), 1000, 900)
	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}
	return view, tt
}

// typeInto replaces the text of the named field.
func typeInto(t *testing.T, tt *ui.Tester, field, text string) {
	t.Helper()
	if err := tt.Click(field); err != nil {
		t.Fatalf("focus %s: %v", field, err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	if text == "" {
		tt.Key(0, ui.KeyBackspace)
		return
	}
	tt.Type(text)
}

func TestEwsUsernameFollowsMailboxAddressUntilEdited(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})

	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if view.ewsForm.Username != "ada@example.test" {
		t.Fatalf("Username = %q, want it prefilled from the mailbox address", view.ewsForm.Username)
	}
	typeInto(t, tt, "Mailbox address", "grace@example.test")
	if view.ewsForm.Username != "grace@example.test" {
		t.Fatalf("Username = %q, want it to keep following the mailbox address", view.ewsForm.Username)
	}

	typeInto(t, tt, "Username", `RWTH\ada`)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if view.ewsForm.Username != `RWTH\ada` {
		t.Fatalf("Username = %q, want the custom value kept after a mailbox edit", view.ewsForm.Username)
	}
}

func TestEwsClearedUsernameIsNotRefilled(t *testing.T) {
	view, tt := openEwsForm(t, &fakeProvider{})
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Username", "")
	if view.ewsForm.Username != "" {
		t.Fatalf("Username = %q, want it cleared", view.ewsForm.Username)
	}
	typeInto(t, tt, "Mailbox address", "grace@example.test")
	if view.ewsForm.Username != "" {
		t.Fatalf("Username = %q, a cleared username must not be refilled", view.ewsForm.Username)
	}
}

func TestEwsDiscoverySeedPreviewNamesTheHostBeforeDiscovery(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	if !tt.HasText("Exchange homepage (optional)") {
		t.Fatalf("missing homepage field, texts=%q", tt.Texts())
	}
	if hasSeedText(tt) {
		t.Fatalf("a blank homepage must show no hint, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Exchange homepage (optional)", "  https://Mail.Example.test:8443/owa  ")
	tt.Frame()
	if !tt.HasText(seedPreviewPrefix + "mail.example.test:8443 first.") {
		t.Fatalf("missing host preview, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Exchange homepage (optional)", "http://mail.example.test")
	tt.Frame()
	if !tt.HasText(seedInvalidHint) || tt.HasText(seedPreviewPrefix+"mail.example.test first.") {
		t.Fatalf("missing invalid-URL hint, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Exchange homepage (optional)", "")
	tt.Frame()
	if hasSeedText(tt) {
		t.Fatalf("a cleared homepage must show no hint, texts=%q", tt.Texts())
	}
	if n := len(provider.discoveryCalls); n != 0 {
		t.Fatalf("typing a homepage started %d discovery calls", n)
	}
}

func hasSeedText(tt *ui.Tester) bool {
	for _, text := range tt.Texts() {
		if strings.HasPrefix(text, seedPreviewPrefix) || text == seedInvalidHint {
			return true
		}
	}
	return false
}

func TestEwsDiscoveryForwardsTheTrimmedSeedURL(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Exchange homepage (optional)", "  https://mail.example.test/owa/  ")
	if err := tt.Click("Discover endpoint"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Endpoint found. Review it before connecting.") }, "endpoint found")

	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.discoveryCalls) != 1 {
		t.Fatalf("discovery calls = %d", len(provider.discoveryCalls))
	}
	call := provider.discoveryCalls[0]
	if call.Action() != appaccount.DiscoveryStart || call.MailboxAddress() != "ada@example.test" || call.SeedURL() != "https://mail.example.test/owa/" {
		t.Fatalf("discovery call = action %v mailbox %q seed %q", call.Action(), call.MailboxAddress(), call.SeedURL())
	}
}

func TestEwsDiscoveryWithoutSeedSendsNoSeedURL(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if err := tt.Click("Discover endpoint"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Endpoint found. Review it before connecting.") }, "endpoint found")
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if got := provider.discoveryCalls[0].SeedURL(); got != "" {
		t.Fatalf("SeedURL = %q, want none", got)
	}
}

func TestEwsInvalidSeedShowsNoticeAndKeepsManualEntry(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrInvalidDiscoverySeed}
	view, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Exchange homepage (optional)", "http://mail.example.test")
	if err := tt.Click("Discover endpoint"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText(seedInvalidNotice) }, "invalid seed notice")

	typeInto(t, tt, "EWS endpoint", "https://manual.example.test/EWS/Exchange.asmx")
	if view.ewsForm.Endpoint != "https://manual.example.test/EWS/Exchange.asmx" {
		t.Fatalf("Endpoint = %q, want manual entry after a failed discovery", view.ewsForm.Endpoint)
	}
}

func TestEwsSeededDiscoveryConfirmsRedirectAndLeavesEndpointEditable(t *testing.T) {
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(7, "ada@example.test", "https://other.example.test")
	provider := &fakeProvider{discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
		{Kind: appaccount.DiscoveryConfirmationRequired, Confirmation: confirmation},
		{Kind: appaccount.DiscoveryEndpoint, Endpoint: "https://other.example.test/EWS/Exchange.asmx"},
	}}
	view, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Exchange homepage (optional)", "https://mail.example.test")
	if err := tt.Click("Discover endpoint"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool {
		_, hasDialog := tt.AccessByRole(ui.RoleDialog, "")
		return hasDialog && tt.HasText("https://other.example.test")
	}, "redirect confirmation")
	if err := tt.Click("Approve"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Endpoint found. Review it before connecting.") }, "endpoint found")
	if view.ewsForm.Endpoint != "https://other.example.test/EWS/Exchange.asmx" {
		t.Fatalf("Endpoint = %q", view.ewsForm.Endpoint)
	}

	typeInto(t, tt, "EWS endpoint", "https://edited.example.test/EWS/Exchange.asmx")
	if view.ewsForm.Endpoint != "https://edited.example.test/EWS/Exchange.asmx" {
		t.Fatalf("a discovered endpoint must stay editable, got %q", view.ewsForm.Endpoint)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.discoveryCalls) != 2 || provider.discoveryCalls[0].SeedURL() != "https://mail.example.test" ||
		provider.discoveryCalls[1].Action() != appaccount.DiscoveryContinue {
		t.Fatalf("discovery calls = %d", len(provider.discoveryCalls))
	}
}

func TestEwsManualEndpointConnectsWithPrefilledUsernameAfterFailedDiscovery(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrAutodiscoverFailed}
	view, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Exchange homepage (optional)", "https://mail.example.test")
	if err := tt.Click("Discover endpoint"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.ewsForm.DiscoveryStatus == DiscoveryFailed }, "discovery failure")

	typeInto(t, tt, "EWS endpoint", "https://manual.example.test/EWS/Exchange.asmx")
	typeInto(t, tt, "Password", "synthetic-secret")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")

	provider.mu.Lock()
	req := provider.lastConnectRequest
	provider.mu.Unlock()
	input, ok := req.ExchangeEws()
	if !ok || input.Settings().Endpoint() != "https://manual.example.test/EWS/Exchange.asmx" ||
		input.Settings().Username() != "ada@example.test" {
		t.Fatalf("connect settings = endpoint %q username %q", input.Settings().Endpoint(), input.Settings().Username())
	}
}
