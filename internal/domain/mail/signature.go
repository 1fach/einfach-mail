package mail

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const MaxSignatureRunes = 1000

// signatureDelimiter is the conventional signature separator: two dashes and a
// space on their own line.
const signatureDelimiter = "-- \n"

var (
	ErrSignatureTooLong = errors.New("signature is too long")
	ErrSignatureInvalid = errors.New("signature contains characters that cannot be used")
)

// Signature is an account's plain-text signature. The zero value is empty. It is
// app-local: a provider gets it only as part of the body the user sends.
type Signature struct{ text string }

// ParseSignature turns line endings into "\n" and trims raw, so blank input is
// the empty signature.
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

// signatureRuneAllowed rejects characters that can reorder or hide text in a
// message body, and control characters other than a line break or tab.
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

func (s Signature) Text() string { return s.text }

func (s Signature) IsEmpty() bool { return s.text == "" }

// InitialBody leaves an empty line for the user's text above the signature.
func (s Signature) InitialBody() string {
	if s.IsEmpty() {
		return ""
	}
	return "\n\n" + signatureDelimiter + s.text
}

func (Signature) String() string { return "Signature(" + shared.Redacted + ")" }

func (s Signature) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
