package account

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestEwsEndpointConfirmationEscapeDeclinesWithoutConnecting(t *testing.T) {
	view, tt, provider := discoverEndpoint(t, "", "https://other.example.test/EWS/Exchange.asmx")
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")

	tt.Key(0, ui.KeyEscape)

	waitUntil(t, tt, func() bool { return !tt.HasText(endpointConfirmTitle) }, "modal closed by Escape")
	if view.ewsForm == nil || view.ewsForm.DiscoveryStatus != DiscoveryIdle || view.ewsForm.PendingEndpoint != "" {
		t.Fatalf("after Escape: form %+v, want the open form back at idle with nothing pending", view.ewsForm)
	}
	if n := provider.connectCount.Load(); n != 0 || view.Status().Kind == StatusConnecting || view.Status().Kind == StatusConnected {
		t.Fatalf("Escape must not connect (connects %d, status %v)", n, view.Status().Kind)
	}
}

func TestEwsEndpointConfirmationEnterDeclinesByDefault(t *testing.T) {
	view, tt, provider := discoverEndpoint(t, "", "https://other.example.test/EWS/Exchange.asmx")
	waitUntil(t, tt, func() bool { return tt.HasText(endpointConfirmTitle) }, "endpoint confirmation")

	tt.Key(0, ui.KeyEnter)

	waitUntil(t, tt, func() bool { return !tt.HasText(endpointConfirmTitle) }, "modal closed by Enter")
	if n := provider.connectCount.Load(); n != 0 || view.ewsForm == nil || view.ewsForm.DiscoveryStatus != DiscoveryIdle {
		t.Fatalf("a stray Enter must decline, not approve (connects %d)", n)
	}
}

func TestEwsConnectButtonLabelIsTruthfulWhileDiscoveryCancels(t *testing.T) {
	provider := &fakeProvider{}
	view, tt := openEwsForm(t, provider)

	view.commit(func() { view.ewsForm.DiscoveryStatus = DiscoverySearching })
	tt.Frame()
	if !tt.HasText("Connecting…") {
		t.Fatalf("searching must show Connecting…, texts=%q", tt.Texts())
	}

	view.commit(func() { view.ewsForm.DiscoveryStatus = DiscoveryCancelling })
	tt.Frame()
	if tt.HasText("Connecting…") || !tt.HasText("Connect") {
		t.Fatalf("cancelling must show a Connect button, not Connecting…, texts=%q", tt.Texts())
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "Connect"); !ok || !info.Disabled {
		t.Fatalf("the Connect button must stay disabled while cancelling: %+v ok=%t", info, ok)
	}
}
