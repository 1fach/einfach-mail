package account_test

import (
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestDiscoveryRequestCarriesSeedURLRedacted(t *testing.T) {
	t.Parallel()
	req := appaccount.StartEwsDiscovery("private-mailbox@example.test")
	if req.SeedURL() != "" {
		t.Fatalf("default SeedURL = %q", req.SeedURL())
	}
	seeded := req.WithSeedURL("https://private-host.example.test/owa")
	if seeded.SeedURL() != "https://private-host.example.test/owa" || seeded.Action() != appaccount.DiscoveryStart ||
		seeded.MailboxAddress() != "private-mailbox@example.test" {
		t.Fatalf("seeded request = action %v mailbox %q seed %q", seeded.Action(), seeded.MailboxAddress(), seeded.SeedURL())
	}
	if req.SeedURL() != "" {
		t.Fatal("WithSeedURL must not mutate the receiver")
	}
	redacttest.AssertHides(t, seeded, "private-host", "private-mailbox")

	creds, err := appaccount.NewExchangeEwsDiscoveryCredentials("private-user", "private-password", appaccount.EwsAuthNTLM)
	if err != nil {
		t.Fatal(err)
	}
	withCreds := appaccount.StartEwsDiscoveryWithCredentials("a@example.test", creds).WithSeedURL("https://private-host.example.test")
	if got, ok := withCreds.Credentials(); !ok || got.Username() != "private-user" || withCreds.SeedURL() == "" {
		t.Fatalf("credentials or seed lost: %+v %t %q", got, ok, withCreds.SeedURL())
	}
}

func TestExchangeEwsDiscoverySeedHost(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		host string
		ok   bool
	}{
		{"bare host", "https://mail.example.test", "mail.example.test", true},
		{"trimmed and lowercased", "  https://Mail.EXAMPLE.test/owa/  ", "mail.example.test", true},
		{"explicit 443 dropped", "https://mail.example.test:443/owa", "mail.example.test", true},
		{"non-default port kept", "https://mail.example.test:8443/owa", "mail.example.test:8443", true},
		{"autodiscover url with query", "https://mail.example.test/Autodiscover/Autodiscover.xml?x=1", "mail.example.test", true},
		{"empty", "", "", false},
		{"whitespace", "  ", "", false},
		{"http", "http://mail.example.test", "", false},
		{"bare host", "Mail.Example.test", "mail.example.test", true},
		{"bare host with port", "mail.example.test:8443", "mail.example.test:8443", true},
		{"single label", "mail", "", false},
		{"userinfo", "https://user:secret@mail.example.test", "", false},
		{"fragment", "https://mail.example.test/#x", "", false},
		{"opaque", "https:mail.example.test", "", false},
		{"empty host", "https:///owa", "", false},
		{"port zero", "https://mail.example.test:0", "", false},
		{"port too large", "https://mail.example.test:65536", "", false},
		{"too long", "https://mail.example.test/" + strings.Repeat("a", 2048), "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			host, ok := appaccount.ExchangeEwsDiscoverySeedHost(tc.raw)
			if host != tc.host || ok != tc.ok {
				t.Fatalf("ExchangeEwsDiscoverySeedHost(%q) = (%q, %t), want (%q, %t)", tc.raw, host, ok, tc.host, tc.ok)
			}
		})
	}
}
