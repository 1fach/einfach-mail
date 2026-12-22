package account

import (
	"testing"
)

func TestEwsUnusableDiscoveredEndpointFailsDiscoveryAndOpensAdvanced(t *testing.T) {
	for _, endpoint := range []string{
		"http://example.test/EWS/Exchange.asmx",
		"https://user:secret@example.test/EWS/Exchange.asmx",
		"https://example.test/EWS/Exchange.asmx#x",
	} {
		t.Run(endpoint, func(t *testing.T) {
			view, tt, provider := discoverEndpoint(t, "", endpoint)
			waitUntil(t, tt, func() bool { return view.ewsForm.DiscoveryStatus == DiscoveryFailed }, "discovery failure")
			if !view.ewsForm.AdvancedOpen || view.ewsForm.PendingEndpoint != "" || provider.connectCount.Load() != 0 {
				t.Fatalf("advanced %t pending %q connects %d; want a failure that opens Advanced and never connects",
					view.ewsForm.AdvancedOpen, view.ewsForm.PendingEndpoint, provider.connectCount.Load())
			}
		})
	}
}
