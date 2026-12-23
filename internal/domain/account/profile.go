package account

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

var ErrMissingAccountLabel = errors.New("account profile has no display name or address")

// Identity holds what a provider reports for an account. Any field may be empty.
type Identity struct {
	DisplayName       string
	MailboxAddress    string
	UserPrincipalName string
	// Aliases are extra SMTP addresses the account may send from. Values that
	// are not one bare address, or that repeat the mailbox or an earlier alias
	// ignoring case, are discarded.
	Aliases []string
}

type Profile struct {
	id                shared.AccountID
	displayName       string
	mailbox           shared.Option[mail.Mailbox]
	userPrincipalName string
	aliases           []mail.Recipient
	capabilities      Capabilities
}

// NewProfile trims the identity values. It returns ErrMissingAccountLabel when
// all of them are empty.
//
// The mailbox address stays separate from the sign-in user principal name.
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

func (p Profile) ID() shared.AccountID { return p.id }

// DisplayName may be empty.
func (p Profile) DisplayName() string { return p.displayName }

func (p Profile) Mailbox() shared.Option[mail.Mailbox] { return p.mailbox }

// UserPrincipalName may be empty.
func (p Profile) UserPrincipalName() string { return p.userPrincipalName }

// SenderAliases returns a copy, in provider order, without the mailbox address.
func (p Profile) SenderAliases() []mail.Recipient { return slices.Clone(p.aliases) }

// VerifiedSenders returns a copy of the addresses the account may send from,
// mailbox first. It is empty without a mailbox address: the composer defaults to
// the mailbox, and a list of aliases alone would misname that default.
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

func (p Profile) Capabilities() Capabilities { return p.capabilities }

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

func (p Profile) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
