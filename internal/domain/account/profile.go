package account

import (
	"errors"
	"fmt"
	"strings"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// ErrMissingAccountLabel reports a profile with no non-empty value that can
// identify the account to a user.
var ErrMissingAccountLabel = errors.New("account profile has no display name or address")

// Identity is the user-facing identity values a provider reports for an account.
// Any of them may be empty.
type Identity struct {
	DisplayName       string
	MailboxAddress    string
	UserPrincipalName string
}

// Profile is the provider-independent identity of one connected account.
type Profile struct {
	id                shared.AccountID
	displayName       string
	mailbox           shared.Option[mail.Mailbox]
	userPrincipalName string
	capabilities      Capabilities
}

// NewProfile creates a profile with provider-selected capabilities and at
// least one user-facing identity value.
//
// Identity values are trimmed and empty values are discarded. The mailbox
// address stays separate from the sign-in user principal name. It returns
// ErrMissingAccountLabel when every identity value is empty.
func NewProfile(id shared.AccountID, identity Identity, capabilities Capabilities) (Profile, error) {
	profile := Profile{
		id:                id,
		displayName:       strings.TrimSpace(identity.DisplayName),
		userPrincipalName: strings.TrimSpace(identity.UserPrincipalName),
		capabilities:      capabilities,
	}
	if address := strings.TrimSpace(identity.MailboxAddress); address != "" {
		mailbox, err := mail.NewMailbox(address, shared.None[string]())
		if err != nil {
			return Profile{}, ErrMissingAccountLabel
		}
		profile.mailbox = shared.Some(mailbox)
	}
	if profile.displayName == "" && !profile.mailbox.IsSome() && profile.userPrincipalName == "" {
		return Profile{}, ErrMissingAccountLabel
	}
	return profile, nil
}

// ID returns the provider-issued account ID.
func (p Profile) ID() shared.AccountID { return p.id }

// DisplayName returns the trimmed display name, or "" when the provider supplied none.
func (p Profile) DisplayName() string { return p.displayName }

// Mailbox returns the mailbox, when the provider supplied an address.
func (p Profile) Mailbox() shared.Option[mail.Mailbox] { return p.mailbox }

// UserPrincipalName returns the trimmed sign-in name, or "" when the provider supplied none.
func (p Profile) UserPrincipalName() string { return p.userPrincipalName }

// Capabilities returns the actions this account's provider supports.
func (p Profile) Capabilities() Capabilities { return p.capabilities }

// Label returns the best available label: the display name, then the mailbox
// address, then the user principal name.
func (p Profile) Label() string {
	if p.displayName != "" {
		return p.displayName
	}
	if mailbox, ok := p.mailbox.Get(); ok {
		return mailbox.Address()
	}
	return p.userPrincipalName
}

func (p Profile) String() string {
	return fmt.Sprintf(
		"Profile{id: %v, display_name: %s, mailbox: %v, user_principal_name: %s, capabilities: %v}",
		p.id,
		shared.Redacted,
		p.mailbox,
		shared.Redacted,
		p.capabilities,
	)
}

// Format prints the redacted form for every verb.
func (p Profile) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
