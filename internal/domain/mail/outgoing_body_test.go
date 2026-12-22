package mail_test

import (
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestOutgoingBodyZeroValueIsEmptyPlainText(t *testing.T) {
	t.Parallel()
	var zero mail.OutgoingBody
	if zero.IsHTML() || zero.BodyFormat() != mail.BodyFormatText || zero.PlainText() != "" || zero.HTML() != "" {
		t.Fatalf("zero body = %v/%q/%q, want empty plain text", zero.BodyFormat(), zero.PlainText(), zero.HTML())
	}
}

func TestPlainOutgoingBodyKeepsTextWithoutHTML(t *testing.T) {
	t.Parallel()
	body := mail.NewPlainOutgoingBody("<b>literal</b> text")
	if body.IsHTML() || body.BodyFormat() != mail.BodyFormatText {
		t.Fatal("a plain body reports HTML")
	}
	if body.PlainText() != "<b>literal</b> text" || body.HTML() != "" {
		t.Fatalf("plain = %q, html = %q", body.PlainText(), body.HTML())
	}
}

func TestHTMLOutgoingBodyCarriesBothParts(t *testing.T) {
	t.Parallel()
	body, err := mail.NewHTMLOutgoingBody("<p>Hello</p>", "Hello")
	if err != nil {
		t.Fatal(err)
	}
	if !body.IsHTML() || body.BodyFormat() != mail.BodyFormatHTML {
		t.Fatal("an HTML body reports plain text")
	}
	if body.HTML() != "<p>Hello</p>" || body.PlainText() != "Hello" {
		t.Fatalf("html = %q, plain = %q", body.HTML(), body.PlainText())
	}
}

func TestEmptyHTMLOutgoingBodyStaysHTML(t *testing.T) {
	t.Parallel()
	body, err := mail.NewHTMLOutgoingBody("", "")
	if err != nil {
		t.Fatal(err)
	}
	if !body.IsHTML() || body.BodyFormat() != mail.BodyFormatHTML || body.HTML() != "" || body.PlainText() != "" {
		t.Fatalf("empty html body = format %v, html %q, plain %q", body.BodyFormat(), body.HTML(), body.PlainText())
	}
	if plain := mail.NewPlainOutgoingBody(""); plain.IsHTML() || plain.BodyFormat() != mail.BodyFormatText {
		t.Fatalf("empty plain body is html: format %v", plain.BodyFormat())
	}
}

func TestHTMLOutgoingBodyBounds(t *testing.T) {
	t.Parallel()
	atLimit := strings.Repeat("a", mail.MaxOutgoingHTMLBytes)
	over := atLimit + "a"
	tests := []struct {
		name        string
		html, plain string
		want        error
	}{
		{"both at the limit", atLimit, atLimit, nil},
		{"html over the limit", over, "x", mail.ErrOutgoingBodyTooLarge},
		{"plain over the limit", "<p>x</p>", over, mail.ErrOutgoingBodyTooLarge},
		{"invalid html", "<p>\xff</p>", "x", mail.ErrInvalidOutgoingBody},
		{"invalid plain", "<p>x</p>", "\xc3\x28", mail.ErrInvalidOutgoingBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := mail.NewHTMLOutgoingBody(tt.html, tt.plain)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestOutgoingBodyRedactsEveryVerb(t *testing.T) {
	t.Parallel()
	body, err := mail.NewHTMLOutgoingBody("<p>private html marker</p>", "private plain marker")
	if err != nil {
		t.Fatal(err)
	}
	redacttest.AssertHides(t, body, "private html marker", "private plain marker")
	redacttest.AssertHides(t, mail.NewPlainOutgoingBody("private plain marker"), "private plain marker")
	if got := body.GoString(); !strings.Contains(got, shared.Redacted) {
		t.Fatalf("GoString = %q, want redacted", got)
	}
}
