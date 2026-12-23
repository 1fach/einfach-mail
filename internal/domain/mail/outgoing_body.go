package mail

import (
	"errors"
	"fmt"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxOutgoingHTMLBytes bounds each part of an HTML body: the fragment and the
// plain-text companion.
const MaxOutgoingHTMLBytes = 2 * 1024 * 1024

var ErrOutgoingBodyTooLarge = errors.New("the message body is too large")

var ErrInvalidOutgoingBody = errors.New("the message body is not valid text")

type BodyFormat int

const (
	// BodyFormatText is the zero value.
	BodyFormatText BodyFormat = iota
	// BodyFormatHTML is a sanitized HTML fragment with a plain-text companion.
	BodyFormatHTML
)

// OutgoingBody is plain text, or an HTML fragment with its plain-text companion.
// The zero value is empty plain text. The domain bounds HTML but never
// sanitizes it: the application does that before it reaches a provider.
type OutgoingBody struct {
	format BodyFormat
	plain  string
	html   string
}

func NewPlainOutgoingBody(plain string) OutgoingBody {
	return OutgoingBody{format: BodyFormatText, plain: plain}
}

// NewHTMLOutgoingBody returns ErrInvalidOutgoingBody or ErrOutgoingBodyTooLarge
// for bad input.
func NewHTMLOutgoingBody(htmlFragment, plainText string) (OutgoingBody, error) {
	if !utf8.ValidString(htmlFragment) || !utf8.ValidString(plainText) {
		return OutgoingBody{}, ErrInvalidOutgoingBody
	}
	if len(htmlFragment) > MaxOutgoingHTMLBytes || len(plainText) > MaxOutgoingHTMLBytes {
		return OutgoingBody{}, ErrOutgoingBodyTooLarge
	}
	return OutgoingBody{format: BodyFormatHTML, plain: plainText, html: htmlFragment}, nil
}

// BodyFormat is not named Format because fmt.Formatter owns that name.
func (b OutgoingBody) BodyFormat() BodyFormat { return b.format }

func (b OutgoingBody) IsHTML() bool { return b.format == BodyFormatHTML }

func (b OutgoingBody) PlainText() string { return b.plain }

func (b OutgoingBody) HTML() string { return b.html }

func (OutgoingBody) String() string { return "OutgoingBody(" + shared.Redacted + ")" }

func (b OutgoingBody) GoString() string { return b.String() }

func (b OutgoingBody) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, b.String()) }
