package account

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
)

const endpointConfirmTitle = "Confirm Exchange Server endpoint"

func discoverEndpoint(t *testing.T, mailServer, endpoint string) (*View, *ui.Tester, *fakeProvider) {
	t.Helper()
	provider := &fakeProvider{discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
		{Kind: appaccount.DiscoveryEndpoint, Endpoint: endpoint},
	}}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if mailServer != "" {
		typeInto(t, tt, "Mail server (optional)", mailServer)
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return view, tt, provider
}

func TestEwsDiscoveredEndpointOriginGate(t *testing.T) {
	tests := []struct {
		name       string
		mailServer string
		endpoint   string
		wantAsk    bool
	}{
		{"mailbox domain", "", "https://example.test/EWS/Exchange.asmx", false},
		{"mailbox domain explicit 443", "", "https://EXAMPLE.test:443/EWS/Exchange.asmx", false},
		{"autodiscover host of the domain", "", "https://autodiscover.example.test/EWS/Exchange.asmx", false},
		{"mail server origin", "mail.partner.example.test", "https://mail.partner.example.test/EWS/Exchange.asmx", false},
		{"mail server origin with port", "mail.partner.example.test:8443", "https://mail.partner.example.test:8443/EWS/Exchange.asmx", false},
		{"other host of the domain", "", "https://mail.example.test/EWS/Exchange.asmx", true},
		{"mail server host on another port", "mail.partner.example.test", "https://mail.partner.example.test:8443/EWS/Exchange.asmx", true},
		{"mailbox domain on another port", "", "https://example.test:8443/EWS/Exchange.asmx", true},
		{"unrelated host", "mail.partner.example.test", "https://other.example.test/EWS/Exchange.asmx", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			view, tt, provider := discoverEndpoint(t, tc.mailServer, tc.endpoint)
			if tc.wantAsk {
				waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")
				if view.ewsForm.PendingEndpoint != tc.endpoint || provider.connectCount.Load() != 0 {
					t.Fatalf("pending = %q, connects = %d; an unapproved origin must wait for approval",
						view.ewsForm.PendingEndpoint, provider.connectCount.Load())
				}
				return
			}
			waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")
			if tt.HasText(endpointConfirmTitle) {
				t.Fatal("an approved origin must not ask again")
			}
		})
	}
}

func TestEwsEndpointConfirmationApproveConnectsAndCancelDoesNot(t *testing.T) {
	const endpoint = "https://other.example.test/EWS/Exchange.asmx"

	view, tt, provider := discoverEndpoint(t, "", endpoint)
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")
	if !tt.HasText("Allow Einfach Mail to connect to " + endpoint + " for ada@example.test?") {
		t.Fatalf("missing bearer prompt, texts=%q", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return !tt.HasText(endpointConfirmTitle) }, "modal closed")
	if view.ewsForm.DiscoveryStatus != DiscoveryIdle || view.ewsForm.PendingEndpoint != "" || view.ewsForm.DiscoveredEndpoint != endpoint {
		t.Fatalf("after cancel: status %v pending %q discovered %q", view.ewsForm.DiscoveryStatus, view.ewsForm.PendingEndpoint, view.ewsForm.DiscoveredEndpoint)
	}
	if provider.connectCount.Load() != 0 || view.Status().Kind == StatusConnecting || view.Status().Kind == StatusConnected {
		t.Fatalf("cancelling the endpoint confirmation must not connect (connects %d, status %v)", provider.connectCount.Load(), view.Status().Kind)
	}

	provider.mu.Lock()
	provider.discoveryResults = []appaccount.ExchangeEwsDiscoveryResult{{Kind: appaccount.DiscoveryEndpoint, Endpoint: endpoint}}
	provider.mu.Unlock()
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "second endpoint confirmation")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected after approval")
	provider.mu.Lock()
	defer provider.mu.Unlock()
	in, ok := provider.lastConnectRequest.ExchangeEws()
	if !ok || in.Settings().Endpoint() != endpoint {
		t.Fatalf("connected to %+v, want the approved endpoint", provider.lastConnectRequest)
	}
}

func TestEwsEndpointConfirmationPromptNamesCredentialsForPasswordSchemes(t *testing.T) {
	const endpoint = "https://other.example.test/EWS/Exchange.asmx"
	provider := &fakeProvider{discoveryResults: []appaccount.ExchangeEwsDiscoveryResult{
		{Kind: appaccount.DiscoveryEndpoint, Endpoint: endpoint},
	}}
	_, tt := openEwsForm(t, provider)
	typeInto(t, tt, "Mailbox address", "ada@example.test")
	typeInto(t, tt, "Password", "synthetic-secret")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	want := "Allow Einfach Mail to connect to " + endpoint + " with ada@example.test and your sign-in credentials?"
	waitUntil(t, tt, func() bool { return tt.HasText(want) }, "credential prompt")
}

func TestEwsManualEndpointSkipsAutodiscover(t *testing.T) {
	provider := &fakeProvider{}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	typeInto(t, tt, "Mail server (optional)", "mail.partner.example.test")
	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	settleAdvanced(tt)
	typeInto(t, tt, "Server URL (optional)", "https://manual.example.test/EWS/Exchange.asmx")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.Status().Kind == StatusConnected }, "connected")
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if n := len(provider.discoveryCalls); n != 0 {
		t.Fatalf("a manual endpoint made %d Autodiscover calls", n)
	}
	in, ok := provider.lastConnectRequest.ExchangeEws()
	if !ok || in.Settings().Endpoint() != "https://manual.example.test/EWS/Exchange.asmx" {
		t.Fatalf("connect request = %+v", provider.lastConnectRequest)
	}
}

func TestEwsInvalidIdentityBlocksAutodiscover(t *testing.T) {
	tests := []struct {
		name     string
		mailbox  string
		password string
	}{
		{"missing password", "ada@example.test", ""},
		{"mailbox with a space", "ada @example.test", "synthetic-secret"},
		{"mailbox without a domain", "ada", "synthetic-secret"},
		{"empty mailbox", "", "synthetic-secret"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &fakeProvider{}
			view, tt := openEwsForm(t, provider)
			typeInto(t, tt, "Mailbox address", tc.mailbox)
			typeInto(t, tt, "Password", tc.password)
			if err := tt.Click("Connect"); err != nil {
				t.Fatal(err)
			}
			if !errors.Is(view.Status().Error, appaccount.ErrInvalidConnectionDetails) {
				t.Fatalf("status = %+v, want invalid connection details", view.Status())
			}
			if n := len(provider.discoveryCalls); n != 0 || provider.connectCount.Load() != 0 {
				t.Fatalf("invalid identity made %d discovery and %d connect calls", n, provider.connectCount.Load())
			}
			tt.Frame()
			message := OperationErrorMessage(appaccount.ErrInvalidConnectionDetails)
			if got := countText(tt, message); got != 1 {
				t.Errorf("the refusal is on screen %d times, want once in the form; texts %q", got, tt.Texts())
			}
		})
	}
}

func TestEwsEditingInputsClearsTheDiscoveredEndpoint(t *testing.T) {
	const endpoint = "https://other.example.test/EWS/Exchange.asmx"
	for _, field := range []string{"Mailbox address", "Mail server (optional)", "Server URL (optional)"} {
		t.Run(field, func(t *testing.T) {
			view, tt, _ := discoverEndpoint(t, "", endpoint)
			waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")
			if err := tt.Click("Cancel"); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, tt, func() bool { return !tt.HasText(endpointConfirmTitle) }, "modal closed")
			if err := tt.Click("Advanced"); err != nil {
				t.Fatal(err)
			}
			settleAdvanced(tt)
			if !tt.HasText("Server found: " + endpoint) {
				t.Fatalf("missing discovered endpoint caption, texts=%q", tt.Texts())
			}

			typeInto(t, tt, field, "x")
			tt.Frame()
			if view.ewsForm.DiscoveredEndpoint != "" || tt.HasText("Server found: "+endpoint) {
				t.Fatalf("editing %q left a stale discovered endpoint %q", field, view.ewsForm.DiscoveredEndpoint)
			}
		})
	}
}

func TestEwsDiscoveryFailureOpensAdvancedOnlyWhenAManualEndpointHelps(t *testing.T) {
	tests := []struct {
		err      error
		wantOpen bool
	}{
		{appaccount.ErrAutodiscoverFailed, true},
		{appaccount.ErrAutodiscoverAuthRequired, true},
		{appaccount.ErrInvalidDiscoverySeed, false},
		{appshared.ErrServiceUnavailable, false},
	}
	for _, tc := range tests {
		t.Run(tc.err.Error(), func(t *testing.T) {
			provider := &fakeProvider{discoveryErr: tc.err}
			view, tt := openEwsForm(t, provider)
			fillBearerIdentity(t, tt)
			if view.ewsForm.AdvancedOpen {
				t.Fatal("Advanced must start collapsed")
			}
			if err := tt.Click("Connect"); err != nil {
				t.Fatal(err)
			}
			waitUntil(t, tt, func() bool {
				return view.ewsForm.DiscoveryStatus == DiscoveryFailed || view.ewsForm.MailServerError != ""
			}, "discovery failure")
			if view.ewsForm.AdvancedOpen != tc.wantOpen {
				t.Fatalf("AdvancedOpen = %t, want %t", view.ewsForm.AdvancedOpen, tc.wantOpen)
			}
		})
	}
}

func TestEwsConnectRestartsDiscoveryAfterAFailure(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrAutodiscoverFailed}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.ewsForm.DiscoveryStatus == DiscoveryFailed }, "first failure")
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool {
		provider.mu.Lock()
		defer provider.mu.Unlock()
		return len(provider.discoveryCalls) == 2
	}, "second discovery attempt")
}

func TestEwsCancelFormDuringEndpointConfirmationWipesDiscoveryState(t *testing.T) {
	view, tt, provider := discoverEndpoint(t, "mail.partner.example.test", "https://other.example.test/EWS/Exchange.asmx")
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")
	form := view.ewsForm
	form.Password = "synthetic-secret"

	view.CancelEwsForm()
	if view.ewsForm != nil {
		t.Fatal("expected the form closed")
	}
	if form.Password != "" || form.PendingEndpoint != "" || form.DiscoveredEndpoint != "" || form.approvedOrigins != nil {
		t.Fatalf("closed form kept state: password %q pending %q discovered %q approved %v",
			form.Password, form.PendingEndpoint, form.DiscoveredEndpoint, form.approvedOrigins)
	}
	if provider.connectCount.Load() != 0 {
		t.Fatal("closing the form must not connect")
	}
}

func TestEwsConnectIsIgnoredWhileAnEndpointAwaitsConfirmation(t *testing.T) {
	view, tt, provider := discoverEndpoint(t, "", "https://other.example.test/EWS/Exchange.asmx")
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")

	view.ConnectEws()

	provider.mu.Lock()
	defer provider.mu.Unlock()
	if n := len(provider.discoveryCalls); n != 1 || view.ewsForm.DiscoveryStatus != DiscoveryConfirmEndpoint {
		t.Fatalf("Connect during confirmation: %d discovery calls, status %v", n, view.ewsForm.DiscoveryStatus)
	}
}

func TestEwsConnectClearsAStaleDiscoveryFailure(t *testing.T) {
	provider := &fakeProvider{discoveryErr: appaccount.ErrAutodiscoverFailed, connectGate: make(chan struct{})}
	view, tt := openEwsForm(t, provider)
	fillBearerIdentity(t, tt)
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, tt, func() bool { return view.ewsForm.DiscoveryStatus == DiscoveryFailed }, "discovery failure")
	if view.ewsForm.DiscoveryError == "" {
		t.Fatal("expected a discovery failure message")
	}

	view.ewsForm.ManualEndpoint = "https://manual.example.test/EWS/Exchange.asmx"
	view.ConnectEws()
	t.Cleanup(func() { close(provider.connectGate) })

	if view.ewsForm.DiscoveryStatus != DiscoveryIdle || view.ewsForm.DiscoveryError != "" {
		t.Fatalf("a manual connect kept the old discovery failure: status %v error %q", view.ewsForm.DiscoveryStatus, view.ewsForm.DiscoveryError)
	}
}

func TestTheApprovalQuestionsSetOnlyTheHostInSemibold(t *testing.T) {
	text := func(runs []components.Run) (whole string, strong []string) {
		for _, r := range runs {
			whole += r.Text
			if r.Strong {
				strong = append(strong, r.Text)
			}
		}
		return whole, strong
	}
	withoutCredentials := appaccount.NewExchangeEwsDiscoveryConfirmation(1, "ada@example.test", "https://autodiscover.example.test")
	withCredentials := withoutCredentials.WithSendsCredentials(true)
	for name, tc := range map[string]struct {
		runs      []components.Run
		sentence  string
		strongRun string
	}{
		"endpoint with credentials": {
			endpointRuns("https://mail.example.test/EWS/Exchange.asmx", "ada@example.test", appaccount.EwsAuthBasic),
			"Allow Einfach Mail to connect to https://mail.example.test/EWS/Exchange.asmx with ada@example.test and your sign-in credentials?",
			"https://mail.example.test/EWS/Exchange.asmx",
		},
		"endpoint with Bearer": {
			endpointRuns("https://mail.example.test/EWS/Exchange.asmx", "ada@example.test", appaccount.EwsAuthBearer),
			"Allow Einfach Mail to connect to https://mail.example.test/EWS/Exchange.asmx for ada@example.test?",
			"https://mail.example.test/EWS/Exchange.asmx",
		},
		"autodiscover with credentials": {
			discoveryRuns(&withCredentials),
			"Allow Autodiscover to contact https://autodiscover.example.test with ada@example.test and your sign-in credentials if requested?",
			"https://autodiscover.example.test",
		},
		"autodiscover without credentials": {
			discoveryRuns(&withoutCredentials),
			"Send ada@example.test to https://autodiscover.example.test to continue Autodiscover?",
			"https://autodiscover.example.test",
		},
	} {
		t.Run(name, func(t *testing.T) {
			whole, strong := text(tc.runs)
			if whole != tc.sentence {
				t.Errorf("sentence = %q, want %q", whole, tc.sentence)
			}
			if len(strong) != 1 || strong[0] != tc.strongRun {
				t.Errorf("strong runs = %q, want only %q", strong, tc.strongRun)
			}
		})
	}
}
