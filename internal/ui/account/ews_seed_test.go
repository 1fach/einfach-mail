package account

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/ui/theme"
)

const (
	seedPreviewPrefix = "Autodiscover will contact "
	seedInvalidHint   = "Enter a mail server hostname such as mail.example.com, or an HTTPS URL."
	seedInvalidNotice = "Enter a valid mail server hostname or HTTPS URL, or leave it blank."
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
	tt := newTester(t, renderAccount(view), 1000, 900)
	if err := tt.Click("Connect Exchange Server…"); err != nil {
		t.Fatalf("open EWS form: %v", err)
	}
	return view, tt
}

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

func TestEwsMailServerPreviewNamesTheHostBeforeDiscovery(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	if !tt.HasText("Mail server (optional)") {
		t.Fatalf("missing mail server field, texts=%q", tt.Texts())
	}
	if hasSeedText(tt) {
		t.Fatalf("a blank mail server must show no hint, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Mail server (optional)", "  https://Mail.Example.test:8443/owa  ")
	tt.Frame()
	if !tt.HasText(seedPreviewPrefix + "mail.example.test:8443 first.") {
		t.Fatalf("missing host preview, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Mail server (optional)", "Mail.Example.test")
	tt.Frame()
	if !tt.HasText(seedPreviewPrefix + "mail.example.test first.") {
		t.Fatalf("a bare hostname must preview its host, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Mail server (optional)", "http://mail.example.test")
	tt.Frame()
	if !tt.HasText(seedInvalidHint) || tt.HasText(seedPreviewPrefix+"mail.example.test first.") {
		t.Fatalf("missing invalid-server hint, texts=%q", tt.Texts())
	}

	typeInto(t, tt, "Mail server (optional)", "")
	tt.Frame()
	if hasSeedText(tt) {
		t.Fatalf("a cleared mail server must show no hint, texts=%q", tt.Texts())
	}
	if n := len(provider.discoveryCalls); n != 0 {
		t.Fatalf("typing a mail server started %d discovery calls", n)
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

// settleAdvanced finishes the Advanced disclosure animation so its fields have an area.
func settleAdvanced(tt *ui.Tester) {
	tt.Advance(time.Second)
	tt.Frame()
}

func fillBearerIdentity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	if err := tt.Click("Bearer"); err != nil {
		t.Fatalf("select Bearer: %v", err)
	}
}

func TestEwsDiscoveryForwardsTheNormalizedMailServer(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	typeInto(t, tt, "Mail server (optional)", "  Mail.Example.test  ")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Confirm Exchange Server endpoint") }, "endpoint confirmation")

	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.discoveryCalls) != 1 {
		t.Fatalf("discovery calls = %d", len(provider.discoveryCalls))
	}
	call := provider.discoveryCalls[0]
	if call.Action() != appaccount.DiscoveryStart || call.MailboxAddress() != "ada@example.test" || call.SeedURL() != "https://mail.example.test" {
		t.Fatalf("discovery call = action %v mailbox %q seed %q", call.Action(), call.MailboxAddress(), call.SeedURL())
	}
}

func TestEwsDiscoveryWithoutMailServerSendsNoSeedURL(t *testing.T) {
	provider := &fakeProvider{}
	_, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText("Confirm Exchange Server endpoint") }, "endpoint confirmation")
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if got := provider.discoveryCalls[0].SeedURL(); got != "" {
		t.Fatalf("SeedURL = %q, want none", got)
	}
}

func TestEwsInvalidMailServerIsSaidOnceInRedUnderItsFieldInPlaceOfTheHint(t *testing.T) {
	provider := &fakeProvider{}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	typeInto(t, tt, "Mail server (optional)", "http://mail.example.test")
	field, ok := tt.AccessByRole(ui.RoleTextField, "Mail server (optional)")
	if !ok {
		t.Fatalf("no mail server field; texts %q", tt.Texts())
	}
	if hasDangerBorder(tt, field.Bounds) {
		t.Fatal("the field is red before Connect was pressed")
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText(seedInvalidNotice) }, "invalid mail server message")
	if n := len(provider.discoveryCalls); n != 0 {
		t.Fatalf("an invalid mail server started %d discovery calls", n)
	}
	if view.ewsForm.AdvancedOpen {
		t.Fatal("an invalid mail server is not fixed by a manual endpoint, so Advanced must stay closed")
	}
	if got := countText(tt, seedInvalidNotice); got != 1 {
		t.Errorf("the message is said %d times, want once", got)
	}
	if tt.HasText(seedInvalidHint) {
		t.Error("the hint stays beside the message")
	}
	if !hasDangerBorder(tt, field.Bounds) {
		t.Error("the field has no red border")
	}
	at, _ := tt.Find(seedInvalidNotice)
	if gap := at.Y - (field.Bounds.Y + field.Bounds.H); gap < 0 || gap > 12 {
		t.Errorf("the message is %.0f px from the bottom of its field, want right under it", gap)
	}
	if _, alert := tt.AccessByRole(ui.RoleAlert, seedInvalidNotice); !alert {
		t.Error("the message is not announced as an alert")
	}

	typeInto(t, tt, "Mail server (optional)", "http://mail.example.test/x")
	tt.Frame()
	if tt.HasText(seedInvalidNotice) || hasDangerBorder(tt, field.Bounds) || !tt.HasText(seedInvalidHint) {
		t.Errorf("editing the server must bring back the hint and the normal border; texts %q", tt.Texts())
	}
}

// hasDangerBorder is whether the edge of bounds is drawn in the danger color.
func hasDangerBorder(tt *ui.Tester, bounds ui.Rect) bool {
	want := theme.For(false).Danger.Base
	img := tt.Image()
	x := int(bounds.X + bounds.W/2)
	for y := int(bounds.Y) - 1; y <= int(bounds.Y)+2; y++ {
		got := img.RGBAAt(x, y)
		if absDiff(got.R, want.R) < 24 && absDiff(got.G, want.G) < 24 && absDiff(got.B, want.B) < 24 {
			return true
		}
	}
	return false
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestEwsSeededDiscoveryConfirmsRedirectAndConnectsToTheApprovedHost(t *testing.T) {
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(7, "ada@example.test", "https://other.example.test")
	provider := &fakeProvider{discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
		{Kind: appaccount.DiscoveryConfirmationRequired, Confirmation: confirmation},
		{Kind: appaccount.DiscoveryEndpoint, Endpoint: "https://other.example.test/EWS/Exchange.asmx"},
	}}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	typeInto(t, tt, "Mail server (optional)", "https://mail.example.test")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool {
		_, hasDialog := tt.AccessByRole(ui.RoleDialog, "")
		return hasDialog && tt.HasText("https://other.example.test")
	}, "redirect confirmation")
	if err := tt.Click("Approve"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")

	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.discoveryCalls) != 2 || provider.discoveryCalls[0].SeedURL() != "https://mail.example.test" ||
		provider.discoveryCalls[1].Action() != appaccount.DiscoveryContinue {
		t.Fatalf("discovery calls = %d", len(provider.discoveryCalls))
	}
	in, ok := provider.lastConnectRequest.ExchangeEws()
	if !ok || in.Settings().Endpoint() != "https://other.example.test/EWS/Exchange.asmx" {
		t.Fatalf("connect request = %+v, want the discovered endpoint on the approved host", provider.lastConnectRequest)
	}
}

func TestEwsManualEndpointConnectsWithPrefilledUsernameAfterFailedDiscovery(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrAutodiscoverFailed}
	view, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Mail server (optional)", "https://mail.example.test")
	typeInto(t, tt, "Password", "synthetic-secret")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.ewsForm.DiscoveryStatus == DiscoveryFailed }, "discovery failure")
	if !view.ewsForm.AdvancedOpen {
		t.Fatal("a failed Autodiscover must open Advanced")
	}

	settleAdvanced(tt)
	typeInto(t, tt, "Server URL (optional)", "https://manual.example.test/EWS/Exchange.asmx")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")

	provider.mu.Lock()
	req := provider.lastConnectRequest
	calls := len(provider.discoveryCalls)
	provider.mu.Unlock()
	input, ok := req.ExchangeEws()
	if !ok || input.Settings().Endpoint() != "https://manual.example.test/EWS/Exchange.asmx" ||
		input.Settings().Username() != "ada@example.test" {
		t.Fatalf("connect settings = endpoint %q username %q", input.Settings().Endpoint(), input.Settings().Username())
	}
	if calls != 1 {
		t.Fatalf("discovery calls = %d, want only the failed first attempt", calls)
	}
}
