package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	// MaxContacts bounds what the cache keeps and a provider reads.
	MaxContacts                = 2000
	MaxContactAddresses        = 16
	MaxContactDisplayNameRunes = 256
	MaxContactIDBytes          = maxServerIDBytes

	redactedContact           = "Contact(" + shared.Redacted + ")"
	redactedContactSuggestion = "ContactSuggestion(" + shared.Redacted + ")"
)

var ErrInvalidContact = errors.New("contact is invalid")

// Contact is a mailbox contact, reduced to what recipient suggestions need. The
// zero value is invalid.
type Contact struct {
	id          string
	displayName string
	addresses   []Recipient
}

// NewContact returns ErrInvalidContact if id is blank, has surrounding
// whitespace, is longer than MaxContactIDBytes, is not valid UTF-8, or holds a
// control character. It does so too if addresses holds none, or more than
// MaxContactAddresses distinct ones. Zero recipients and repeats, ignoring case,
// are dropped, and first-appearance order is kept.
//
// The interface echoes the display name, which is untrusted. It is sanitized and
// never rejected: control, line and paragraph separator, and bidirectional
// characters and invalid UTF-8 become spaces, spaces collapse and are trimmed,
// and the result is cut to MaxContactDisplayNameRunes runes. It may be empty.
func NewContact(id, displayName string, addresses []Recipient) (Contact, error) {
	if !validServerID(id) || id != strings.TrimSpace(id) {
		return Contact{}, ErrInvalidContact
	}
	kept := distinctAddresses(addresses)
	if len(kept) == 0 || len(kept) > MaxContactAddresses {
		return Contact{}, ErrInvalidContact
	}
	return Contact{id: id, displayName: sanitizeContactName(displayName), addresses: kept}, nil
}

func distinctAddresses(addresses []Recipient) []Recipient {
	kept := make([]Recipient, 0, len(addresses))
	for _, address := range addresses {
		if address.address == "" {
			continue
		}
		duplicate := slices.ContainsFunc(kept, func(existing Recipient) bool {
			return strings.EqualFold(existing.address, address.address)
		})
		if !duplicate {
			kept = append(kept, address)
		}
	}
	return kept
}

func sanitizeContactName(raw string) string {
	spaced := strings.Map(func(r rune) rune {
		if r == utf8.RuneError || isForbiddenTextRune(r) {
			return ' '
		}
		return r
	}, raw)
	name := strings.Join(strings.Fields(spaced), " ")
	if utf8.RuneCountInString(name) > MaxContactDisplayNameRunes {
		name = string([]rune(name)[:MaxContactDisplayNameRunes])
	}
	return strings.TrimSpace(name)
}

func (c Contact) ID() string { return c.id }

func (c Contact) DisplayName() string { return c.displayName }

func (c Contact) Addresses() []Recipient { return slices.Clone(c.addresses) }

func (c Contact) String() string { return redactedContact }

func (c Contact) GoString() string { return redactedContact }

func (c Contact) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, redactedContact) }

// ContactSuggestion is one recipient the composer can offer. DisplayName may be
// empty.
type ContactSuggestion struct {
	DisplayName string
	Address     string
}

func (s ContactSuggestion) String() string { return redactedContactSuggestion }

func (s ContactSuggestion) GoString() string { return redactedContactSuggestion }

func (s ContactSuggestion) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedContactSuggestion)
}

// ContactSuggestions returns one suggestion per address, in contact and address
// order. A repeated address, ignoring case, keeps the first contact's display
// name.
func ContactSuggestions(contacts []Contact) []ContactSuggestion {
	var suggestions []ContactSuggestion
	seen := make(map[string]struct{})
	for _, contact := range contacts {
		for _, address := range contact.addresses {
			key := strings.ToLower(address.address)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			suggestions = append(suggestions, ContactSuggestion{DisplayName: contact.displayName, Address: address.address})
		}
	}
	return suggestions
}
