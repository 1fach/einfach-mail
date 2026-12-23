package account_test

import (
	"errors"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
)

func TestNormalizeExchangeEwsDiscoverySeedAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		raw    string
		url    string
		origin string
	}{
		{"bare host", "mail.example.test", "https://mail.example.test", "mail.example.test"},
		{"bare host trimmed and lowercased", "  Mail.EXAMPLE.test  ", "https://mail.example.test", "mail.example.test"},
		{"bare host explicit 443 dropped", "mail.example.test:443", "https://mail.example.test", "mail.example.test"},
		{"bare host keeps other port", "mail.example.test:8443", "https://mail.example.test:8443", "mail.example.test:8443"},
		{"bare host leading zero port", "mail.example.test:0443", "https://mail.example.test", "mail.example.test"},
		{"bare host with path and query", "mail.example.test:8443/owa/?x=1", "https://mail.example.test:8443/owa/?x=1", "mail.example.test:8443"},
		{"bare IPv4", "192.0.2.10", "https://192.0.2.10", "192.0.2.10"},
		{"bare bracketed IPv6", "[2001:db8::1]", "https://[2001:db8::1]", "[2001:db8::1]"},
		{"bare bracketed IPv6 with port", "[2001:DB8::1]:8443/owa", "https://[2001:db8::1]:8443/owa", "[2001:db8::1]:8443"},
		{"bare bracketed IPv6 default port", "[2001:db8::1]:443", "https://[2001:db8::1]", "[2001:db8::1]"},
		{"https url", "https://mail.example.test", "https://mail.example.test", "mail.example.test"},
		{"https url mixed-case scheme", "HTTPS://Mail.Example.test:443/owa/", "https://mail.example.test/owa/", "mail.example.test"},
		{"https url keeps pox path and query", "https://mail.example.test/Autodiscover/Autodiscover.xml?t=1", "https://mail.example.test/Autodiscover/Autodiscover.xml?t=1", "mail.example.test"},
		{"https single label host", "https://exchange/owa", "https://exchange/owa", "exchange"},
		{"https IPv6", "https://[2001:db8::1]:8443/", "https://[2001:db8::1]:8443/", "[2001:db8::1]:8443"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, origin, err := appaccount.NormalizeExchangeEwsDiscoverySeed(tc.raw)
			if err != nil {
				t.Fatalf("NormalizeExchangeEwsDiscoverySeed(%q) error = %v", tc.raw, err)
			}
			if got == nil || got.String() != tc.url || origin != tc.origin {
				t.Fatalf("NormalizeExchangeEwsDiscoverySeed(%q) = (%v, %q), want (%s, %q)", tc.raw, got, origin, tc.url, tc.origin)
			}
			if strings.Contains(strings.ToLower(got.Path), "/ews/") {
				t.Fatalf("seed %q must never name an EWS path, got %v", tc.raw, got)
			}
		})
	}
}

func TestNormalizeExchangeEwsDiscoverySeedBlank(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", " ", "\t\n "} {
		got, origin, err := appaccount.NormalizeExchangeEwsDiscoverySeed(raw)
		if got != nil || origin != "" || err != nil {
			t.Fatalf("NormalizeExchangeEwsDiscoverySeed(%q) = (%v, %q, %v), want blank", raw, got, origin, err)
		}
	}
}

func TestNormalizeExchangeEwsDiscoverySeedRejects(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, raw string }{
		{"http", "http://mail.example.test"},
		{"ftp", "ftp://mail.example.test"},
		{"scheme-relative", "//mail.example.test"},
		{"scheme with one slash", "https:/mail.example.test"},
		{"opaque https", "https:mail.example.test"},
		{"mailto", "mailto:ada@example.test"},
		{"javascript", "javascript:alert(1)"},
		{"single label", "mail"},
		{"scheme-like pair", "http:80"},
		{"scheme-like pair 443", "https:443"},
		{"email address", "ada@example.test"},
		{"userinfo", "user:secret@mail.example.test"},
		{"url userinfo", "https://user:secret@mail.example.test"},
		{"url user only", "https://user@mail.example.test"},
		{"fragment", "mail.example.test#x"},
		{"url fragment", "https://mail.example.test/owa#x"},
		{"empty url fragment", "https://mail.example.test/#"},
		{"backslash", `mail.example.test\owa`},
		{"url backslash", `https://mail.example.test\owa`},
		{"inner space", "mail example.test"},
		{"inner tab", "mail.example.test\t/owa"},
		{"control character", "mail.example.test\x7f"},
		{"url control character", "https://mail.example.test/\x7f"},
		{"inner non-breaking space", "mail\u00a0.example.test"},
		{"path space", "mail.example.test/owa x"},
		{"url path space", "https://mail.example.test/owa x"},
		{"path non-breaking space", "mail.example.test/o\u00a0wa"},
		{"path backslash", `mail.example.test/o\wa`},
		{"url path backslash", `https://mail.example.test/o\wa`},
		{"path C1 control character", "mail.example.test/o\u0090wa"},
		{"url path C1 control character", "https://mail.example.test/o\u0090wa"},
		{"leading slash", "/owa"},
		{"leading question mark", "?x=1"},
		{"empty host with port", ":443"},
		{"empty port", "mail.example.test:"},
		{"port zero", "mail.example.test:0"},
		{"port too large", "mail.example.test:65536"},
		{"port plus sign", "mail.example.test:+443"},
		{"port minus sign", "mail.example.test:-1"},
		{"port word", "mail.example.test:https"},
		{"url port zero", "https://mail.example.test:0"},
		{"url port too large", "https://mail.example.test:65536"},
		{"url port word", "https://mail.example.test:https"},
		{"extra colon", "mail.example.test:443:443"},
		{"unbracketed IPv6", "2001:db8::1"},
		{"unbracketed IPv6 url", "https://2001:db8::1/"},
		{"bracketed non-IP", "[mail.example.test]"},
		{"bracketed IPv6 bad port", "[2001:db8::1]:0"},
		{"bracketed IPv6 userinfo", "ada@[2001:db8::1]"},
		{"empty label", "mail..example.test"},
		{"trailing dot", "mail.example.test."},
		{"leading dot", ".example.test"},
		{"label starts with hyphen", "-mail.example.test"},
		{"label ends with hyphen", "mail-.example.test"},
		{"underscore", "mail_server.example.test"},
		{"non-ASCII host", "m\u00e4il.example.test"},
		{"label too long", strings.Repeat("a", 64) + ".example.test"},
		{"name too long", strings.Repeat(strings.Repeat("a", 60)+".", 5) + "test"},
		{"url empty host", "https:///owa"},
		{"url single hyphen host", "https://-/"},
		{"too long", "mail.example.test/" + strings.Repeat("a", 2048)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, origin, err := appaccount.NormalizeExchangeEwsDiscoverySeed(tc.raw)
			if !errors.Is(err, appaccount.ErrInvalidDiscoverySeed) || got != nil || origin != "" {
				t.Fatalf("NormalizeExchangeEwsDiscoverySeed(%q) = (%v, %q, %v), want ErrInvalidDiscoverySeed", tc.raw, got, origin, err)
			}
		})
	}
}

func TestExchangeEwsOriginKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		key  string
		ok   bool
	}{
		{"host", "https://mail.example.test/EWS/Exchange.asmx", "mail.example.test", true},
		{"host lowercased", "https://Mail.EXAMPLE.test/EWS", "mail.example.test", true},
		{"explicit 443", "https://mail.example.test:443/EWS", "mail.example.test", true},
		{"other port", "https://mail.example.test:8443/EWS", "mail.example.test:8443", true},
		{"IPv6", "https://[2001:db8::1]/EWS", "[2001:db8::1]", true},
		{"IPv6 with port", "https://[2001:db8::1]:8443/EWS", "[2001:db8::1]:8443", true},
		{"mixed-case scheme", "HTTPS://mail.example.test/", "mail.example.test", true},
		{"http", "http://mail.example.test/EWS", "", false},
		{"userinfo", "https://user@mail.example.test/EWS", "", false},
		{"fragment", "https://mail.example.test/EWS#x", "", false},
		{"opaque", "https:mail.example.test", "", false},
		{"no host", "https:///EWS", "", false},
		{"port zero", "https://mail.example.test:0/EWS", "", false},
		{"port too large", "https://mail.example.test:65536/EWS", "", false},
		{"bare host", "mail.example.test", "", false},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			key, ok := appaccount.ExchangeEwsOriginKey(tc.raw)
			if key != tc.key || ok != tc.ok {
				t.Fatalf("ExchangeEwsOriginKey(%q) = (%q, %t), want (%q, %t)", tc.raw, key, ok, tc.key, tc.ok)
			}
		})
	}
}

func TestValidateExchangeEwsConnectIdentity(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("p", 4096)
	tests := []struct {
		name     string
		mailbox  string
		username string
		password string
		scheme   appaccount.EwsAuthScheme
		valid    bool
	}{
		{"ntlm", "ada@example.test", "ada@example.test", "synthetic-secret", appaccount.EwsAuthNTLM, true},
		{"trims mailbox and username", "  ada@example.test ", " ada ", "synthetic-secret", appaccount.EwsAuthBasic, true},
		{"domain username", "ada@example.test", `EXAMPLE\ada`, "synthetic-secret", appaccount.EwsAuthAutomatic, true},
		{"longest password", "ada@example.test", "ada", long, appaccount.EwsAuthNTLM, true},
		{"bearer needs no username or password", "ada@example.test", "", "", appaccount.EwsAuthBearer, true},
		{"invalid scheme", "ada@example.test", "ada", "synthetic-secret", appaccount.EwsAuthScheme(0), false},
		{"empty mailbox", "  ", "ada", "synthetic-secret", appaccount.EwsAuthNTLM, false},
		{"mailbox with space", "ada @example.test", "ada", "synthetic-secret", appaccount.EwsAuthNTLM, false},
		{"mailbox with control character", "ada\x00@example.test", "ada", "synthetic-secret", appaccount.EwsAuthNTLM, false},
		{"empty username", "ada@example.test", " ", "synthetic-secret", appaccount.EwsAuthNTLM, false},
		{"username with control character", "ada@example.test", "ada\x00", "synthetic-secret", appaccount.EwsAuthNTLM, false},
		{"bearer username with control character", "ada@example.test", "a\x01da", "", appaccount.EwsAuthBearer, false},
		{"empty password", "ada@example.test", "ada", "", appaccount.EwsAuthNTLM, false},
		{"password too long", "ada@example.test", "ada", long + "p", appaccount.EwsAuthNTLM, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := appaccount.ValidateExchangeEwsConnectIdentity(tc.mailbox, tc.username, tc.password, tc.scheme)
			if tc.valid && err != nil {
				t.Fatalf("error = %v, want valid", err)
			}
			if !tc.valid && !errors.Is(err, appaccount.ErrInvalidConnectionDetails) {
				t.Fatalf("error = %v, want ErrInvalidConnectionDetails", err)
			}
		})
	}
}

func TestExchangeEwsConnectionInputSharesThePasswordRule(t *testing.T) {
	t.Parallel()
	settings, err := appaccount.NewExchangeEwsAccountSettings(
		"https://mail.example.test/EWS/Exchange.asmx", "ada@example.test", "ada", appaccount.EwsAuthNTLM)
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{"", strings.Repeat("p", 4097)} {
		if _, err := appaccount.NewExchangeEwsConnectionInput(settings, password); !errors.Is(err, appaccount.ErrInvalidConnectionDetails) {
			t.Fatalf("password of %d bytes: error = %v, want ErrInvalidConnectionDetails", len(password), err)
		}
	}
	if _, err := appaccount.NewExchangeEwsConnectionInput(settings, "synthetic-secret"); err != nil {
		t.Fatal(err)
	}
}
