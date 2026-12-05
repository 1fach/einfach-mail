package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxSignatureRunes is the longest signature, counted in characters.
const MaxSignatureRunes = 1000

// signatureDelimiter is the conventional line that separates a body from its
// signature: two dashes and a space.
const signatureDelimiter = "-- \n"

var (
	// ErrSignatureTooLong reports a signature over MaxSignatureRunes.
	ErrSignatureTooLong = errors.New("signature is too long")
	// ErrSignatureInvalid reports text that is not valid UTF-8 or that holds
	// control characters other than a line break or tab.
	ErrSignatureInvalid = errors.New("signature contains characters that cannot be used")
)

// Signature is an account's plain-text signature. The zero value is the empty
// signature. It is app-local: no provider stores or receives it apart from the
// body text the user sends.
type Signature struct{ text string }

// ParseSignature validates raw user text. Line endings become "\n", and
// whitespace around the text is dropped, so blank input is the empty signature.
func ParseSignature(raw string) (Signature, error) {
	if !utf8.ValidString(raw) {
		return Signature{}, ErrSignatureInvalid
	}
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	for _, r := range text {
		if !signatureRuneAllowed(r) {
			return Signature{}, ErrSignatureInvalid
		}
	}
	if utf8.RuneCountInString(text) > MaxSignatureRunes {
		return Signature{}, ErrSignatureTooLong
	}
	return Signature{text: text}, nil
}

// signatureRuneAllowed rejects control characters, except a line break or tab,
// and the bidirectional overrides and line separators that can reorder or hide
// text in a message body.
func signatureRuneAllowed(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return true
	case unicode.IsControl(r):
		return false
	case r == ' ' || r == ' ':
		return false
	case r >= '‪' && r <= '‮', r >= '⁦' && r <= '⁩':
		return false
	}
	return true
}

// Text returns the normalized signature text.
func (s Signature) Text() string { return s.text }

// IsEmpty reports whether there is no signature to insert.
func (s Signature) IsEmpty() bool { return s.text == "" }

// InitialBody is the editable body a new composer starts with: an empty line
// for the user's text, the "-- " delimiter and the signature. An empty
// signature gives an empty body.
func (s Signature) InitialBody() string {
	if s.IsEmpty() {
		return ""
	}
	return "\n\n" + signatureDelimiter + s.text
}

func (Signature) String() string { return "Signature(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (s Signature) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
