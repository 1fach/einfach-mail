package mail

import (
	"fmt"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
)

// BodyType is the format declared for a message body.
type BodyType int

const (
	// BodyTypeHTML marks an untrusted HTML body.
	BodyTypeHTML BodyType = iota + 1
	// BodyTypeText marks a plain-text body.
	BodyTypeText
)

func (t BodyType) String() string {
	switch t {
	case BodyTypeHTML:
		return "Html"
	case BodyTypeText:
		return "Text"
	default:
		return fmt.Sprintf("BodyType(%d)", int(t))
	}
}

// MessageBody is a body returned by a provider for storage and later
// display-time sanitization.
//
// The content is untrusted. Callers must sanitize HTML before passing it to a view.
type MessageBody struct {
	contentType BodyType
	content     string
}

// NewMessageBody creates a body with its provider-declared content type and raw content.
func NewMessageBody(contentType BodyType, content string) MessageBody {
	return MessageBody{contentType: contentType, content: content}
}

// ContentType returns whether the body contains HTML or plain text.
func (b MessageBody) ContentType() BodyType { return b.contentType }

// Content returns the raw, untrusted body content.
func (b MessageBody) Content() string { return b.content }

func (b MessageBody) String() string {
	return fmt.Sprintf("MessageBody{content_type: %v, content: %s}", b.contentType, shared.Redacted)
}

// Format prints the redacted form for every verb.
func (b MessageBody) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, b.String()) }

// ReadState is whether a message is read in the synchronized mailbox state.
type ReadState int

const (
	// ReadStateRead marks a read message.
	ReadStateRead ReadState = iota + 1
	// ReadStateUnread marks an unread message.
	ReadStateUnread
)

func (s ReadState) String() string {
	switch s {
	case ReadStateRead:
		return "Read"
	case ReadStateUnread:
		return "Unread"
	default:
		return fmt.Sprintf("ReadState(%d)", int(s))
	}
}

// FollowUpFlagStatus is the synchronized follow-up state of a message.
type FollowUpFlagStatus int

const (
	// FollowUpNotFlagged marks a message without a follow-up flag.
	FollowUpNotFlagged FollowUpFlagStatus = iota + 1
	// FollowUpFlagged marks a message flagged for follow-up.
	FollowUpFlagged
	// FollowUpComplete marks a completed follow-up flag.
	FollowUpComplete
)

func (s FollowUpFlagStatus) String() string {
	switch s {
	case FollowUpNotFlagged:
		return "NotFlagged"
	case FollowUpFlagged:
		return "Flagged"
	case FollowUpComplete:
		return "Complete"
	default:
		return fmt.Sprintf("FollowUpFlagStatus(%d)", int(s))
	}
}

// Importance is the sender-set importance of a message.
//
// The zero value is none of the levels. A message whose importance is not
// known has no Importance at all, so absence is never read as Normal.
type Importance int

const (
	// ImportanceLow marks a message the sender set to low importance.
	ImportanceLow Importance = iota + 1
	// ImportanceNormal marks a message with ordinary importance.
	ImportanceNormal
	// ImportanceHigh marks a message the sender set to high importance.
	ImportanceHigh
)

// ParseImportance reads the importance names that Microsoft Graph (low, normal,
// high) and EWS (Low, Normal, High) send. The match ignores case and does not
// trim, so anything else, including an empty string, reports false.
func ParseImportance(raw string) (Importance, bool) {
	switch {
	case strings.EqualFold(raw, "low"):
		return ImportanceLow, true
	case strings.EqualFold(raw, "normal"):
		return ImportanceNormal, true
	case strings.EqualFold(raw, "high"):
		return ImportanceHigh, true
	default:
		return 0, false
	}
}

func (i Importance) String() string {
	switch i {
	case ImportanceLow:
		return "Low"
	case ImportanceNormal:
		return "Normal"
	case ImportanceHigh:
		return "High"
	default:
		return fmt.Sprintf("Importance(%d)", int(i))
	}
}

// JunkStatus is the requested junk-mail state for a message.
type JunkStatus int

const (
	// JunkStatusJunk moves the message to Junk Email.
	JunkStatusJunk JunkStatus = iota + 1
	// JunkStatusNotJunk restores the message to Inbox.
	JunkStatusNotJunk
)

func (s JunkStatus) String() string {
	switch s {
	case JunkStatusJunk:
		return "Junk"
	case JunkStatusNotJunk:
		return "NotJunk"
	default:
		return fmt.Sprintf("JunkStatus(%d)", int(s))
	}
}

// MessageOrigin keeps the distinct from and sender mailbox roles of a message.
type MessageOrigin struct {
	from   shared.Option[Mailbox]
	sender shared.Option[Mailbox]
}

// NewMessageOrigin creates origin metadata while preserving the two mailbox roles.
func NewMessageOrigin(from, sender shared.Option[Mailbox]) MessageOrigin {
	return MessageOrigin{from: from, sender: sender}
}

// From returns the mailbox the message is from, when available.
func (o MessageOrigin) From() shared.Option[Mailbox] { return o.from }

// Sender returns the actual sender, when available.
func (o MessageOrigin) Sender() shared.Option[Mailbox] { return o.sender }

// ClassificationSender returns the mailbox a sender classification rule applies
// to: the from mailbox, or the sender mailbox when the message has no from.
func (o MessageOrigin) ClassificationSender() (Mailbox, bool) {
	if from, ok := o.from.Get(); ok {
		return from, true
	}
	return o.sender.Get()
}

func (o MessageOrigin) String() string {
	return fmt.Sprintf("MessageOrigin{from: %v, sender: %v}", o.from, o.sender)
}

// Format prints the redacted form for every verb.
func (o MessageOrigin) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, o.String()) }

// MessageMetadata is the metadata shown when browsing a message list. It never
// includes body content.
type MessageMetadata struct {
	subject            shared.Option[string]
	origin             MessageOrigin
	receivedAt         time.Time
	readState          ReadState
	followUpFlagStatus shared.Option[FollowUpFlagStatus]
	preview            shared.Option[Preview]
	hasAttachments     shared.Option[bool]
	importance         shared.Option[Importance]
	isDraft            shared.Option[bool]

	inferenceClassification shared.Option[InferenceClassification]

	categories shared.Option[[]CategoryName]
}

// NewMessageMetadata creates message-list metadata with no subject, follow-up
// status, preview, attachment flag, importance, or inference classification. The received instant is stored in UTC.
func NewMessageMetadata(origin MessageOrigin, receivedAt time.Time, readState ReadState) MessageMetadata {
	return MessageMetadata{origin: origin, receivedAt: receivedAt.UTC(), readState: readState}
}

// WithSubject returns a copy with the subject, or none.
func (m MessageMetadata) WithSubject(subject shared.Option[string]) MessageMetadata {
	m.subject = subject
	return m
}

// WithFollowUpFlagStatus returns a copy with the synchronized follow-up status, or none.
func (m MessageMetadata) WithFollowUpFlagStatus(status shared.Option[FollowUpFlagStatus]) MessageMetadata {
	m.followUpFlagStatus = status
	return m
}

// WithPreview returns a copy with the plain-text opening of the body, or none.
func (m MessageMetadata) WithPreview(preview shared.Option[Preview]) MessageMetadata {
	m.preview = preview
	return m
}

// WithHasAttachments returns a copy with the attachment flag, or none when it is unknown.
func (m MessageMetadata) WithHasAttachments(hasAttachments shared.Option[bool]) MessageMetadata {
	m.hasAttachments = hasAttachments
	return m
}

// WithIsDraft returns a copy with the draft flag, or none when it is unknown.
func (m MessageMetadata) WithIsDraft(isDraft shared.Option[bool]) MessageMetadata {
	m.isDraft = isDraft
	return m
}

// WithImportance returns a copy with the importance, or none when it is unknown.
func (m MessageMetadata) WithImportance(importance shared.Option[Importance]) MessageMetadata {
	m.importance = importance
	return m
}

// WithInferenceClassification returns a copy with the Focused or Other
// classification, or none when it is unknown.
func (m MessageMetadata) WithInferenceClassification(classification shared.Option[InferenceClassification]) MessageMetadata {
	m.inferenceClassification = classification
	return m
}

// Subject returns the subject, when one is available.
func (m MessageMetadata) Subject() shared.Option[string] { return m.subject }

// Origin returns the message's from and sender mailboxes.
func (m MessageMetadata) Origin() MessageOrigin { return m.origin }

// ReceivedAt returns the message's received instant in UTC.
func (m MessageMetadata) ReceivedAt() time.Time { return m.receivedAt }

// ReadState returns the synchronized read state.
func (m MessageMetadata) ReadState() ReadState { return m.readState }

// FollowUpFlagStatus returns the synchronized follow-up flag status.
//
// None means the cache has no current status for this message.
func (m MessageMetadata) FollowUpFlagStatus() shared.Option[FollowUpFlagStatus] {
	return m.followUpFlagStatus
}

// Preview returns the plain-text opening of the body. None means the message has no preview.
func (m MessageMetadata) Preview() shared.Option[Preview] { return m.preview }

// HasAttachments reports whether the server says the message has at least one
// non-inline attachment.
//
// None means the value is unknown: the provider has not sent it, or sent
// something that is not a boolean. It never means false.
func (m MessageMetadata) HasAttachments() shared.Option[bool] { return m.hasAttachments }

// IsDraft reports whether the server says the message is an unsent draft.
//
// None means the value is unknown: the provider has not sent it, or sent
// something that is not a boolean. It never means true, so an unknown message
// is never offered for editing as a draft.
func (m MessageMetadata) IsDraft() shared.Option[bool] { return m.isDraft }

// Importance returns the sender-set importance.
//
// None means the value is unknown: the provider has not sent it, or sent
// something that is not a known level. It never means Normal.
func (m MessageMetadata) Importance() shared.Option[Importance] { return m.importance }

// InferenceClassification returns the Focused or Other classification the
// server gave the message.
//
// None means the value is unknown: the provider has not sent it, or sent
// something that is neither. It never means Focused.
func (m MessageMetadata) InferenceClassification() shared.Option[InferenceClassification] {
	return m.inferenceClassification
}

// WithCategories returns a copy with the message's categories. None means they
// are unknown, and Some of an empty list means the message has none. The list
// is copied.
func (m MessageMetadata) WithCategories(categories shared.Option[[]CategoryName]) MessageMetadata {
	m.categories = copyCategories(categories)
	return m
}

// Categories returns a copy of the message's categories.
//
// None means they are unknown: the provider has not sent them, or sent
// something unusable. It never means the message has none, which is Some of an
// empty list.
func (m MessageMetadata) Categories() shared.Option[[]CategoryName] {
	return copyCategories(m.categories)
}

func copyCategories(categories shared.Option[[]CategoryName]) shared.Option[[]CategoryName] {
	list, ok := categories.Get()
	if !ok {
		return categories
	}
	return shared.Some(append(make([]CategoryName, 0, len(list)), list...))
}

// ApplyPatch applies the changed fields in patch.
func (m *MessageMetadata) ApplyPatch(patch MessageMetadataPatch) {
	patch.subject.applyTo(&m.subject)
	patch.from.applyTo(&m.origin.from)
	patch.sender.applyTo(&m.origin.sender)
	patch.receivedAt.applyTo(&m.receivedAt)
	patch.readState.applyTo(&m.readState)
	patch.followUpFlagStatus.applyTo(&m.followUpFlagStatus)
	patch.preview.applyTo(&m.preview)
	patch.hasAttachments.applyTo(&m.hasAttachments)
	patch.importance.applyTo(&m.importance)
	patch.isDraft.applyTo(&m.isDraft)
	patch.inferenceClassification.applyTo(&m.inferenceClassification)
	if patch.categories.set {
		m.categories = copyCategories(patch.categories.value)
	}
}

func (m MessageMetadata) String() string {
	return fmt.Sprintf(
		"MessageMetadata{subject: %s, origin: %v, received_at: %s, read_state: %v, "+
			"follow_up_flag_status: %v, preview: %v, has_attachments: %v, importance: %v, "+
			"is_draft: %v, inference_classification: %v, categories: %v}",
		shared.Redacted,
		m.origin,
		shared.Redacted,
		m.readState,
		m.followUpFlagStatus,
		m.preview,
		m.hasAttachments,
		m.importance,
		m.isDraft,
		m.inferenceClassification,
		m.categories,
	)
}

// Format prints the redacted form for every verb.
func (m MessageMetadata) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }

// fieldUpdate is one field of a sparse patch: unchanged, or set to a new value.
type fieldUpdate[T any] struct {
	value T
	set   bool
}

func setTo[T any](value T) fieldUpdate[T] {
	return fieldUpdate[T]{value: value, set: true}
}

func (u fieldUpdate[T]) applyTo(field *T) {
	if u.set {
		*field = u.value
	}
}

func (u fieldUpdate[T]) String() string {
	if u.set {
		return "Set(" + shared.Redacted + ")"
	}
	return "Unchanged"
}

// MessageMetadataPatch is a sparse set of message metadata fields to update.
//
// The zero value leaves every field unchanged. Setting an optional field to
// None marks it as explicitly cleared.
type MessageMetadataPatch struct {
	subject            fieldUpdate[shared.Option[string]]
	from               fieldUpdate[shared.Option[Mailbox]]
	sender             fieldUpdate[shared.Option[Mailbox]]
	receivedAt         fieldUpdate[time.Time]
	readState          fieldUpdate[ReadState]
	followUpFlagStatus fieldUpdate[shared.Option[FollowUpFlagStatus]]
	preview            fieldUpdate[shared.Option[Preview]]
	hasAttachments     fieldUpdate[shared.Option[bool]]
	importance         fieldUpdate[shared.Option[Importance]]
	isDraft            fieldUpdate[shared.Option[bool]]

	inferenceClassification fieldUpdate[shared.Option[InferenceClassification]]

	categories fieldUpdate[shared.Option[[]CategoryName]]
}

// SetSubject replaces or clears the subject when the patch is applied.
func (p *MessageMetadataPatch) SetSubject(subject shared.Option[string]) {
	p.subject = setTo(subject)
}

// SetFrom replaces or clears the from mailbox when the patch is applied.
func (p *MessageMetadataPatch) SetFrom(from shared.Option[Mailbox]) {
	p.from = setTo(from)
}

// SetSender replaces or clears the sender mailbox when the patch is applied.
func (p *MessageMetadataPatch) SetSender(sender shared.Option[Mailbox]) {
	p.sender = setTo(sender)
}

// SetReceivedAt replaces the received instant, stored in UTC, when the patch is applied.
func (p *MessageMetadataPatch) SetReceivedAt(receivedAt time.Time) {
	p.receivedAt = setTo(receivedAt.UTC())
}

// SetReadState replaces the read state when the patch is applied.
func (p *MessageMetadataPatch) SetReadState(readState ReadState) {
	p.readState = setTo(readState)
}

// SetFollowUpFlagStatus replaces or clears the follow-up flag status when the patch is applied.
func (p *MessageMetadataPatch) SetFollowUpFlagStatus(status shared.Option[FollowUpFlagStatus]) {
	p.followUpFlagStatus = setTo(status)
}

// SetPreview replaces or clears the preview when the patch is applied.
func (p *MessageMetadataPatch) SetPreview(preview shared.Option[Preview]) {
	p.preview = setTo(preview)
}

// SetHasAttachments replaces the attachment flag, or makes it unknown with
// None, when the patch is applied.
func (p *MessageMetadataPatch) SetHasAttachments(hasAttachments shared.Option[bool]) {
	p.hasAttachments = setTo(hasAttachments)
}

// SetIsDraft replaces the draft flag, or makes it unknown with None, when the
// patch is applied.
func (p *MessageMetadataPatch) SetIsDraft(isDraft shared.Option[bool]) {
	p.isDraft = setTo(isDraft)
}

// SetImportance replaces the importance, or makes it unknown with None, when
// the patch is applied.
func (p *MessageMetadataPatch) SetImportance(importance shared.Option[Importance]) {
	p.importance = setTo(importance)
}

// SetInferenceClassification replaces the classification, or makes it unknown
// with None, when the patch is applied.
func (p *MessageMetadataPatch) SetInferenceClassification(classification shared.Option[InferenceClassification]) {
	p.inferenceClassification = setTo(classification)
}

// SetCategories replaces the categories, or makes them unknown with None, when
// the patch is applied. The list is copied.
func (p *MessageMetadataPatch) SetCategories(categories shared.Option[[]CategoryName]) {
	p.categories = setTo(copyCategories(categories))
}

// CompleteMessage builds a new message when the patch sets the received
// instant and read state, the only fields a message cannot do without.
//
// An unset subject, from, sender, follow-up status, preview, attachment flag,
// importance, draft flag, inference classification, or categories becomes None,
// because a provider omits those on some messages, such as an unsent draft that
// has no from or sender. It reports false when a required field is unchanged.
// ApplyPatch is unaffected: on a cached message an unset field keeps its value.
func (p MessageMetadataPatch) CompleteMessage(folder FolderReference, id shared.MessageID) (Message, bool) {
	complete := p.receivedAt.set && p.readState.set
	if !complete {
		return Message{}, false
	}
	metadata := NewMessageMetadata(
		NewMessageOrigin(p.from.value, p.sender.value),
		p.receivedAt.value,
		p.readState.value,
	).
		WithSubject(p.subject.value).
		WithFollowUpFlagStatus(p.followUpFlagStatus.value).
		WithPreview(p.preview.value).
		WithHasAttachments(p.hasAttachments.value).
		WithImportance(p.importance.value).
		WithIsDraft(p.isDraft.value).
		WithInferenceClassification(p.inferenceClassification.value).
		WithCategories(p.categories.value)
	return NewMessage(folder, id, metadata), true
}

func (p MessageMetadataPatch) String() string {
	return fmt.Sprintf(
		"MessageMetadataPatch{subject: %v, from: %v, sender: %v, received_at: %v, read_state: %v, "+
			"follow_up_flag_status: %v, preview: %v, has_attachments: %v, importance: %v, "+
			"is_draft: %v, inference_classification: %v, categories: %v}",
		p.subject,
		p.from,
		p.sender,
		p.receivedAt,
		p.readState,
		p.followUpFlagStatus,
		p.preview,
		p.hasAttachments,
		p.importance,
		p.isDraft,
		p.inferenceClassification,
		p.categories,
	)
}

// Format prints the redacted form for every verb.
func (p MessageMetadataPatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

// Message is a message's account- and folder-scoped identity and browsing metadata.
type Message struct {
	folder   FolderReference
	id       shared.MessageID
	metadata MessageMetadata
}

// NewMessage creates a message record within an account-scoped folder.
func NewMessage(folder FolderReference, id shared.MessageID, metadata MessageMetadata) Message {
	return Message{folder: folder, id: id, metadata: metadata}
}

// Folder returns the account-scoped folder containing this message.
func (m Message) Folder() FolderReference { return m.folder }

// ID returns the provider-issued message identifier.
func (m Message) ID() shared.MessageID { return m.id }

// Metadata returns the metadata used to browse this message.
func (m Message) Metadata() MessageMetadata { return m.metadata }

// ApplyPatch applies the fields present in a provider delta patch to this message.
func (m *Message) ApplyPatch(patch MessageMetadataPatch) {
	m.metadata.ApplyPatch(patch)
}

func (m Message) String() string {
	return fmt.Sprintf("Message{folder: %v, id: %v, metadata: %v}", m.folder, m.id, m.metadata)
}

// Format prints the redacted form for every verb.
func (m Message) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }
