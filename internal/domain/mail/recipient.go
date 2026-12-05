package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrInvalidRecipient reports a value that is not one strict bare mail address.
	ErrInvalidRecipient = errors.New("recipient must be one valid bare mail address")
	// ErrEmptyRecipients reports a recipient list with no addresses.
	ErrEmptyRecipients = errors.New("a forward needs at least one recipient")
	// ErrEmptySubject reports a subject that is empty after trimming.
	ErrEmptySubject = errors.New("the message subject is empty")
	// ErrMultilineSubject reports a subject that contains a line break.
	ErrMultilineSubject = errors.New("the message subject contains a line break")
)

// Recipient is a syntactically valid, single bare mail address.
type Recipient struct{ address string }

// ParseRecipient parses one bare RFC 5322 addr-spec, allowing surrounding whitespace.
//
// The local part is a dot-atom or a quoted string; the domain is a dot-atom.
// Display names, comments, folding whitespace, domain literals, and lists are
// rejected with ErrInvalidRecipient. UTF-8 is allowed as in RFC 6532. The
// stored address is re-serialized: a quoted local part stays quoted only when
// a dot-atom cannot express it.
//
// Non-ASCII UTF-8 text is kept as given without NFC normalization; invalid UTF-8
// is rejected.
func ParseRecipient(value string) (Recipient, error) {
	if !utf8.ValidString(value) {
		return Recipient{}, ErrInvalidRecipient
	}
	parser := addrSpecParser{rest: strings.TrimSpace(value)}
	address, ok := parser.parse()
	if !ok {
		return Recipient{}, ErrInvalidRecipient
	}
	return Recipient{address: address}, nil
}

// Value returns the validated recipient address.
func (r Recipient) Value() string { return r.address }

func (Recipient) String() string { return "Recipient(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r Recipient) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

type addrSpecParser struct{ rest string }

func (p *addrSpecParser) parse() (string, bool) {
	localPart, ok := p.parseLocalPart()
	if !ok || !strings.HasPrefix(p.rest, "@") {
		return "", false
	}
	p.rest = p.rest[1:]
	domain, ok := p.parseDotAtom()
	if !ok || p.rest != "" {
		return "", false
	}
	return formatLocalPart(localPart) + "@" + domain, true
}

func (p *addrSpecParser) parseLocalPart() (string, bool) {
	if strings.HasPrefix(p.rest, `"`) {
		p.rest = p.rest[1:]
		return p.parseQuotedString()
	}
	return p.parseDotAtom()
}

func (p *addrSpecParser) parseDotAtom() (string, bool) {
	size := strings.IndexFunc(p.rest, isNotAtext)
	if size < 0 {
		size = len(p.rest)
	}
	dotAtom := p.rest[:size]
	if slices.Contains(strings.Split(dotAtom, "."), "") {
		return "", false
	}
	p.rest = p.rest[size:]
	return dotAtom, true
}

func (p *addrSpecParser) parseQuotedString() (string, bool) {
	var quoted strings.Builder
	for p.rest != "" {
		character := p.next()
		switch {
		case character == '"':
			return quoted.String(), true
		case character == '\\':
			if p.rest == "" {
				return "", false
			}
			escaped := p.next()
			if isASCIIControl(escaped) && escaped != '\t' {
				return "", false
			}
			quoted.WriteRune(escaped)
		case isASCIIControlOrSpace(character):
			return "", false
		default:
			quoted.WriteRune(character)
		}
	}
	return "", false
}

func (p *addrSpecParser) next() rune {
	character, size := utf8.DecodeRuneInString(p.rest)
	p.rest = p.rest[size:]
	return character
}

func formatLocalPart(localPart string) string {
	needsQuotes := slices.ContainsFunc(strings.Split(localPart, "."), func(label string) bool {
		return label == "" || strings.ContainsFunc(label, isNotAtext)
	})
	if !needsQuotes {
		return localPart
	}
	var quoted strings.Builder
	quoted.WriteByte('"')
	for _, character := range localPart {
		if strings.ContainsRune("\\\" \t", character) {
			quoted.WriteByte('\\')
		}
		quoted.WriteRune(character)
	}
	quoted.WriteByte('"')
	return quoted.String()
}

func isASCIIControl(character rune) bool {
	return character < 0x20 || character == 0x7f
}

func isASCIIControlOrSpace(character rune) bool {
	return isASCIIControl(character) || character == ' '
}

func isNotAtext(character rune) bool {
	return isASCIIControlOrSpace(character) || strings.ContainsRune(`"(),:<>@[]\`, character)
}

// Recipients is a non-empty list of individually validated recipients.
type Recipients struct{ list []Recipient }

// NewRecipients creates a recipient list from one or more validated addresses.
//
// Addresses that differ only in case are one recipient, so only the first is
// kept and no one is addressed twice. It returns ErrEmptyRecipients when
// recipients is empty.
func NewRecipients(recipients []Recipient) (Recipients, error) {
	if len(recipients) == 0 {
		return Recipients{}, ErrEmptyRecipients
	}
	seen := make(map[string]struct{}, len(recipients))
	unique := make([]Recipient, 0, len(recipients))
	for _, recipient := range recipients {
		key := strings.ToLower(recipient.address)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		unique = append(unique, recipient)
	}
	return Recipients{list: unique}, nil
}

// List returns a copy of the recipients in their original order.
func (r Recipients) List() []Recipient { return slices.Clone(r.list) }

func (Recipients) String() string { return "Recipients(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r Recipients) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// Subject is a non-empty, single-line mail subject.
type Subject struct{ text string }

// ParseSubject trims surrounding whitespace and validates the subject.
//
// It returns ErrEmptySubject for an empty value and ErrMultilineSubject when
// the value contains a carriage return or line feed.
func ParseSubject(value string) (Subject, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Subject{}, ErrEmptySubject
	}
	if strings.ContainsAny(value, "\r\n") {
		return Subject{}, ErrMultilineSubject
	}
	return Subject{text: value}, nil
}

// Value returns the validated subject text.
func (s Subject) Value() string { return s.text }

func (Subject) String() string { return "Subject(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (s Subject) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }

// PlainTextBody is plain-text content used in a reply or forward draft.
type PlainTextBody struct{ text string }

// NewPlainTextBody stores plain text without interpreting it as markup.
func NewPlainTextBody(text string) PlainTextBody { return PlainTextBody{text: text} }

// Value returns the plain-text content.
func (b PlainTextBody) Value() string { return b.text }

func (PlainTextBody) String() string { return "PlainTextBody(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (b PlainTextBody) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, b.String()) }
