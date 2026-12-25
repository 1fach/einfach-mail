package mail

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

// MaxListedRecipients is the most To, Cc and Bcc entries together that a
// message keeps. It is the most an Exchange Online mailbox can send.
const MaxListedRecipients = 1000

const (
	redactedRecipientEntry    = "RecipientEntry(" + shared.Redacted + ")"
	redactedAddressee         = "Addressee(" + shared.Redacted + ")"
	redactedMessageRecipients = "MessageRecipients(" + shared.Redacted + ")"
	redactedMessageContent    = "MessageContent(" + shared.Redacted + ")"
)

// RecipientEntry is one recipient as a provider read it from a message. Both
// fields are untrusted and either may be empty.
type RecipientEntry struct {
	Name    string
	Address string
}

func (RecipientEntry) String() string { return redactedRecipientEntry }

func (e RecipientEntry) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, e.String())
}

// Addressee is one listed recipient of a message. It has a sanitized name, a
// valid address, or both. The zero value is empty and is never listed.
type Addressee struct {
	name    string
	address Recipient
}

// newAddressee reports false for an entry with neither a usable name nor a
// valid address. An address that ParseRecipient rejects, such as a legacy
// Exchange distinguished name, counts as no address, so it is never shown or
// used to address mail.
func newAddressee(entry RecipientEntry) (Addressee, bool) {
	name := SanitizeDisplayName(entry.Name)
	address, err := ParseRecipient(entry.Address)
	if err != nil {
		address = Recipient{}
	}
	if name == "" && address.address == "" {
		return Addressee{}, false
	}
	return Addressee{name: name, address: address}, true
}

// Name returns the sanitized display name. It may be empty.
func (a Addressee) Name() string { return a.name }

// Address returns the address, or None when the entry has only a name.
func (a Addressee) Address() shared.Option[Recipient] {
	if a.address.address == "" {
		return shared.None[Recipient]()
	}
	return shared.Some(a.address)
}

func (Addressee) String() string { return redactedAddressee }

func (a Addressee) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, a.String()) }

// MessageRecipients are the To, Cc and Bcc recipients of one message. Bcc is
// only known for mail the user sent or drafted. The zero value has none.
type MessageRecipients struct {
	to, cc, bcc []Addressee
	unlisted    int
}

// NewMessageRecipients sanitizes the entries and keeps at most
// MaxListedRecipients of them, To first, then Cc, then Bcc. It never fails.
// Entries it does not keep, because they hold neither a usable name nor a valid
// address or because the cap is reached, are counted in Unlisted.
func NewMessageRecipients(to, cc, bcc []RecipientEntry) MessageRecipients {
	var recipients MessageRecipients
	listed := 0
	for _, group := range []struct {
		entries []RecipientEntry
		kept    *[]Addressee
	}{{to, &recipients.to}, {cc, &recipients.cc}, {bcc, &recipients.bcc}} {
		for i, entry := range group.entries {
			if listed >= MaxListedRecipients {
				recipients.unlisted += len(group.entries) - i
				break
			}
			addressee, ok := newAddressee(entry)
			if !ok {
				recipients.unlisted++
				continue
			}
			*group.kept = append(*group.kept, addressee)
			listed++
		}
	}
	return recipients
}

func (r MessageRecipients) To() []Addressee { return slices.Clone(r.to) }

func (r MessageRecipients) Cc() []Addressee { return slices.Clone(r.cc) }

func (r MessageRecipients) Bcc() []Addressee { return slices.Clone(r.bcc) }

// Unlisted counts the entries that are in none of To, Cc and Bcc.
func (r MessageRecipients) Unlisted() int { return r.unlisted }

func (MessageRecipients) String() string { return redactedMessageRecipients }

func (r MessageRecipients) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, r.String())
}

// MessageContent is what opening a message reads from the server: the raw body
// and the recipients.
type MessageContent struct {
	body       MessageBody
	recipients MessageRecipients
}

func NewMessageContent(body MessageBody, recipients MessageRecipients) MessageContent {
	return MessageContent{body: body, recipients: recipients}
}

func (c MessageContent) Body() MessageBody { return c.body }

func (c MessageContent) Recipients() MessageRecipients { return c.recipients }

func (MessageContent) String() string { return redactedMessageContent }

func (c MessageContent) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, c.String())
}
