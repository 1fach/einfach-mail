package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"einfach-mail/internal/domain/shared"
)

// ErrNoReplyAllRecipients reports a reply all with nobody to address once the
// account's own address is removed.
var ErrNoReplyAllRecipients = errors.New("reply all has no recipients other than this account")

// ReplyAllRecipients is the non-empty, duplicate-free To and Cc set a reply
// all is sent to. The composer shows it and every provider sends exactly it.
type ReplyAllRecipients struct{ to, cc []Recipient }

// NewReplyAllRecipients creates a recipient set. Addresses that differ only in
// case are one recipient: the first occurrence wins, and an address already in
// To is dropped from Cc. It returns ErrNoReplyAllRecipients when both lists are
// empty.
func NewReplyAllRecipients(to, cc []Recipient) (ReplyAllRecipients, error) {
	seen := make(map[string]struct{}, len(to)+len(cc))
	unique := func(list []Recipient) []Recipient {
		var out []Recipient
		for _, recipient := range list {
			key := strings.ToLower(recipient.address)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, recipient)
		}
		return out
	}
	set := ReplyAllRecipients{to: unique(to), cc: unique(cc)}
	if len(set.to) == 0 && len(set.cc) == 0 {
		return ReplyAllRecipients{}, ErrNoReplyAllRecipients
	}
	return set, nil
}

// To returns a copy of the To recipients.
func (r ReplyAllRecipients) To() []Recipient { return slices.Clone(r.to) }

// Cc returns a copy of the Cc recipients.
func (r ReplyAllRecipients) Cc() []Recipient { return slices.Clone(r.cc) }

func (ReplyAllRecipients) String() string { return "ReplyAllRecipients(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (r ReplyAllRecipients) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// ReplyAddressing holds the untrusted addressing headers of a source message.
// Providers parse addresses before building it and drop any that do not parse.
type ReplyAddressing struct {
	replyTo []Recipient
	from    shared.Option[Recipient]
	to, cc  []Recipient
}

// NewReplyAddressing creates the addressing of a source message. from is the
// From address, or the Sender when From is absent.
func NewReplyAddressing(replyTo []Recipient, from shared.Option[Recipient], to, cc []Recipient) ReplyAddressing {
	return ReplyAddressing{
		replyTo: slices.Clone(replyTo),
		from:    from,
		to:      slices.Clone(to),
		cc:      slices.Clone(cc),
	}
}

// ReplyAll computes who a reply all goes to. Reply-To replaces From as the
// first To recipient, the original To follows, and the original Cc becomes Cc.
// self and the account's aliases are removed from every list,
// case-insensitively, so the account never addresses itself, including when it
// sent the source message or received it at an alias.
func (a ReplyAddressing) ReplyAll(self Recipient, aliases ...Recipient) (ReplyAllRecipients, error) {
	answer := a.replyTo
	if len(answer) == 0 {
		if from, ok := a.from.Get(); ok {
			answer = []Recipient{from}
		}
	}
	isOwn := func(recipient Recipient) bool {
		return strings.EqualFold(recipient.address, self.address) ||
			slices.ContainsFunc(aliases, func(alias Recipient) bool { return strings.EqualFold(recipient.address, alias.address) })
	}
	others := func(list ...[]Recipient) []Recipient {
		var out []Recipient
		for _, recipient := range slices.Concat(list...) {
			if !isOwn(recipient) {
				out = append(out, recipient)
			}
		}
		return out
	}
	return NewReplyAllRecipients(others(answer, a.to), others(a.cc))
}

func (ReplyAddressing) String() string { return "ReplyAddressing(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (a ReplyAddressing) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, a.String()) }

// ReplyContext is what a provider reports about a source message before the
// user replies to all or forwards it.
type ReplyContext struct {
	addressing              ReplyAddressing
	forwardOmitsAttachments bool
}

// NewReplyContext creates a reply context. forwardOmitsAttachments is true when
// the source has attachments that this provider's forward does not carry.
func NewReplyContext(addressing ReplyAddressing, forwardOmitsAttachments bool) ReplyContext {
	return ReplyContext{addressing: addressing, forwardOmitsAttachments: forwardOmitsAttachments}
}

// Addressing returns the source's addressing headers.
func (c ReplyContext) Addressing() ReplyAddressing { return c.addressing }

// ForwardOmitsAttachments reports whether forwarding drops the source's attachments.
func (c ReplyContext) ForwardOmitsAttachments() bool { return c.forwardOmitsAttachments }

func (ReplyContext) String() string { return "ReplyContext(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (c ReplyContext) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }
