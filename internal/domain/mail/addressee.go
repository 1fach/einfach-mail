package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

// MaxListedRecipients is the most To, Cc and Bcc entries together that a
// message keeps. It is the most an Exchange Online mailbox can send.
const MaxListedRecipients = 1000

// ErrInvalidMessageRecipients means RestoreMessageRecipients dropped an entry,
// found more than the cap, or was given a negative unlisted count.
var ErrInvalidMessageRecipients = errors.New("recipients are not a valid stored list")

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
// valid address. A name is usable when it holds something visible. An address
// that ParseRecipient rejects, such as a legacy Exchange distinguished name,
// counts as no address, so it is never shown or used to address mail. So does
// an address that holds a character that reorders or hides text (see
// hasHiddenRune) or whose local part holds an at sign (see
// localPartHoldsAtSign). ParseRecipient accepts those, because sending and the stored
// recovery markers use it, so the check is only here, where an address is
// listed for display.
func newAddressee(entry RecipientEntry) (Addressee, bool) {
	name := SanitizeDisplayName(entry.Name)
	if !hasVisibleRune(name) {
		name = ""
	}
	address, err := ParseRecipient(entry.Address)
	if err != nil || hasHiddenRune(address.Value()) || localPartHoldsAtSign(address.Value()) {
		address = Recipient{}
	}
	if name == "" && address.address == "" {
		return Addressee{}, false
	}
	return Addressee{name: name, address: address}, true
}

// hasVisibleRune reports whether name holds a letter, number, punctuation mark
// or symbol that shows. Invisible characters such as zero-width spaces, joiners,
// byte order marks, tag characters, soft hyphens, Hangul fillers and combining
// marks on their own do not. They stay in a name that has a visible rune,
// because emoji sequences and some scripts need joiners.
func hasVisibleRune(name string) bool {
	return strings.IndexFunc(name, func(r rune) bool {
		if unicode.In(r, unicode.L, unicode.N, unicode.P, unicode.S) {
			return !isBlankGlyph(r)
		}
		return false
	}) >= 0
}

// hasHiddenRune reports whether text holds a character that a reader cannot
// see, that reorders what is next to it, or that pads it: a character the
// display name sanitizer replaces (control, line and paragraph separator, and
// bidirectional characters), a Unicode format character (Cf, which covers
// zero-width spaces, joiners, byte order marks and tag characters), any space
// (Z, the ASCII one too, so a quoted local part such as "john\ smith" is no
// address here) or a letter that draws nothing (isBlankGlyph). The zero-width
// non-joiner and joiner are refused on purpose, although some Persian and
// Malayalam addresses need them: they cannot reorder text, but they hide, and
// a later change may allow them between letters.
func hasHiddenRune(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool {
		return isForbiddenTextRune(r) || isBlankGlyph(r) || unicode.In(r, unicode.Cf, unicode.Z)
	}) >= 0
}

// atSigns are the characters that read as "@": the ASCII one and the two whose
// compatibility form (Unicode NFKC and NFKD) holds one, the full-width U+FF20
// and the small U+FE6B. The standard library has no such folding, and a scan of
// every code point finds no other, so a short fixed list is enough.
const atSigns = "@\uFF20\uFE6B"

// HasAtSign reports whether text holds an at sign or a look-alike of one.
func HasAtSign(text string) bool { return strings.ContainsAny(text, atSigns) }

// localPartHoldsAtSign reports whether the local part of an address, which is
// what comes before the last "@", holds an at sign or a look-alike. A quoted
// local part may hold one, as in "ceo@bank.test-----"@evil.test, so that a cut
// of the drawn text shows another domain than the real one.
func localPartHoldsAtSign(address string) bool {
	at := strings.LastIndex(address, "@")
	return at > 0 && HasAtSign(address[:at])
}

// isBlankGlyph reports the letters and symbols that draw nothing.
func isBlankGlyph(r rune) bool {
	switch r {
	case 0x115f, 0x1160, 0x3164, 0xffa0, 0x2800:
		return true
	}
	return false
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

// Label is the text that stands for the addressee on a line. The name is
// untrusted, so a name that holds an at sign and is not the address is a
// look-alike of one, and the address replaces it. Without a name the address
// stands for the addressee. An addressee with no address shows its name as it
// is.
func (a Addressee) Label() string {
	address := a.address.address
	if address == "" {
		return a.name
	}
	if a.name == "" || (HasAtSign(a.name) && !strings.EqualFold(a.name, address)) {
		return address
	}
	return a.name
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

// RestoreMessageRecipients rebuilds recipients a cache stored. It runs the
// entries through NewMessageRecipients, so names are sanitized and addresses
// parsed again, and it fails with ErrInvalidMessageRecipients when any entry
// would be dropped or counted as unlisted, which includes going over the cap,
// or when unlisted is negative. It does not check that the result equals the
// entries it was given. A caller that needs the exact stored text, as the
// cache does, compares the re-encoded result itself.
func RestoreMessageRecipients(to, cc, bcc []RecipientEntry, unlisted int) (MessageRecipients, error) {
	recipients := NewMessageRecipients(to, cc, bcc)
	if unlisted < 0 || recipients.unlisted != 0 {
		return MessageRecipients{}, ErrInvalidMessageRecipients
	}
	recipients.unlisted = unlisted
	return recipients, nil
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
