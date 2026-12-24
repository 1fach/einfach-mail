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

// MaxDraftRecipients bounds the To, Cc, and Bcc addresses of one draft together,
// so a provider request cannot grow without limit.
const MaxDraftRecipients = 500

const MaxDraftVersionBytes = 512

var (
	ErrInvalidDraftVersion    = errors.New("the draft version is not a valid provider change key")
	ErrInvalidDraftSubject    = errors.New("the draft subject must be a single line without control characters")
	ErrTooManyDraftRecipients = errors.New("the draft has too many recipients")
	ErrDraftUnchanged         = errors.New("the draft update changes nothing")
	ErrDraftAccountMismatch   = errors.New("the draft values belong to different accounts")
)

// DraftOperationID identifies one draft creation. The provider stores it on the
// draft, so a draft whose creation outcome is unknown can be found again without
// creating a second one.
type DraftOperationID struct{ uuid shared.UUID }

func NewDraftOperationID() DraftOperationID {
	return DraftOperationID{uuid: shared.NewRandomUUID()}
}

func DraftOperationIDFromUUID(uuid shared.UUID) DraftOperationID {
	return DraftOperationID{uuid: uuid}
}

func (id DraftOperationID) UUID() shared.UUID { return id.uuid }

func (id DraftOperationID) String() string { return "DraftOperationID(" + id.uuid.String() + ")" }

// DraftVersion is a server draft's change key. A write that names a version
// succeeds only while the server still holds it.
type DraftVersion struct{ value string }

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

func (v DraftVersion) Value() string { return v.value }

func (v DraftVersion) Equal(other DraftVersion) bool { return v.value == other.value }

func (DraftVersion) String() string { return "DraftVersion(" + shared.Redacted + ")" }

func (v DraftVersion) GoString() string { return v.String() }

func (v DraftVersion) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, v.String()) }

// DraftContent is the editable part of a server draft. It holds no attachment.
// Its body is plain text, or HTML that the application checked the composer
// can show in full.
type DraftContent struct {
	to, cc, bcc []Recipient
	subject     string
	body        OutgoingBody
	from        shared.Option[Recipient]
}

// NewDraftContent removes case-only duplicates from each list, keeping the first
// one. The lists hold at most MaxDraftRecipients together. The subject is
// trimmed, may be empty, and must be one line without control characters. from
// is the chosen alias, or none for the primary address.
func NewDraftContent(
	to, cc, bcc []Recipient,
	subject string,
	body OutgoingBody,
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

func (c DraftContent) To() []Recipient { return slices.Clone(c.to) }

func (c DraftContent) Cc() []Recipient { return slices.Clone(c.cc) }

func (c DraftContent) Bcc() []Recipient { return slices.Clone(c.bcc) }

func (c DraftContent) Subject() string { return c.subject }

func (c DraftContent) Body() OutgoingBody { return c.body }

// WithBody returns a copy with body in place of the current one.
func (c DraftContent) WithBody(body OutgoingBody) DraftContent {
	c.body = body
	return c
}

func (c DraftContent) From() shared.Option[Recipient] { return c.from }

func (c DraftContent) HasRecipients() bool {
	return len(c.to)+len(c.cc)+len(c.bcc) > 0
}

func (c DraftContent) AllRecipients() []Recipient {
	all := make([]Recipient, 0, len(c.to)+len(c.cc)+len(c.bcc))
	all = append(all, c.to...)
	all = append(all, c.cc...)
	return append(all, c.bcc...)
}

func (c DraftContent) Equal(other DraftContent) bool {
	return slices.Equal(c.to, other.to) &&
		slices.Equal(c.cc, other.cc) &&
		slices.Equal(c.bcc, other.bcc) &&
		c.subject == other.subject &&
		c.body == other.body &&
		c.from == other.from
}

func (DraftContent) String() string { return "DraftContent(" + shared.Redacted + ")" }

func (c DraftContent) GoString() string { return c.String() }

func (c DraftContent) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

type VersionedServerDraft struct {
	accountID shared.AccountID
	messageID shared.MessageID
	version   DraftVersion
	content   DraftContent
}

// NewVersionedServerDraft returns shared.ErrEmptyIdentifier for a zero account
// or message ID and ErrInvalidDraftVersion for a zero version.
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

func (d VersionedServerDraft) AccountID() shared.AccountID { return d.accountID }

// MessageID stays the draft's identity.
func (d VersionedServerDraft) MessageID() shared.MessageID { return d.messageID }

func (d VersionedServerDraft) Version() DraftVersion { return d.version }

func (d VersionedServerDraft) Content() DraftContent { return d.content }

func (VersionedServerDraft) String() string { return "VersionedServerDraft(" + shared.Redacted + ")" }

func (d VersionedServerDraft) GoString() string { return d.String() }

func (d VersionedServerDraft) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, d.String())
}

// DraftUpdate replaces a server draft's content, guarded by the version the
// caller last saw.
type DraftUpdate struct {
	source  VersionedServerDraft
	updated DraftContent
}

// NewDraftUpdate returns ErrDraftUnchanged for equal content, so a no-op never
// becomes a write.
func NewDraftUpdate(source VersionedServerDraft, updated DraftContent) (DraftUpdate, error) {
	if source.content.Equal(updated) {
		return DraftUpdate{}, ErrDraftUnchanged
	}
	return DraftUpdate{source: source, updated: updated}, nil
}

func (u DraftUpdate) Source() VersionedServerDraft { return u.source }

func (u DraftUpdate) Updated() DraftContent { return u.updated }

func (DraftUpdate) String() string { return "DraftUpdate(" + shared.Redacted + ")" }

func (u DraftUpdate) GoString() string { return u.String() }

func (u DraftUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }

// PendingDraftCreation is a body-free marker for a draft whose creation request
// may have reached the provider. It is persisted before the request and kept
// until the draft is found or known not to exist.
type PendingDraftCreation struct {
	accountID   shared.AccountID
	operationID DraftOperationID
	subject     shared.Option[string]
	createdAt   time.Time
}

func NewPendingDraftCreation(
	accountID shared.AccountID,
	operationID DraftOperationID,
	subject shared.Option[string],
	createdAt time.Time,
) PendingDraftCreation {
	return PendingDraftCreation{accountID: accountID, operationID: operationID, subject: subject, createdAt: createdAt.UTC()}
}

func (p PendingDraftCreation) AccountID() shared.AccountID { return p.accountID }

func (p PendingDraftCreation) OperationID() DraftOperationID { return p.operationID }

// Subject is kept so the user can recognise the draft.
func (p PendingDraftCreation) Subject() shared.Option[string] { return p.subject }

func (p PendingDraftCreation) CreatedAt() time.Time { return p.createdAt }

func (p PendingDraftCreation) String() string {
	return fmt.Sprintf(
		"PendingDraftCreation{account_id: %v, operation_id: %v, subject: %s, created_at: %s}",
		p.accountID, p.operationID, shared.Redacted, p.createdAt.Format(time.RFC3339Nano),
	)
}

func (p PendingDraftCreation) GoString() string { return p.String() }

func (p PendingDraftCreation) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}
