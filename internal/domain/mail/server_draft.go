package mail

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

// MaxDraftRecipients bounds the To, Cc and Bcc addresses of one saved draft
// together, so one draft cannot grow a provider request without limit.
const MaxDraftRecipients = 500

// MaxDraftVersionBytes bounds a provider's change key.
const MaxDraftVersionBytes = 512

var (
	// ErrInvalidDraftVersion reports a draft version that is empty, too long or holds a control character.
	ErrInvalidDraftVersion = errors.New("the draft version is not a valid provider change key")
	// ErrInvalidDraftSubject reports a draft subject that holds a line break or another control character.
	ErrInvalidDraftSubject = errors.New("the draft subject must be a single line without control characters")
	// ErrTooManyDraftRecipients reports a draft with more than MaxDraftRecipients addresses.
	ErrTooManyDraftRecipients = errors.New("the draft has too many recipients")
	// ErrDraftUnchanged reports an update that would write the content the draft already has.
	ErrDraftUnchanged = errors.New("the draft update changes nothing")
	// ErrDraftAccountMismatch reports draft values that belong to different accounts.
	ErrDraftAccountMismatch = errors.New("the draft values belong to different accounts")
)

// DraftOperationID is a local identifier for one draft creation. The provider
// stores it on the draft it creates, so a draft whose creation outcome is
// unknown can be found again without creating a second one.
type DraftOperationID struct{ uuid shared.UUID }

// NewDraftOperationID creates a random identifier for one draft creation.
func NewDraftOperationID() DraftOperationID {
	return DraftOperationID{uuid: shared.NewRandomUUID()}
}

// DraftOperationIDFromUUID restores an identifier validated by the persistence boundary.
func DraftOperationIDFromUUID(uuid shared.UUID) DraftOperationID {
	return DraftOperationID{uuid: uuid}
}

// UUID returns the UUID used by the local cache and the provider's draft tag.
func (id DraftOperationID) UUID() shared.UUID { return id.uuid }

func (id DraftOperationID) String() string { return "DraftOperationID(" + id.uuid.String() + ")" }

// DraftVersion is the provider's change key of a server draft. A write that
// names a version only succeeds while the server still holds that version.
type DraftVersion struct{ value string }

// NewDraftVersion trims a provider change key and checks that it is a
// non-empty single-line value of at most MaxDraftVersionBytes bytes.
func NewDraftVersion(value string) (DraftVersion, error) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > MaxDraftVersionBytes || !utf8.ValidString(value) {
		return DraftVersion{}, ErrInvalidDraftVersion
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return DraftVersion{}, ErrInvalidDraftVersion
	}
	return DraftVersion{value: value}, nil
}

// Value returns the provider change key.
func (v DraftVersion) Value() string { return v.value }

// Equal reports whether both versions name the same server state.
func (v DraftVersion) Equal(other DraftVersion) bool { return v.value == other.value }

func (DraftVersion) String() string { return "DraftVersion(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (v DraftVersion) GoString() string { return v.String() }

// Format prints the redacted form for every verb.
func (v DraftVersion) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, v.String()) }

// DraftContent is the editable part of a server draft: addressing, subject
// and plain-text body. It holds no attachment and no HTML.
type DraftContent struct {
	to, cc, bcc []Recipient
	subject     string
	body        PlainTextBody
	from        shared.Option[Recipient]
}

// NewDraftContent validates a draft's content.
//
// Every list is de-duplicated ignoring case, keeping the first occurrence. The
// lists hold at most MaxDraftRecipients addresses together. The subject is
// trimmed, may be empty, and must be a single line without control characters.
// from is the chosen alias, or none for the primary address.
func NewDraftContent(
	to, cc, bcc []Recipient,
	subject string,
	body PlainTextBody,
	from shared.Option[Recipient],
) (DraftContent, error) {
	subject = strings.TrimSpace(subject)
	if !utf8.ValidString(subject) || strings.ContainsFunc(subject, unicode.IsControl) {
		return DraftContent{}, ErrInvalidDraftSubject
	}
	content := DraftContent{
		to:      dedupeRecipients(to),
		cc:      dedupeRecipients(cc),
		bcc:     dedupeRecipients(bcc),
		subject: subject,
		body:    body,
		from:    from,
	}
	if len(content.to)+len(content.cc)+len(content.bcc) > MaxDraftRecipients {
		return DraftContent{}, ErrTooManyDraftRecipients
	}
	return content, nil
}

func dedupeRecipients(list []Recipient) []Recipient {
	seen := make(map[string]struct{}, len(list))
	kept := make([]Recipient, 0, len(list))
	for _, recipient := range list {
		key := strings.ToLower(recipient.address)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		kept = append(kept, recipient)
	}
	return kept
}

// To returns a copy of the To recipients.
func (c DraftContent) To() []Recipient { return slices.Clone(c.to) }

// Cc returns a copy of the Cc recipients.
func (c DraftContent) Cc() []Recipient { return slices.Clone(c.cc) }

// Bcc returns a copy of the Bcc recipients.
func (c DraftContent) Bcc() []Recipient { return slices.Clone(c.bcc) }

// Subject returns the trimmed single-line subject, possibly empty.
func (c DraftContent) Subject() string { return c.subject }

// Body returns the plain-text body.
func (c DraftContent) Body() PlainTextBody { return c.body }

// From returns the chosen alias, or none for the primary address.
func (c DraftContent) From() shared.Option[Recipient] { return c.from }

// HasRecipients reports whether the draft has at least one To, Cc or Bcc address.
func (c DraftContent) HasRecipients() bool {
	return len(c.to)+len(c.cc)+len(c.bcc) > 0
}

// AllRecipients returns the To, Cc and Bcc addresses in that order.
func (c DraftContent) AllRecipients() []Recipient {
	all := make([]Recipient, 0, len(c.to)+len(c.cc)+len(c.bcc))
	all = append(all, c.to...)
	all = append(all, c.cc...)
	return append(all, c.bcc...)
}

// Equal reports whether both contents hold the same lists, subject, body and sender.
func (c DraftContent) Equal(other DraftContent) bool {
	return slices.Equal(c.to, other.to) &&
		slices.Equal(c.cc, other.cc) &&
		slices.Equal(c.bcc, other.bcc) &&
		c.subject == other.subject &&
		c.body == other.body &&
		c.from == other.from
}

func (DraftContent) String() string { return "DraftContent(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (c DraftContent) GoString() string { return c.String() }

// Format prints the redacted form for every verb.
func (c DraftContent) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// VersionedServerDraft is a draft that exists in the server's Drafts folder,
// at one version of its content.
type VersionedServerDraft struct {
	accountID shared.AccountID
	messageID shared.MessageID
	version   DraftVersion
	content   DraftContent
}

// NewVersionedServerDraft binds server-issued identity and version to content.
//
// It returns shared.ErrEmptyIdentifier for a zero account or message ID and
// ErrInvalidDraftVersion for a zero version.
func NewVersionedServerDraft(
	accountID shared.AccountID,
	messageID shared.MessageID,
	version DraftVersion,
	content DraftContent,
) (VersionedServerDraft, error) {
	if accountID.Value() == "" || messageID.Value() == "" {
		return VersionedServerDraft{}, shared.ErrEmptyIdentifier
	}
	if version.value == "" {
		return VersionedServerDraft{}, ErrInvalidDraftVersion
	}
	return VersionedServerDraft{accountID: accountID, messageID: messageID, version: version, content: content}, nil
}

// AccountID returns the account that owns the draft.
func (d VersionedServerDraft) AccountID() shared.AccountID { return d.accountID }

// MessageID returns the server-issued message ID, which stays the draft's identity.
func (d VersionedServerDraft) MessageID() shared.MessageID { return d.messageID }

// Version returns the change key the content was read or written at.
func (d VersionedServerDraft) Version() DraftVersion { return d.version }

// Content returns the draft's content.
func (d VersionedServerDraft) Content() DraftContent { return d.content }

func (VersionedServerDraft) String() string { return "VersionedServerDraft(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (d VersionedServerDraft) GoString() string { return d.String() }

// Format prints the redacted form for every verb.
func (d VersionedServerDraft) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, d.String())
}

// DraftUpdate replaces a server draft's content, guarded by the version the
// caller last saw.
type DraftUpdate struct {
	source  VersionedServerDraft
	updated DraftContent
}

// NewDraftUpdate pairs a draft at a known version with its new content.
//
// It returns ErrDraftUnchanged when the new content equals the source content,
// so a no-op never becomes a write.
func NewDraftUpdate(source VersionedServerDraft, updated DraftContent) (DraftUpdate, error) {
	if source.content.Equal(updated) {
		return DraftUpdate{}, ErrDraftUnchanged
	}
	return DraftUpdate{source: source, updated: updated}, nil
}

// Source returns the draft and version the update was computed from.
func (u DraftUpdate) Source() VersionedServerDraft { return u.source }

// Updated returns the content the draft should have afterwards.
func (u DraftUpdate) Updated() DraftContent { return u.updated }

func (DraftUpdate) String() string { return "DraftUpdate(" + shared.Redacted + ")" }

// GoString prints the redacted form for %#v.
func (u DraftUpdate) GoString() string { return u.String() }

// Format prints the redacted form for every verb.
func (u DraftUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }

// PendingDraftCreation is a body-free marker for a draft whose creation
// request may have reached the provider. It is persisted before the request
// and kept until the draft is found or known not to exist.
type PendingDraftCreation struct {
	accountID   shared.AccountID
	operationID DraftOperationID
	subject     shared.Option[string]
	createdAt   time.Time
}

// NewPendingDraftCreation creates a marker. createdAt is stored in UTC.
func NewPendingDraftCreation(
	accountID shared.AccountID,
	operationID DraftOperationID,
	subject shared.Option[string],
	createdAt time.Time,
) PendingDraftCreation {
	return PendingDraftCreation{accountID: accountID, operationID: operationID, subject: subject, createdAt: createdAt.UTC()}
}

// AccountID returns the account that owns the marker.
func (p PendingDraftCreation) AccountID() shared.AccountID { return p.accountID }

// OperationID returns the tag the provider stored on the draft.
func (p PendingDraftCreation) OperationID() DraftOperationID { return p.operationID }

// Subject returns the subject kept so the user can recognise the draft.
func (p PendingDraftCreation) Subject() shared.Option[string] { return p.subject }

// CreatedAt returns when the app staged the marker, in UTC.
func (p PendingDraftCreation) CreatedAt() time.Time { return p.createdAt }

func (p PendingDraftCreation) String() string {
	return fmt.Sprintf(
		"PendingDraftCreation{account_id: %v, operation_id: %v, subject: %s, created_at: %s}",
		p.accountID, p.operationID, shared.Redacted, p.createdAt.Format(time.RFC3339Nano),
	)
}

// GoString prints the redacted form for %#v.
func (p PendingDraftCreation) GoString() string { return p.String() }

// Format prints the redacted form for every verb.
func (p PendingDraftCreation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}
