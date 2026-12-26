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

// VersionedServerDraft is a server draft as one read saw it: its identity, its
// version, its content and the files it holds. The files are only those the
// composer can show, keep and remove (see CheckDraftAttachments).
type VersionedServerDraft struct {
	accountID   shared.AccountID
	messageID   shared.MessageID
	version     DraftVersion
	content     DraftContent
	attachments []Attachment
}

// NewVersionedServerDraft returns shared.ErrEmptyIdentifier for a zero account
// or message ID and ErrInvalidDraftVersion for a zero version. The draft holds
// no files until WithAttachments names them.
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

// WithAttachments returns a copy that holds files. It returns
// ErrDraftAttachmentUnsupported unless every file is one the composer can show
// and the files fit the outgoing bounds together.
func (d VersionedServerDraft) WithAttachments(files []Attachment) (VersionedServerDraft, error) {
	checked, err := CheckDraftAttachments(files)
	if err != nil {
		return VersionedServerDraft{}, err
	}
	d.attachments = checked
	return d, nil
}

func (d VersionedServerDraft) AccountID() shared.AccountID { return d.accountID }

// MessageID stays the draft's identity.
func (d VersionedServerDraft) MessageID() shared.MessageID { return d.messageID }

func (d VersionedServerDraft) Version() DraftVersion { return d.version }

func (d VersionedServerDraft) Content() DraftContent { return d.content }

// Attachments returns a copy of the files the draft holds.
func (d VersionedServerDraft) Attachments() []Attachment { return slices.Clone(d.attachments) }

func (VersionedServerDraft) String() string { return "VersionedServerDraft(" + shared.Redacted + ")" }

func (d VersionedServerDraft) GoString() string { return d.String() }

func (d VersionedServerDraft) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, d.String())
}

// DraftUpdate replaces a server draft's content and files, guarded by the
// version the caller last saw. The files are an explicit list of additions
// and of removals from the files the source holds.
type DraftUpdate struct {
	source    VersionedServerDraft
	updated   DraftContent
	additions []OutgoingAttachment
	removals  []AttachmentID
}

// NewDraftUpdate changes the content only. It returns ErrDraftUnchanged for
// equal content, so a no-op never becomes a write.
func NewDraftUpdate(source VersionedServerDraft, updated DraftContent) (DraftUpdate, error) {
	return NewDraftFilesUpdate(source, updated, nil, nil)
}

// NewDraftFilesUpdate returns ErrDraftUnchanged when the content is equal and
// no file is added or removed. A removal must name a file the source holds
// (ErrDraftAttachmentUnknown), and the files that remain plus the additions
// must fit the outgoing bounds (see ValidateDraftFiles).
func NewDraftFilesUpdate(
	source VersionedServerDraft,
	updated DraftContent,
	additions []OutgoingAttachment,
	removals []AttachmentID,
) (DraftUpdate, error) {
	kept, err := keptAttachments(source.attachments, removals)
	if err != nil {
		return DraftUpdate{}, err
	}
	if err := ValidateDraftFiles(kept, additions); err != nil {
		return DraftUpdate{}, err
	}
	if source.content.Equal(updated) && len(additions) == 0 && len(removals) == 0 {
		return DraftUpdate{}, ErrDraftUnchanged
	}
	return DraftUpdate{
		source:    source,
		updated:   updated,
		additions: slices.Clone(additions),
		removals:  slices.Clone(removals),
	}, nil
}

func (u DraftUpdate) Source() VersionedServerDraft { return u.source }

func (u DraftUpdate) Updated() DraftContent { return u.updated }

// Additions returns a copy of the files to upload.
func (u DraftUpdate) Additions() []OutgoingAttachment { return slices.Clone(u.additions) }

// Removals returns a copy of the IDs of the files to delete.
func (u DraftUpdate) Removals() []AttachmentID { return slices.Clone(u.removals) }

// ChangesFiles reports whether the update writes a file, which makes the save
// more than one write.
func (u DraftUpdate) ChangesFiles() bool { return len(u.additions) > 0 || len(u.removals) > 0 }

// KeptFiles returns the files of the source that the update leaves in place.
func (u DraftUpdate) KeptFiles() []Attachment {
	kept, _ := keptAttachments(u.source.attachments, u.removals)
	return kept
}

// ConfirmsFiles reports whether got is the draft's files after the update: the
// source's files without the removals, plus the additions.
func (u DraftUpdate) ConfirmsFiles(got []Attachment) bool {
	kept, err := keptAttachments(u.source.attachments, u.removals)
	return err == nil && filesMatch(kept, u.additions, got)
}

func (DraftUpdate) String() string { return "DraftUpdate(" + shared.Redacted + ")" }

func (u DraftUpdate) GoString() string { return u.String() }

func (u DraftUpdate) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, u.String()) }

// DraftSavePhase is where a multi-write draft save stands when it is not
// complete. A complete save has no marker, so completion is not a phase.
type DraftSavePhase int

const (
	// DraftSaveCreateUncertain means the create may have reached the server and
	// no draft ID is known. The draft is found again by its operation tag.
	DraftSaveCreateUncertain DraftSavePhase = iota + 1
	// DraftSaveStepUncertain means a write to a known draft may have reached the
	// server, so the draft may hold part of the save.
	DraftSaveStepUncertain
	// DraftSaveIncomplete means every write dispatched so far was confirmed or
	// refused, and the save is still not complete. The draft holds the confirmed
	// part only.
	DraftSaveIncomplete
)

func (p DraftSavePhase) String() string {
	switch p {
	case DraftSaveCreateUncertain:
		return "create_uncertain"
	case DraftSaveStepUncertain:
		return "step_uncertain"
	case DraftSaveIncomplete:
		return "incomplete"
	default:
		return "unknown"
	}
}

// ErrDraftSavePhaseTransition reports a marker change the phases do not allow.
var ErrDraftSavePhaseTransition = errors.New("invalid draft save phase transition")

// PendingDraftSave is the body-free marker of a draft save that is not known to
// be complete. It is persisted before the first write and kept until a read
// shows the save complete, the user accepts the draft as it is, or the draft is
// discarded. It holds no body, address or file name.
type PendingDraftSave struct {
	accountID   shared.AccountID
	operationID DraftOperationID
	subject     shared.Option[string]
	createdAt   time.Time
	phase       DraftSavePhase
	draftID     shared.Option[shared.MessageID]
	hasFiles    bool
}

// NewPendingDraftSave starts a save that creates the draft.
func NewPendingDraftSave(
	accountID shared.AccountID,
	operationID DraftOperationID,
	subject shared.Option[string],
	createdAt time.Time,
) PendingDraftSave {
	return PendingDraftSave{
		accountID:   accountID,
		operationID: operationID,
		subject:     subject,
		createdAt:   createdAt.UTC(),
		phase:       DraftSaveCreateUncertain,
		draftID:     shared.None[shared.MessageID](),
	}
}

// NewPendingDraftEdit starts a save of changes to the draft draftID, whose
// writes may reach the server from now on.
func NewPendingDraftEdit(
	accountID shared.AccountID,
	operationID DraftOperationID,
	draftID shared.MessageID,
	subject shared.Option[string],
	createdAt time.Time,
) PendingDraftSave {
	pending := NewPendingDraftSave(accountID, operationID, subject, createdAt)
	return pending.ForDraft(draftID, true)
}

// RestorePendingDraftSave decodes a stored marker. It returns
// ErrDraftSavePhaseTransition when the phase and the draft ID do not agree.
func RestorePendingDraftSave(
	accountID shared.AccountID,
	operationID DraftOperationID,
	subject shared.Option[string],
	createdAt time.Time,
	phase DraftSavePhase,
	draftID shared.Option[shared.MessageID],
	hasFiles bool,
) (PendingDraftSave, error) {
	switch {
	case phase == DraftSaveCreateUncertain && !draftID.IsSome():
	case (phase == DraftSaveStepUncertain || phase == DraftSaveIncomplete) && draftID.IsSome():
	default:
		return PendingDraftSave{}, ErrDraftSavePhaseTransition
	}
	pending := NewPendingDraftSave(accountID, operationID, subject, createdAt)
	pending.phase, pending.draftID, pending.hasFiles = phase, draftID, hasFiles
	return pending, nil
}

// WithFiles marks a save that writes files, so a draft found after an unknown
// create is not taken for complete.
func (p PendingDraftSave) WithFiles() PendingDraftSave {
	p.hasFiles = true
	return p
}

// ForDraft records the draft the save writes. An uncertain write leaves the
// marker in DraftSaveStepUncertain, and a refused one in DraftSaveIncomplete.
func (p PendingDraftSave) ForDraft(draftID shared.MessageID, uncertain bool) PendingDraftSave {
	p.draftID = shared.Some(draftID)
	p.phase = DraftSaveIncomplete
	if uncertain {
		p.phase = DraftSaveStepUncertain
	}
	return p
}

// Reconciled records that a read showed the draft as the server holds it, so no
// write is uncertain any more. It returns ErrDraftSavePhaseTransition while the
// draft is not known.
func (p PendingDraftSave) Reconciled() (PendingDraftSave, error) {
	if p.phase == DraftSaveCreateUncertain {
		return PendingDraftSave{}, ErrDraftSavePhaseTransition
	}
	p.phase = DraftSaveIncomplete
	return p, nil
}

func (p PendingDraftSave) AccountID() shared.AccountID { return p.accountID }

func (p PendingDraftSave) OperationID() DraftOperationID { return p.operationID }

// Subject is kept so the user can recognise the draft.
func (p PendingDraftSave) Subject() shared.Option[string] { return p.subject }

func (p PendingDraftSave) CreatedAt() time.Time { return p.createdAt }

func (p PendingDraftSave) Phase() DraftSavePhase { return p.phase }

// DraftID is the draft the save writes, once it is known.
func (p PendingDraftSave) DraftID() shared.Option[shared.MessageID] { return p.draftID }

// HasFiles reports whether the save writes files.
func (p PendingDraftSave) HasFiles() bool { return p.hasFiles }

func (p PendingDraftSave) String() string {
	return fmt.Sprintf(
		"PendingDraftSave{account_id: %v, operation_id: %v, phase: %s, subject: %s, created_at: %s}",
		p.accountID, p.operationID, p.phase, shared.Redacted, p.createdAt.Format(time.RFC3339Nano),
	)
}

func (p PendingDraftSave) GoString() string { return p.String() }

func (p PendingDraftSave) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}
