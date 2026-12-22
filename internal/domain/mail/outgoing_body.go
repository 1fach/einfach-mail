package mail

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxOutgoingHTMLBytes bounds the HTML fragment and the plain-text companion of
// one outgoing message body.
const MaxOutgoingHTMLBytes = 2 * 1024 * 1024

// ErrOutgoingBodyTooLarge reports an outgoing body above MaxOutgoingHTMLBytes.
var ErrOutgoingBodyTooLarge = errors.New("the message body is too large")

// ErrInvalidOutgoingBody reports an outgoing body that is not valid UTF-8.
var ErrInvalidOutgoingBody = errors.New("the message body is not valid text")

// BodyFormat is the format an outgoing message body is written in.
type BodyFormat int

const (
	// BodyFormatText is a plain-text body. It is the zero value and the default.
	BodyFormatText BodyFormat = iota
	// BodyFormatHTML is a sanitized HTML fragment with a plain-text companion.
	BodyFormatHTML
)

// OutgoingBody is an immutable outgoing message body: plain text, or an HTML
// fragment with its plain-text companion. The zero value is an empty plain-text
// body. The domain bounds an HTML body but never sanitizes it: the application
// sanitizes it before it reaches a provider.
type OutgoingBody struct {
	format BodyFormat
	plain  string
	html   string
}

// NewPlainOutgoingBody creates a plain-text body without interpreting it as markup.
func NewPlainOutgoingBody(plain string) OutgoingBody {
	return OutgoingBody{format: BodyFormatText, plain: plain}
}

// NewHTMLOutgoingBody creates an HTML body from a fragment and its plain-text
// companion. It refuses text that is not valid UTF-8 and either part above
// MaxOutgoingHTMLBytes.
func NewHTMLOutgoingBody(htmlFragment, plainText string) (OutgoingBody, error) {
	if !utf8.ValidString(htmlFragment) || !utf8.ValidString(plainText) {
		return OutgoingBody{}, ErrInvalidOutgoingBody
	}
	if len(htmlFragment) > MaxOutgoingHTMLBytes || len(plainText) > MaxOutgoingHTMLBytes {
		return OutgoingBody{}, ErrOutgoingBodyTooLarge
	}
	return OutgoingBody{format: BodyFormatHTML, plain: plainText, html: htmlFragment}, nil
}

// BodyFormat returns the body's format. fmt.Formatter already owns the name
// Format, which prints the redacted form.
func (b OutgoingBody) BodyFormat() BodyFormat { return b.format }

// IsHTML reports whether the body carries an HTML fragment.
func (b OutgoingBody) IsHTML() bool { return b.format == BodyFormatHTML }

// PlainText returns the plain-text body, or the companion of an HTML body.
func (b OutgoingBody) PlainText() string { return b.plain }

// HTML returns the HTML fragment, empty for a plain-text body.
func (b OutgoingBody) HTML() string { return b.html }

func (OutgoingBody) String() string { return "OutgoingBody(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (b OutgoingBody) GoString() string { return b.String() }

// Format prints the redacted form for every verb.
func (b OutgoingBody) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, b.String()) }
