package mail

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const forwardedMessageSeparator = "\n\n---------- Forwarded message ----------\n"

type ReplySource struct {
	folder    FolderReference
	messageID shared.MessageID
}

func NewReplySource(folder FolderReference, messageID shared.MessageID) ReplySource {
	return ReplySource{folder: folder, messageID: messageID}
}

func (s ReplySource) AccountID() shared.AccountID { return s.folder.accountID }

func (s ReplySource) Folder() FolderReference { return s.folder }

func (s ReplySource) MessageID() shared.MessageID { return s.messageID }

func (ReplySource) String() string { return "ReplySource(" + shared.Redacted + ")" }

func (s ReplySource) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }

// Draft is a new message to send. Its body is plain text unless it is given an
// HTML body.
type Draft struct {
	recipient   Recipient
	subject     Subject
	body        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

func NewDraft(recipient Recipient, subject Subject, body string) Draft {
	return Draft{recipient: recipient, subject: subject, body: NewPlainOutgoingBody(body)}
}

func (d Draft) Recipient() Recipient { return d.recipient }

func (d Draft) Subject() Subject { return d.subject }

// Body returns the plain text, which for an HTML body is its companion.
func (d Draft) Body() string { return d.body.plain }

func (d Draft) WithOutgoingBody(body OutgoingBody) Draft {
	d.body = body
	return d
}

func (d Draft) OutgoingBody() OutgoingBody { return d.body }

// WithFrom returns a copy sent from one of the account's own addresses. For
// every draft kind, the application checks the address against the verified
// senders before dispatch.
func (d Draft) WithFrom(from Recipient) Draft {
	d.from = shared.Some(from)
	return d
}

func (d Draft) From() shared.Option[Recipient] { return d.from }

func (d Draft) WithAttachments(list []OutgoingAttachment) (Draft, error) {
	copied, err := copyOutgoingAttachments(list)
	if err != nil {
		return Draft{}, err
	}
	d.attachments = copied
	return d, nil
}

func (d Draft) Attachments() []OutgoingAttachment { return slices.Clone(d.attachments) }

// copyOutgoingAttachments validates list against the outgoing bounds and returns
// a deep copy, so a caller cannot change the bytes of a message after the check.
// An empty list is nil.
func copyOutgoingAttachments(list []OutgoingAttachment) ([]OutgoingAttachment, error) {
	if err := ValidateOutgoingAttachments(list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	cloned := make([]OutgoingAttachment, len(list))
	for i, att := range list {
		cloned[i] = OutgoingAttachment{
			name:        att.name,
			contentType: att.contentType,
			data:        att.Bytes(),
		}
	}
	return cloned, nil
}

// PendingSend returns the marker to save before submission. No draft kind's
// marker holds the body.
func (d Draft) PendingSend(accountID shared.AccountID, attempt SendAttempt) PendingSend {
	return NewPendingNewMessage(accountID, attempt, d.recipient, d.subject)
}

func (Draft) String() string {
	return "Draft{recipient: " + shared.Redacted + ", subject: " + shared.Redacted +
		", body: " + shared.Redacted + "}"
}

func (d Draft) GoString() string { return d.String() }

func (d Draft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

type ReplyDraft struct {
	source      ReplySource
	body        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

func NewReplyDraft(source ReplySource, body string) ReplyDraft {
	return ReplyDraft{source: source, body: NewPlainOutgoingBody(body)}
}

// Source returns the source whose reply recipients the provider uses.
func (d ReplyDraft) Source() ReplySource { return d.source }

func (d ReplyDraft) Body() string { return d.body.plain }

func (d ReplyDraft) WithOutgoingBody(body OutgoingBody) ReplyDraft {
	d.body = body
	return d
}

func (d ReplyDraft) OutgoingBody() OutgoingBody { return d.body }

func (d ReplyDraft) WithFrom(from Recipient) ReplyDraft {
	d.from = shared.Some(from)
	return d
}

func (d ReplyDraft) From() shared.Option[Recipient] { return d.from }

// WithAttachments returns a copy that carries list, which must fit the outgoing
// bounds. The files are the user's own, added to the reply.
func (d ReplyDraft) WithAttachments(list []OutgoingAttachment) (ReplyDraft, error) {
	copied, err := copyOutgoingAttachments(list)
	if err != nil {
		return ReplyDraft{}, err
	}
	d.attachments = copied
	return d, nil
}

func (d ReplyDraft) Attachments() []OutgoingAttachment { return slices.Clone(d.attachments) }

func (d ReplyDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingReply(d.source, attempt, sourceSubject)
}

func (ReplyDraft) String() string {
	return "ReplyDraft{source: " + shared.Redacted + ", body: " + shared.Redacted + "}"
}

func (d ReplyDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

type ReplyAllDraft struct {
	source      ReplySource
	recipients  ReplyAllRecipients
	body        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

func NewReplyAllDraft(source ReplySource, recipients ReplyAllRecipients, body PlainTextBody) ReplyAllDraft {
	return ReplyAllDraft{source: source, recipients: recipients, body: NewPlainOutgoingBody(body.text)}
}

func (d ReplyAllDraft) Source() ReplySource { return d.source }

// Recipients returns the exact set the user was shown and the draft is sent to.
func (d ReplyAllDraft) Recipients() ReplyAllRecipients { return d.recipients }

func (d ReplyAllDraft) Body() PlainTextBody { return NewPlainTextBody(d.body.plain) }

func (d ReplyAllDraft) WithOutgoingBody(body OutgoingBody) ReplyAllDraft {
	d.body = body
	return d
}

func (d ReplyAllDraft) OutgoingBody() OutgoingBody { return d.body }

func (d ReplyAllDraft) WithFrom(from Recipient) ReplyAllDraft {
	d.from = shared.Some(from)
	return d
}

func (d ReplyAllDraft) From() shared.Option[Recipient] { return d.from }

// WithAttachments returns a copy that carries list, which must fit the outgoing
// bounds. The files are the user's own, added to the reply.
func (d ReplyAllDraft) WithAttachments(list []OutgoingAttachment) (ReplyAllDraft, error) {
	copied, err := copyOutgoingAttachments(list)
	if err != nil {
		return ReplyAllDraft{}, err
	}
	d.attachments = copied
	return d, nil
}

func (d ReplyAllDraft) Attachments() []OutgoingAttachment { return slices.Clone(d.attachments) }

func (d ReplyAllDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingReplyAll(d.source, attempt, sourceSubject)
}

func (ReplyAllDraft) String() string {
	return "ReplyAllDraft{source: " + shared.Redacted + ", recipients: " + shared.Redacted + ", body: " + shared.Redacted + "}"
}

func (d ReplyAllDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

type ForwardDraft struct {
	source      ReplySource
	recipients  Recipients
	note        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

func NewForwardDraft(source ReplySource, recipients Recipients, note PlainTextBody) ForwardDraft {
	return ForwardDraft{source: source, recipients: recipients, note: NewPlainOutgoingBody(note.text)}
}

func (d ForwardDraft) Source() ReplySource { return d.source }

func (d ForwardDraft) Recipients() Recipients { return d.recipients }

func (d ForwardDraft) Note() PlainTextBody { return NewPlainTextBody(d.note.plain) }

func (d ForwardDraft) WithOutgoingBody(body OutgoingBody) ForwardDraft {
	d.note = body
	return d
}

// OutgoingBody returns the user's note, which Compose prepends to the source.
func (d ForwardDraft) OutgoingBody() OutgoingBody { return d.note }

func (d ForwardDraft) WithFrom(from Recipient) ForwardDraft {
	d.from = shared.Some(from)
	return d
}

func (d ForwardDraft) From() shared.Option[Recipient] { return d.from }

// WithAttachments returns a copy that carries list, which must fit the outgoing
// bounds. The files are the user's own. The attachments of the forwarded message
// are the provider's to keep, and they count against no bound here.
func (d ForwardDraft) WithAttachments(list []OutgoingAttachment) (ForwardDraft, error) {
	copied, err := copyOutgoingAttachments(list)
	if err != nil {
		return ForwardDraft{}, err
	}
	d.attachments = copied
	return d, nil
}

func (d ForwardDraft) Attachments() []OutgoingAttachment { return slices.Clone(d.attachments) }

func (d ForwardDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingForward(d.source, d.recipients, attempt, sourceSubject)
}

// Compose joins the user's note and a verified source snapshot.
//
// For an HTML note it composes the plain-text companion and an HTML fragment
// that appends the source as escaped text, so source text cannot inject markup.
// The application sanitizes and bounds the result.
func (d ForwardDraft) Compose(sourceText ForwardSourceText) ForwardSubmission {
	var plain strings.Builder
	plain.WriteString(d.note.plain)
	plain.WriteString(forwardedMessageSeparator)
	sourceText.headers.appendTo(&plain)
	plain.WriteByte('\n')
	plain.WriteString(sourceText.body.text)
	composed := NewPlainOutgoingBody(plain.String())
	if d.note.IsHTML() {
		var markup strings.Builder
		markup.WriteString(d.note.html)
		markup.WriteString("<hr><p><b>---------- Forwarded message ----------</b>")
		for _, line := range sourceText.headers.lines() {
			markup.WriteString("<br>")
			markup.WriteString(html.EscapeString(line))
		}
		markup.WriteString("</p><pre>")
		markup.WriteString(html.EscapeString(sourceText.body.text))
		markup.WriteString("</pre>")
		composed = OutgoingBody{format: BodyFormatHTML, plain: plain.String(), html: markup.String()}
	}
	return ForwardSubmission{
		source:      d.source,
		recipients:  d.recipients,
		body:        composed,
		from:        d.from,
		attachments: slices.Clone(d.attachments),
	}
}

func (ForwardDraft) String() string {
	return "ForwardDraft{source: " + shared.Redacted + ", recipients: " + shared.Redacted +
		", note: " + shared.Redacted + "}"
}

func (d ForwardDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// ForwardHeaders holds the source headers of a forward or a reply quote. Each
// With method flattens control and bidirectional characters and whitespace runs
// to single spaces, so a source header can neither inject lines nor reorder the
// lines after it. A value that ends up empty is omitted.
type ForwardHeaders struct {
	from, date, to, cc, subject string
}

func (h ForwardHeaders) WithFrom(value string) ForwardHeaders {
	h.from = sanitizeForwardHeader(value)
	return h
}

func (h ForwardHeaders) WithDate(value string) ForwardHeaders {
	h.date = sanitizeForwardHeader(value)
	return h
}

func (h ForwardHeaders) WithTo(value string) ForwardHeaders {
	h.to = sanitizeForwardHeader(value)
	return h
}

func (h ForwardHeaders) WithCc(value string) ForwardHeaders {
	h.cc = sanitizeForwardHeader(value)
	return h
}

func (h ForwardHeaders) WithSubject(value string) ForwardHeaders {
	h.subject = sanitizeForwardHeader(value)
	return h
}

func (h ForwardHeaders) lines() []string {
	var lines []string
	for _, header := range [...]struct{ name, value string }{
		{"From", h.from},
		{"Date", h.date},
		{"To", h.to},
		{"Cc", h.cc},
		{"Subject", h.subject},
	} {
		if header.value != "" {
			lines = append(lines, header.name+": "+header.value)
		}
	}
	return lines
}

func (h ForwardHeaders) appendTo(body *strings.Builder) {
	for _, line := range h.lines() {
		body.WriteString(line + "\n")
	}
}

func (ForwardHeaders) String() string { return "ForwardHeaders(" + shared.Redacted + ")" }

func (h ForwardHeaders) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, h.String()) }

func sanitizeForwardHeader(value string) string {
	flattened := strings.Map(func(character rune) rune {
		if character == utf8.RuneError || isForbiddenTextRune(character) {
			return ' '
		}
		return character
	}, value)
	return strings.Join(strings.Fields(flattened), " ")
}

// ForwardSourceText is a verified snapshot of the source message.
type ForwardSourceText struct {
	headers ForwardHeaders
	body    PlainTextBody
}

func NewForwardSourceText(headers ForwardHeaders, body PlainTextBody) ForwardSourceText {
	return ForwardSourceText{headers: headers, body: body}
}

func (t ForwardSourceText) Headers() ForwardHeaders { return t.headers }

func (t ForwardSourceText) Body() PlainTextBody { return t.body }

func (ForwardSourceText) String() string { return "ForwardSourceText(" + shared.Redacted + ")" }

func (t ForwardSourceText) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// ForwardSubmission is the transient forward request passed from
// the application to a provider. Only ForwardDraft.Compose creates one.
type ForwardSubmission struct {
	source      ReplySource
	recipients  Recipients
	body        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

func (s ForwardSubmission) Source() ReplySource { return s.source }

func (s ForwardSubmission) Recipients() Recipients { return s.recipients }

func (s ForwardSubmission) Body() PlainTextBody { return NewPlainTextBody(s.body.plain) }

// WithOutgoingBody lets the application replace a composed HTML body with its
// sanitized form.
func (s ForwardSubmission) WithOutgoingBody(body OutgoingBody) ForwardSubmission {
	s.body = body
	return s
}

func (s ForwardSubmission) OutgoingBody() OutgoingBody { return s.body }

func (s ForwardSubmission) From() shared.Option[Recipient] { return s.from }

// Attachments are the user's own files. The forwarded message's attachments are
// not listed here.
func (s ForwardSubmission) Attachments() []OutgoingAttachment { return slices.Clone(s.attachments) }

func (ForwardSubmission) String() string { return "ForwardSubmission(" + shared.Redacted + ")" }

func (s ForwardSubmission) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
