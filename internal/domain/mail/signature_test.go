package mail_test

import (
	"errors"
	"strings"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestParseSignatureNormalizesAndKeepsText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"single line", "Synthetic Sender", "Synthetic Sender"},
		{"multi line", "Synthetic Sender\nExample Org", "Synthetic Sender\nExample Org"},
		{"crlf becomes lf", "Synthetic Sender\r\nExample Org\rLast", "Synthetic Sender\nExample Org\nLast"},
		{"edges trimmed", "\n\n  Synthetic Sender  \n\n", "Synthetic Sender"},
		{"tab kept", "Name\tTitle", "Name\tTitle"},
		{"inner blank line kept", "One\n\nTwo", "One\n\nTwo"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sig, err := domainmail.ParseSignature(tc.raw)
			if err != nil {
				t.Fatalf("ParseSignature(%q) failed: %v", tc.raw, err)
			}
			if sig.Text() != tc.want {
				t.Fatalf("Text() = %q, want %q", sig.Text(), tc.want)
			}
			if sig.IsEmpty() {
				t.Fatal("IsEmpty() = true for a signature with text")
			}
		})
	}
}

func TestParseSignatureBlankIsEmpty(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", " ", "\n\n", " \t\r\n "} {
		sig, err := domainmail.ParseSignature(raw)
		if err != nil {
			t.Fatalf("ParseSignature(%q) failed: %v", raw, err)
		}
		if !sig.IsEmpty() || sig.Text() != "" {
			t.Fatalf("ParseSignature(%q) = %q, want empty", raw, sig.Text())
		}
		if got := sig.InitialBody(); got != "" {
			t.Fatalf("empty signature InitialBody() = %q, want empty", got)
		}
	}
	if !(domainmail.Signature{}).IsEmpty() {
		t.Fatal("zero Signature is not empty")
	}
}

func TestParseSignatureLimit(t *testing.T) {
	t.Parallel()

	atLimit := strings.Repeat("é", domainmail.MaxSignatureRunes)
	if sig, err := domainmail.ParseSignature(atLimit); err != nil || sig.Text() != atLimit {
		t.Fatalf("signature of %d runes = (%v, %v), want accepted", domainmail.MaxSignatureRunes, sig.IsEmpty(), err)
	}
	if _, err := domainmail.ParseSignature(atLimit + "x"); !errors.Is(err, domainmail.ErrSignatureTooLong) {
		t.Fatalf("one rune over the limit error = %v, want ErrSignatureTooLong", err)
	}
	// The limit counts characters, not bytes: 1000 four-byte runes fit.
	astral := strings.Repeat("😀", domainmail.MaxSignatureRunes)
	if _, err := domainmail.ParseSignature(astral); err != nil {
		t.Fatalf("1000 astral runes error = %v, want accepted", err)
	}
}

func TestParseSignatureRejectsControlAndInvalidUTF8(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		"Name\x00Org",
		"Name\x1bOrg",
		"Name\x7fOrg",
		"Name‮Org",
		"Name\xffOrg",
	} {
		if _, err := domainmail.ParseSignature(raw); !errors.Is(err, domainmail.ErrSignatureInvalid) {
			t.Errorf("ParseSignature(%q) error = %v, want ErrSignatureInvalid", raw, err)
		}
	}
}

func TestSignatureInitialBodyUsesStandardDelimiter(t *testing.T) {
	t.Parallel()

	sig, err := domainmail.ParseSignature("Synthetic Sender\nExample Org")
	if err != nil {
		t.Fatalf("ParseSignature failed: %v", err)
	}
	want := "\n\n-- \nSynthetic Sender\nExample Org"
	if got := sig.InitialBody(); got != want {
		t.Fatalf("InitialBody() = %q, want %q", got, want)
	}
	if !strings.Contains(sig.InitialBody(), "\n-- \n") {
		t.Fatal("delimiter must be dash dash space newline")
	}
}

func TestSignatureHidesTextWhenFormatted(t *testing.T) {
	t.Parallel()

	sig, err := domainmail.ParseSignature("signature-marker-text")
	if err != nil {
		t.Fatalf("ParseSignature failed: %v", err)
	}
	redacttest.AssertHides(t, sig, "signature-marker-text")
}
