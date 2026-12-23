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

var ErrEmptyMailboxAddress = errors.New("mailbox address must not be empty")

type Mailbox struct {
	displayName shared.Option[string]
	address     string
}

// NewMailbox stores address exactly as supplied. It returns
// ErrEmptyMailboxAddress when address is blank.
func NewMailbox(address string, displayName shared.Option[string]) (Mailbox, error) {
	if strings.TrimSpace(address) == "" {
		return Mailbox{}, ErrEmptyMailboxAddress
	}
	return Mailbox{displayName: displayName, address: address}, nil
}

func (m Mailbox) DisplayName() shared.Option[string] { return m.displayName }

func (m Mailbox) Address() string { return m.address }

func (Mailbox) String() string {
	return "Mailbox{display_name: " + shared.Redacted + ", address: " + shared.Redacted + "}"
}

func (m Mailbox) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }
