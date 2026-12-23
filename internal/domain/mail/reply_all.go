package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"einfach-mail/internal/domain/shared"
)

var ErrNoReplyAllRecipients = errors.New("reply all has no recipients other than this account")

// ReplyAllRecipients is the non-empty, duplicate-free To and Cc set of a reply
// all. The composer shows it and every provider sends exactly it.
type ReplyAllRecipients struct{ to, cc []Recipient }

// NewReplyAllRecipients treats addresses that differ only in case as one. The
// first wins, and an address in To is dropped from Cc. It returns
// ErrNoReplyAllRecipients when both lists are empty.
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

func (r ReplyAllRecipients) To() []Recipient { return slices.Clone(r.to) }

func (r ReplyAllRecipients) Cc() []Recipient { return slices.Clone(r.cc) }

func (ReplyAllRecipients) String() string { return "ReplyAllRecipients(" + shared.Redacted + ")" }

func (r ReplyAllRecipients) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, r.String()) }

// ReplyAddressing holds a source message's addressing headers, which are
// untrusted. Providers parse addresses first and drop any that do not parse.
type ReplyAddressing struct {
	replyTo []Recipient
	from    shared.Option[Recipient]
	to, cc  []Recipient
}

// NewReplyAddressing's from is the From address, or the Sender when From is
// absent.
func NewReplyAddressing(replyTo []Recipient, from shared.Option[Recipient], to, cc []Recipient) ReplyAddressing {
	return ReplyAddressing{
		replyTo: slices.Clone(replyTo),
		from:    from,
		to:      slices.Clone(to),
		cc:      slices.Clone(cc),
	}
}

// ReplyAll computes who a reply all goes to. Reply-To replaces From as the first
// To recipient, the original To follows, and the original Cc becomes Cc. self
// and aliases are removed from every list, ignoring case, so the account never
// addresses itself, even if it sent the source or received it at an alias.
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

func (a ReplyAddressing) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, a.String()) }

type ReplyContext struct {
	addressing              ReplyAddressing
	forwardOmitsAttachments bool
}

// NewReplyContext's forwardOmitsAttachments is true when the source has
// attachments that this provider's forward does not carry.
func NewReplyContext(addressing ReplyAddressing, forwardOmitsAttachments bool) ReplyContext {
	return ReplyContext{addressing: addressing, forwardOmitsAttachments: forwardOmitsAttachments}
}

func (c ReplyContext) Addressing() ReplyAddressing { return c.addressing }

func (c ReplyContext) ForwardOmitsAttachments() bool { return c.forwardOmitsAttachments }

func (ReplyContext) String() string { return "ReplyContext(" + shared.Redacted + ")" }

func (c ReplyContext) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }
