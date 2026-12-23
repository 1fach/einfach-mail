package mail

import (
	"fmt"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
)

type BodyType int

const (
	// BodyTypeHTML marks an untrusted HTML body.
	BodyTypeHTML BodyType = iota + 1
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

// MessageBody is an untrusted body as a provider returned it. Callers must
// sanitize HTML before passing it to a view.
type MessageBody struct {
	contentType BodyType
	content     string
}

func NewMessageBody(contentType BodyType, content string) MessageBody {
	return MessageBody{contentType: contentType, content: content}
}

func (b MessageBody) ContentType() BodyType { return b.contentType }

// Content returns the raw, untrusted body.
func (b MessageBody) Content() string { return b.content }

func (b MessageBody) String() string {
	return fmt.Sprintf("MessageBody{content_type: %v, content: %s}", b.contentType, shared.Redacted)
}

func (b MessageBody) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, b.String()) }

type ReadState int

const (
	ReadStateRead ReadState = iota + 1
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

type FollowUpFlagStatus int

const (
	FollowUpNotFlagged FollowUpFlagStatus = iota + 1
	FollowUpFlagged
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

// Importance is the sender-set importance of a message. The zero value is none
// of the levels. A message of unknown importance has no Importance at all, so
// absence is never read as Normal.
type Importance int

const (
	ImportanceLow Importance = iota + 1
	ImportanceNormal
	ImportanceHigh
)

// ParseImportance reads the names that Microsoft Graph (low, normal, high) and
// EWS (Low, Normal, High) send. It ignores case and does not trim. Anything
// else, including "", reports false.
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

type MessageOrigin struct {
	from   shared.Option[Mailbox]
	sender shared.Option[Mailbox]
}

func NewMessageOrigin(from, sender shared.Option[Mailbox]) MessageOrigin {
	return MessageOrigin{from: from, sender: sender}
}

func (o MessageOrigin) From() shared.Option[Mailbox] { return o.from }

// Sender returns the mailbox that actually sent the message.
func (o MessageOrigin) Sender() shared.Option[Mailbox] { return o.sender }

func (o MessageOrigin) ClassificationSender() (Mailbox, bool) {
	if from, ok := o.from.Get(); ok {
		return from, true
	}
	return o.sender.Get()
}

func (o MessageOrigin) String() string {
	return fmt.Sprintf("MessageOrigin{from: %v, sender: %v}", o.from, o.sender)
}

func (o MessageOrigin) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, o.String()) }

// MessageMetadata is what a message list shows. It never includes body content.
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

// NewMessageMetadata stores receivedAt in UTC.
func NewMessageMetadata(origin MessageOrigin, receivedAt time.Time, readState ReadState) MessageMetadata {
	return MessageMetadata{origin: origin, receivedAt: receivedAt.UTC(), readState: readState}
}

func (m MessageMetadata) WithSubject(subject shared.Option[string]) MessageMetadata {
	m.subject = subject
	return m
}

func (m MessageMetadata) WithFollowUpFlagStatus(status shared.Option[FollowUpFlagStatus]) MessageMetadata {
	m.followUpFlagStatus = status
	return m
}

func (m MessageMetadata) WithPreview(preview shared.Option[Preview]) MessageMetadata {
	m.preview = preview
	return m
}

func (m MessageMetadata) WithHasAttachments(hasAttachments shared.Option[bool]) MessageMetadata {
	m.hasAttachments = hasAttachments
	return m
}

func (m MessageMetadata) WithIsDraft(isDraft shared.Option[bool]) MessageMetadata {
	m.isDraft = isDraft
	return m
}

func (m MessageMetadata) WithImportance(importance shared.Option[Importance]) MessageMetadata {
	m.importance = importance
	return m
}

func (m MessageMetadata) WithInferenceClassification(classification shared.Option[InferenceClassification]) MessageMetadata {
	m.inferenceClassification = classification
	return m
}

func (m MessageMetadata) Subject() shared.Option[string] { return m.subject }

func (m MessageMetadata) Origin() MessageOrigin { return m.origin }

func (m MessageMetadata) ReceivedAt() time.Time { return m.receivedAt }

func (m MessageMetadata) ReadState() ReadState { return m.readState }

// FollowUpFlagStatus returns none when the cache has no current status.
func (m MessageMetadata) FollowUpFlagStatus() shared.Option[FollowUpFlagStatus] {
	return m.followUpFlagStatus
}

func (m MessageMetadata) Preview() shared.Option[Preview] { return m.preview }

// HasAttachments reports whether the server says the message has a non-inline
// attachment. None means unknown, never false.
func (m MessageMetadata) HasAttachments() shared.Option[bool] { return m.hasAttachments }

// IsDraft reports whether the server says the message is an unsent draft. None
// means unknown, never true, so an unknown message is never offered for editing.
func (m MessageMetadata) IsDraft() shared.Option[bool] { return m.isDraft }

func (m MessageMetadata) Importance() shared.Option[Importance] { return m.importance }

func (m MessageMetadata) InferenceClassification() shared.Option[InferenceClassification] {
	return m.inferenceClassification
}

func (m MessageMetadata) WithCategories(categories shared.Option[[]CategoryName]) MessageMetadata {
	m.categories = copyCategories(categories)
	return m
}

// Categories returns a copy. None means unknown. A message with no categories
// has Some of an empty list.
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

func (m MessageMetadata) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }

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

// MessageMetadataPatch is a sparse set of metadata updates. The zero value
// changes nothing. Setting an optional field to None clears it.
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

func (p *MessageMetadataPatch) SetSubject(subject shared.Option[string]) {
	p.subject = setTo(subject)
}

func (p *MessageMetadataPatch) SetFrom(from shared.Option[Mailbox]) {
	p.from = setTo(from)
}

func (p *MessageMetadataPatch) SetSender(sender shared.Option[Mailbox]) {
	p.sender = setTo(sender)
}

func (p *MessageMetadataPatch) SetReceivedAt(receivedAt time.Time) {
	p.receivedAt = setTo(receivedAt.UTC())
}

func (p *MessageMetadataPatch) SetReadState(readState ReadState) {
	p.readState = setTo(readState)
}

func (p *MessageMetadataPatch) SetFollowUpFlagStatus(status shared.Option[FollowUpFlagStatus]) {
	p.followUpFlagStatus = setTo(status)
}

func (p *MessageMetadataPatch) SetPreview(preview shared.Option[Preview]) {
	p.preview = setTo(preview)
}

func (p *MessageMetadataPatch) SetHasAttachments(hasAttachments shared.Option[bool]) {
	p.hasAttachments = setTo(hasAttachments)
}

func (p *MessageMetadataPatch) SetIsDraft(isDraft shared.Option[bool]) {
	p.isDraft = setTo(isDraft)
}

func (p *MessageMetadataPatch) SetImportance(importance shared.Option[Importance]) {
	p.importance = setTo(importance)
}

func (p *MessageMetadataPatch) SetInferenceClassification(classification shared.Option[InferenceClassification]) {
	p.inferenceClassification = setTo(classification)
}

func (p *MessageMetadataPatch) SetCategories(categories shared.Option[[]CategoryName]) {
	p.categories = setTo(copyCategories(categories))
}

// CompleteMessage builds a new message. It reports false unless the patch sets
// the received instant and read state.
//
// Other unset fields become None, because providers omit them on some messages,
// such as an unsent draft with no from or sender. ApplyPatch differs: on a
// cached message, an unset field keeps its value.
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

func (p MessageMetadataPatch) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, p.String())
}

type Message struct {
	folder   FolderReference
	id       shared.MessageID
	metadata MessageMetadata
}

func NewMessage(folder FolderReference, id shared.MessageID, metadata MessageMetadata) Message {
	return Message{folder: folder, id: id, metadata: metadata}
}

func (m Message) Folder() FolderReference { return m.folder }

func (m Message) ID() shared.MessageID { return m.id }

func (m Message) Metadata() MessageMetadata { return m.metadata }

func (m *Message) ApplyPatch(patch MessageMetadataPatch) {
	m.metadata.ApplyPatch(patch)
}

func (m Message) String() string {
	return fmt.Sprintf("Message{folder: %v, id: %v, metadata: %v}", m.folder, m.id, m.metadata)
}

func (m Message) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, m.String()) }
