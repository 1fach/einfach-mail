// Package mail holds provider-independent mail concepts used by cached
// browsing, synchronization, folder management, and sending.
//
// Message bodies, addresses, subjects, and provider identifiers are private
// values. Every type that holds one implements fmt.Formatter so that fmt
// output never includes them.
package mail

import (
	"errors"
	"fmt"
	"strings"

	"einfach-mail/internal/domain/shared"
)

// ErrEmptyMailboxAddress reports a mailbox address with no non-whitespace characters.
var ErrEmptyMailboxAddress = errors.New("mailbox address must not be empty")

// Mailbox is a mailbox identity associated with an account or message.
type Mailbox struct {
	displayName shared.Option[string]
	address     string
}

// NewMailbox creates a mailbox identity from a non-empty address and an optional display name.
//
// The address is stored exactly as supplied. It returns ErrEmptyMailboxAddress
// when the address is empty or contains only whitespace.
func NewMailbox(address string, displayName shared.Option[string]) (Mailbox, error) {
	if strings.TrimSpace(address) == "" {
		return Mailbox{}, ErrEmptyMailboxAddress
	}
	return Mailbox{displayName: displayName, address: address}, nil
}

// DisplayName returns the display name, when one is available.
func (m Mailbox) DisplayName() shared.Option[string] { return m.displayName }

// Address returns the mailbox address.
func (m Mailbox) Address() string { return m.address }

func (Mailbox) String() string {
	return "Mailbox{display_name: " + shared.Redacted + ", address: " + shared.Redacted + "}"
}

// Format prints the redacted form for every verb.
func (m Mailbox) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }
