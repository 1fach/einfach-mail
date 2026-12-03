package account_test

import (
	"errors"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestNewExchangeEwsAccountSettingsValidates(t *testing.T) {
	t.Parallel()
	const endpoint = "https://mail.example.test/EWS/Exchange.asmx"
	tests := []struct {
		name     string
		endpoint string
		mailbox  string
		username string
		scheme   appaccount.EwsAuthScheme
		ok       bool
	}{
		{"ntlm", endpoint, "user@example.test", `EXAMPLE\user`, appaccount.EwsAuthNTLM, true},
		{"trimmed", "  " + endpoint + " ", " user@example.test ", " user ", appaccount.EwsAuthAutomatic, true},
		{"bearer without username", endpoint, "user@example.test", "", appaccount.EwsAuthBearer, true},
		{"basic without username", endpoint, "user@example.test", "", appaccount.EwsAuthBasic, false},
		{"http endpoint", "http://mail.example.test/EWS/Exchange.asmx", "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"no host", "https:///EWS", "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"userinfo", "https://user:pass@mail.example.test/EWS", "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"fragment", endpoint + "#x", "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"port zero", "https://mail.example.test:0/EWS", "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"too long", "https://mail.example.test/" + strings.Repeat("a", 2048), "user@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"empty mailbox", endpoint, " ", "user", appaccount.EwsAuthNTLM, false},
		{"mailbox with space", endpoint, "us er@example.test", "user", appaccount.EwsAuthNTLM, false},
		{"control in username", endpoint, "user@example.test", "us\x00er", appaccount.EwsAuthNTLM, false},
		{"invalid scheme", endpoint, "user@example.test", "user", appaccount.EwsAuthScheme(0), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			settings, err := appaccount.NewExchangeEwsAccountSettings(test.endpoint, test.mailbox, test.username, test.scheme)
			if test.ok != (err == nil) {
				t.Fatalf("NewExchangeEwsAccountSettings() error = %v, want ok %t", err, test.ok)
			}
			if err != nil && !errors.Is(err, appaccount.ErrInvalidConnectionDetails) {
				t.Fatalf("error = %v, want ErrInvalidConnectionDetails", err)
			}
			if err == nil && settings.Endpoint() != strings.TrimSpace(test.endpoint) {
				t.Fatalf("Endpoint() = %q", settings.Endpoint())
			}
		})
	}
}

func TestEwsSettingsAndInputRedact(t *testing.T) {
	t.Parallel()
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		"https://private-host.example.test/EWS/Exchange.asmx", "private-mailbox@example.test", "private-user", appaccount.EwsAuthBasic,
	)
	if err != nil {
		t.Fatal(err)
	}
	redacttest.AssertHides(t, settings, "private-host", "private-mailbox", "private-user")
	input, err := appaccount.NewExchangeEwsConnectionInput(settings, "private-password")
	if err != nil {
		t.Fatal(err)
	}
	redacttest.AssertHides(t, input, "private-password", "private-host")
	redacttest.AssertHides(t, appaccount.ExchangeEwsConnectionRequest(input), "private-password", "private-mailbox")
	confirmation := appaccount.NewExchangeEwsDiscoveryConfirmation(7, "private-mailbox@example.test", "https://private-host.example.test/")
	redacttest.AssertHides(t, appaccount.ContinueEwsDiscovery(confirmation), "private-mailbox", "private-host")
	if input.ExposePassword() != "private-password" {
		t.Fatal("ExposePassword() changed the password")
	}
}

func TestEwsConnectionInputNeedsPasswordUnlessBearer(t *testing.T) {
	t.Parallel()
	basic, _ := appaccount.NewExchangeEwsAccountSettings("https://mail.example.test/EWS", "user@example.test", "user", appaccount.EwsAuthBasic)
	if _, err := appaccount.NewExchangeEwsConnectionInput(basic, ""); !errors.Is(err, appaccount.ErrInvalidConnectionDetails) {
		t.Fatalf("NewExchangeEwsConnectionInput(no password) error = %v", err)
	}
	bearer, _ := appaccount.NewExchangeEwsAccountSettings("https://mail.example.test/EWS", "user@example.test", "", appaccount.EwsAuthBearer)
	if _, err := appaccount.NewExchangeEwsConnectionInput(bearer, ""); err != nil {
		t.Fatalf("NewExchangeEwsConnectionInput(bearer) error = %v", err)
	}
}
