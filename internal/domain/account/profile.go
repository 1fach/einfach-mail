package account

import (
	"errors"
	"fmt"
	"slices"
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
	// Aliases are the extra SMTP addresses the account may send from. Values
	// that are not one bare address, or repeat the mailbox or an earlier alias
	// ignoring case, are discarded.
	Aliases []string
}

// Profile is the provider-independent identity of one connected account.
type Profile struct {
	id                shared.AccountID
	displayName       string
	mailbox           shared.Option[mail.Mailbox]
	userPrincipalName string
	aliases           []mail.Recipient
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
	profile.aliases = distinctAliases(identity.Aliases, profile.mailbox)
	if profile.displayName == "" && !profile.mailbox.IsSome() && profile.userPrincipalName == "" {
		return Profile{}, ErrMissingAccountLabel
	}
	return profile, nil
}

// distinctAliases parses aliases, dropping invalid values and values equal,
// ignoring case, to the mailbox or an earlier alias.
func distinctAliases(values []string, mailbox shared.Option[mail.Mailbox]) []mail.Recipient {
	var kept []mail.Recipient
	taken := func(address string) bool {
		if box, ok := mailbox.Get(); ok && strings.EqualFold(box.Address(), address) {
			return true
		}
		return slices.ContainsFunc(kept, func(alias mail.Recipient) bool { return strings.EqualFold(alias.Value(), address) })
	}
	for _, value := range values {
		alias, err := mail.ParseRecipient(value)
		if err != nil || taken(alias.Value()) {
			continue
		}
		kept = append(kept, alias)
	}
	return kept
}

// ID returns the provider-issued account ID.
func (p Profile) ID() shared.AccountID { return p.id }

// DisplayName returns the trimmed display name, or "" when the provider supplied none.
func (p Profile) DisplayName() string { return p.displayName }

// Mailbox returns the mailbox, when the provider supplied an address.
func (p Profile) Mailbox() shared.Option[mail.Mailbox] { return p.mailbox }

// UserPrincipalName returns the trimmed sign-in name, or "" when the provider supplied none.
func (p Profile) UserPrincipalName() string { return p.userPrincipalName }

// SenderAliases returns a copy of the account's alias addresses, in the order
// the provider reported them and without the mailbox address.
func (p Profile) SenderAliases() []mail.Recipient { return slices.Clone(p.aliases) }

// VerifiedSenders returns the addresses the account may send from: its mailbox
// address first, then its aliases. It is empty when the provider reported no
// mailbox address, because the composer's default sender is the mailbox and an
// alias list without it would misname that default. The result is a copy.
func (p Profile) VerifiedSenders() []mail.Recipient {
	box, ok := p.mailbox.Get()
	if !ok {
		return nil
	}
	primary, err := mail.ParseRecipient(box.Address())
	if err != nil {
		return nil
	}
	return slices.Concat([]mail.Recipient{primary}, p.aliases)
}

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
