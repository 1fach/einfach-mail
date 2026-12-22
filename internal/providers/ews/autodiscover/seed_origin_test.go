package autodiscover

import (
	"net/url"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
)

// The form decides whether a discovered endpoint needs confirmation with
// appaccount.ExchangeEwsOriginKey, and the discoverer trusts origins with
// originKey. Both must name an origin the same way.
func TestOriginKeyMatchesTheApplicationOriginKey(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://mail.example.test/EWS/Exchange.asmx",
		"https://Mail.EXAMPLE.test:443/EWS/Exchange.asmx",
		"https://mail.example.test:8443/EWS/Exchange.asmx",
		"https://[2001:db8::1]/EWS/Exchange.asmx",
		"https://[2001:DB8::1]:8443/EWS/Exchange.asmx",
		"https://mail.example.test:0443/EWS/Exchange.asmx",
		"https://mail.example.test:08443/EWS/Exchange.asmx",
		"https://[2001:db8::1]:0443/EWS/Exchange.asmx",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		want, ok := appaccount.ExchangeEwsOriginKey(raw)
		if !ok || originKey(u) != want {
			t.Fatalf("originKey(%q) = %q, application key = (%q, %t)", raw, originKey(u), want, ok)
		}
	}
}

func TestNormalizeSeedURLNeverGuessesTheEwsEndpoint(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"mail.example.test", "mail.example.test:8443/owa", "https://mail.example.test/EWS/Exchange.asmx", "[2001:db8::1]"} {
		got, err := NormalizeSeedURL(raw)
		if err != nil {
			t.Fatalf("NormalizeSeedURL(%q) error = %v", raw, err)
		}
		if got.Path != poxPath || got.RawQuery != "" || strings.Contains(strings.ToLower(got.String()), "/ews/") {
			t.Fatalf("NormalizeSeedURL(%q) = %v, want the POX path only", raw, got)
		}
	}
}
