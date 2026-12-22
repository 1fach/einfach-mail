package autodiscover

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeSeedURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \t\n ", ""},
		{"bare host", "https://mail.example.test", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"root path", "https://mail.example.test/", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"owa trailing slash", "https://mail.example.test/owa/", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"owa non-443 port", "https://mail.example.test:8443/owa", "https://mail.example.test:8443/autodiscover/autodiscover.xml"},
		{"explicit 443 dropped", "https://mail.example.test:443/owa", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"host lowercased and trimmed", "  https://Mail.EXAMPLE.test/OWA  ", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"homepage query cleared", "https://mail.example.test/owa/?realm=x", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"explicit pox path keeps case and query", "https://mail.example.test/Autodiscover/Autodiscover.xml?tenant=x", "https://mail.example.test/Autodiscover/Autodiscover.xml?tenant=x"},
		{"bare host", "mail.example.test", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"bare host explicit 443", "Mail.Example.test:443", "https://mail.example.test/autodiscover/autodiscover.xml"},
		{"bare host keeps port", "mail.example.test:8443/owa", "https://mail.example.test:8443/autodiscover/autodiscover.xml"},
		{"explicit pox path under prefix", "https://mail.example.test/legacy/autodiscover/autodiscover.xml", "https://mail.example.test/legacy/autodiscover/autodiscover.xml"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeSeedURL(tc.raw)
			if err != nil {
				t.Fatalf("NormalizeSeedURL(%q) error = %v", tc.raw, err)
			}
			switch {
			case tc.want == "" && got != nil:
				t.Fatalf("NormalizeSeedURL(%q) = %v, want nil", tc.raw, got)
			case tc.want != "" && (got == nil || got.String() != tc.want):
				t.Fatalf("NormalizeSeedURL(%q) = %v, want %s", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNormalizeSeedURLRejects(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, raw string }{
		{"http", "http://mail.example.test"},
		{"schemeless single label", "mail"},
		{"schemeless bad port", "mail.example.test:0"},
		{"other scheme", "ftp://mail.example.test"},
		{"userinfo", "https://user:secret@mail.example.test"},
		{"user only", "https://user@mail.example.test"},
		{"fragment", "https://mail.example.test/owa#frag"},
		{"empty fragment", "https://mail.example.test/owa#"},
		{"opaque", "https:mail.example.test"},
		{"empty host", "https:///owa"},
		{"port zero", "https://mail.example.test:0"},
		{"port too large", "https://mail.example.test:65536"},
		{"port not numeric", "https://mail.example.test:https"},
		{"too long", "https://mail.example.test/" + strings.Repeat("a", maxRedirectURLBytes)},
		{"control character", "https://mail.example.test/\x7f"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeSeedURL(tc.raw)
			if !errors.Is(err, ErrInvalidSeed) || got != nil {
				t.Fatalf("NormalizeSeedURL(%q) = %v, %v; want ErrInvalidSeed", tc.raw, got, err)
			}
		})
	}
}
