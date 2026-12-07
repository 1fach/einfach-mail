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
	// MaxContacts is the most contacts the cache keeps or a provider reads.
	MaxContacts = 2000
	// MaxContactAddresses is the most mail addresses one contact keeps.
	MaxContactAddresses = 16
	// MaxContactDisplayNameRunes is the longest contact display name, in runes.
	MaxContactDisplayNameRunes = 256
	// MaxContactIDBytes is the longest provider contact identifier, in bytes.
	MaxContactIDBytes = maxServerIDBytes

	redactedContact           = "Contact(" + shared.Redacted + ")"
	redactedContactSuggestion = "ContactSuggestion(" + shared.Redacted + ")"
)

// ErrInvalidContact reports a contact with a bad identifier or with no usable
// mail address, or more than MaxContactAddresses of them.
var ErrInvalidContact = errors.New("contact is invalid")

// Contact is one entry of the mailbox contacts, reduced to what recipient
// suggestions need: an identifier, a display name, and mail addresses. Contacts
// are private to the mailbox owner, so every fmt verb prints a placeholder.
//
// The zero value is empty and invalid.
type Contact struct {
	id          string
	displayName string
	addresses   []Recipient
}

// NewContact creates a contact.
//
// It returns ErrInvalidContact when id is blank, has surrounding whitespace,
// is longer than MaxContactIDBytes, is not valid UTF-8, or holds a control
// character, and when addresses holds no address or more than
// MaxContactAddresses distinct ones. Zero-value recipients and addresses that
// repeat an earlier one ignoring case are dropped, keeping the order of first
// appearance.
//
// The display name is untrusted text that the interface echoes, so it is
// sanitized and never rejected: control, line and paragraph separator and
// bidirectional formatting characters and invalid UTF-8 become spaces, runs of
// spaces collapse and the ends are trimmed, and the result is cut to
// MaxContactDisplayNameRunes runes. The display name may be empty.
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

// ID returns the provider identifier of the contact.
func (c Contact) ID() string { return c.id }

// DisplayName returns the sanitized display name, which may be empty.
func (c Contact) DisplayName() string { return c.displayName }

// Addresses returns a copy of the contact's mail addresses.
func (c Contact) Addresses() []Recipient { return slices.Clone(c.addresses) }

func (c Contact) String() string { return redactedContact }

// GoString prints the placeholder for %#v.
func (c Contact) GoString() string { return redactedContact }

// Format prints the redacted form for every verb.
func (c Contact) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, redactedContact) }

// ContactSuggestion is one recipient the composer can offer: a mail address and
// the display name of the contact it came from, which may be empty. It holds
// private text, so every fmt verb prints a placeholder.
type ContactSuggestion struct {
	DisplayName string
	Address     string
}

func (s ContactSuggestion) String() string { return redactedContactSuggestion }

// GoString prints the placeholder for %#v.
func (s ContactSuggestion) GoString() string { return redactedContactSuggestion }

// Format prints the redacted form for every verb.
func (s ContactSuggestion) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, redactedContactSuggestion)
}

// ContactSuggestions flattens contacts into one suggestion per mail address,
// keeping the order of the contacts and of their addresses. An address that an
// earlier contact already offers, ignoring case, is dropped, so it keeps the
// first contact's display name.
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
