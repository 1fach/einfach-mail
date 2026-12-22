package mail

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"

	"einfach-mail/internal/domain/shared"
)

const forwardedMessageSeparator = "\n\n---------- Forwarded message ----------\n"

// ReplySource is the account-scoped cached message that a reply, reply-all, or
// forward is based on.
type ReplySource struct {
	folder    FolderReference
	messageID shared.MessageID
}

// NewReplySource creates a source reference from its cached folder and message IDs.
func NewReplySource(folder FolderReference, messageID shared.MessageID) ReplySource {
	return ReplySource{folder: folder, messageID: messageID}
}

// AccountID returns the account that owns the source message.
func (s ReplySource) AccountID() shared.AccountID { return s.folder.accountID }

// Folder returns the cached folder containing the source message.
func (s ReplySource) Folder() FolderReference { return s.folder }

// MessageID returns the provider-issued ID of the source message.
func (s ReplySource) MessageID() shared.MessageID { return s.messageID }

func (ReplySource) String() string { return "ReplySource(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (s ReplySource) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }

// Draft is an in-memory message ready for explicit submission. Its body is plain
// text unless the draft is given an HTML body.
type Draft struct {
	recipient   Recipient
	subject     Subject
	body        OutgoingBody
	from        shared.Option[Recipient]
	attachments []OutgoingAttachment
}

// NewDraft creates a message draft with a validated recipient and subject.
func NewDraft(recipient Recipient, subject Subject, body string) Draft {
	return Draft{recipient: recipient, subject: subject, body: NewPlainOutgoingBody(body)}
}

// Recipient returns the recipient address.
func (d Draft) Recipient() Recipient { return d.recipient }

// Subject returns the subject.
func (d Draft) Subject() Subject { return d.subject }

// Body returns the plain-text message body, or the plain-text companion of an
// HTML body.
func (d Draft) Body() string { return d.body.plain }

// WithOutgoingBody returns a copy that sends body in place of its plain text.
func (d Draft) WithOutgoingBody(body OutgoingBody) Draft {
	d.body = body
	return d
}

// OutgoingBody returns the body the provider sends.
func (d Draft) OutgoingBody() OutgoingBody { return d.body }

// WithFrom returns a copy that is sent from one of the account's own
// addresses instead of its primary address. The application checks the address
// against the account's verified senders before dispatch.
func (d Draft) WithFrom(from Recipient) Draft {
	d.from = shared.Some(from)
	return d
}

// From returns the chosen sender, or none for the account's primary address.
func (d Draft) From() shared.Option[Recipient] { return d.from }

// WithAttachments returns a copy carrying validated outgoing file attachments.
func (d Draft) WithAttachments(list []OutgoingAttachment) (Draft, error) {
	if err := ValidateOutgoingAttachments(list); err != nil {
		return Draft{}, err
	}
	if len(list) == 0 {
		d.attachments = nil
		return d, nil
	}
	cloned := make([]OutgoingAttachment, len(list))
	for i, att := range list {
		cloned[i] = OutgoingAttachment{
			name:        att.name,
			contentType: att.contentType,
			data:        att.Bytes(),
		}
	}
	d.attachments = cloned
	return d, nil
}

// Attachments returns a defensive copy of the draft's outgoing attachments.
func (d Draft) Attachments() []OutgoingAttachment {
	if len(d.attachments) == 0 {
		return nil
	}
	return slices.Clone(d.attachments)
}

// PendingSend creates the body-free operation marker saved before submission.
func (d Draft) PendingSend(accountID shared.AccountID, attempt SendAttempt) PendingSend {
	return NewPendingNewMessage(accountID, attempt, d.recipient, d.subject)
}

func (Draft) String() string {
	return "Draft{recipient: " + shared.Redacted + ", subject: " + shared.Redacted +
		", body: " + shared.Redacted + "}"
}

// GoString prints the redacted form for %#v.
func (d Draft) GoString() string { return d.String() }

// Format prints the redacted form for every verb.
func (d Draft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// ReplyDraft is an in-memory plain-text reply to a cached message.
type ReplyDraft struct {
	source ReplySource
	body   OutgoingBody
	from   shared.Option[Recipient]
}

// NewReplyDraft creates a reply draft with its source message and plain-text body.
func NewReplyDraft(source ReplySource, body string) ReplyDraft {
	return ReplyDraft{source: source, body: NewPlainOutgoingBody(body)}
}

// Source returns the source whose reply recipients the provider uses.
func (d ReplyDraft) Source() ReplySource { return d.source }

// Body returns the plain-text reply body, or the plain-text companion of an
// HTML body.
func (d ReplyDraft) Body() string { return d.body.plain }

// WithOutgoingBody returns a copy that sends body in place of its plain text.
func (d ReplyDraft) WithOutgoingBody(body OutgoingBody) ReplyDraft {
	d.body = body
	return d
}

// OutgoingBody returns the body the provider sends.
func (d ReplyDraft) OutgoingBody() OutgoingBody { return d.body }

// WithFrom returns a copy that is sent from one of the account's own
// addresses instead of its primary address. The application checks the address
// against the account's verified senders before dispatch.
func (d ReplyDraft) WithFrom(from Recipient) ReplyDraft {
	d.from = shared.Some(from)
	return d
}

// From returns the chosen sender, or none for the account's primary address.
func (d ReplyDraft) From() shared.Option[Recipient] { return d.from }

// PendingSend creates the body-free operation marker saved before submission.
func (d ReplyDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingReply(d.source, attempt, sourceSubject)
}

func (ReplyDraft) String() string {
	return "ReplyDraft{source: " + shared.Redacted + ", body: " + shared.Redacted + "}"
}

// Format prints the redacted form for every verb.
func (d ReplyDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// ReplyAllDraft is an in-memory plain-text reply-all to a cached message.
type ReplyAllDraft struct {
	source     ReplySource
	recipients ReplyAllRecipients
	body       OutgoingBody
	from       shared.Option[Recipient]
}

// NewReplyAllDraft creates a reply-all draft with its source message, the
// recipients the user was shown, and a plain-text body.
func NewReplyAllDraft(source ReplySource, recipients ReplyAllRecipients, body PlainTextBody) ReplyAllDraft {
	return ReplyAllDraft{source: source, recipients: recipients, body: NewPlainOutgoingBody(body.text)}
}

// Source returns the source message being replied to.
func (d ReplyAllDraft) Source() ReplySource { return d.source }

// Recipients returns the exact recipient set the draft is sent to.
func (d ReplyAllDraft) Recipients() ReplyAllRecipients { return d.recipients }

// Body returns the plain-text reply body, or the plain-text companion of an
// HTML body.
func (d ReplyAllDraft) Body() PlainTextBody { return NewPlainTextBody(d.body.plain) }

// WithOutgoingBody returns a copy that sends body in place of its plain text.
func (d ReplyAllDraft) WithOutgoingBody(body OutgoingBody) ReplyAllDraft {
	d.body = body
	return d
}

// OutgoingBody returns the body the provider sends.
func (d ReplyAllDraft) OutgoingBody() OutgoingBody { return d.body }

// WithFrom returns a copy that is sent from one of the account's own
// addresses instead of its primary address. The application checks the address
// against the account's verified senders before dispatch.
func (d ReplyAllDraft) WithFrom(from Recipient) ReplyAllDraft {
	d.from = shared.Some(from)
	return d
}

// From returns the chosen sender, or none for the account's primary address.
func (d ReplyAllDraft) From() shared.Option[Recipient] { return d.from }

// PendingSend creates body-free metadata for the reply-all operation.
func (d ReplyAllDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingReplyAll(d.source, attempt, sourceSubject)
}

func (ReplyAllDraft) String() string {
	return "ReplyAllDraft{source: " + shared.Redacted + ", recipients: " + shared.Redacted + ", body: " + shared.Redacted + "}"
}

// Format prints the redacted form for every verb.
func (d ReplyAllDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// ForwardDraft is an in-memory plain-text forward of a cached message.
type ForwardDraft struct {
	source     ReplySource
	recipients Recipients
	note       OutgoingBody
	from       shared.Option[Recipient]
}

// NewForwardDraft creates a forward draft with a cached source, validated
// recipients, and a plain-text note.
func NewForwardDraft(source ReplySource, recipients Recipients, note PlainTextBody) ForwardDraft {
	return ForwardDraft{source: source, recipients: recipients, note: NewPlainOutgoingBody(note.text)}
}

// Source returns the source message to forward.
func (d ForwardDraft) Source() ReplySource { return d.source }

// Recipients returns the non-empty validated recipient list.
func (d ForwardDraft) Recipients() Recipients { return d.recipients }

// Note returns the user's plain-text note, or the plain-text companion of an
// HTML note.
func (d ForwardDraft) Note() PlainTextBody { return NewPlainTextBody(d.note.plain) }

// WithOutgoingBody returns a copy whose note is body.
func (d ForwardDraft) WithOutgoingBody(body OutgoingBody) ForwardDraft {
	d.note = body
	return d
}

// OutgoingBody returns the user's note, which Compose prepends to the source.
func (d ForwardDraft) OutgoingBody() OutgoingBody { return d.note }

// WithFrom returns a copy that is sent from one of the account's own
// addresses instead of its primary address. The application checks the address
// against the account's verified senders before dispatch.
func (d ForwardDraft) WithFrom(from Recipient) ForwardDraft {
	d.from = shared.Some(from)
	return d
}

// From returns the chosen sender, or none for the account's primary address.
func (d ForwardDraft) From() shared.Option[Recipient] { return d.from }

// PendingSend creates body-free metadata for the forward operation.
func (d ForwardDraft) PendingSend(attempt SendAttempt, sourceSubject shared.Option[string]) PendingSend {
	return NewPendingForward(d.source, d.recipients, attempt, sourceSubject)
}

// Compose joins the user's note and a verified source snapshot into the
// transient forward request.
//
// An HTML note composes both parts of the body: the plain-text companion, and
// an HTML fragment that appends the source as escaped text, so source text can
// never inject markup. The application sanitizes and bounds the result.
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
		source:     d.source,
		recipients: d.recipients,
		body:       composed,
		from:       d.from,
	}
}

func (ForwardDraft) String() string {
	return "ForwardDraft{source: " + shared.Redacted + ", recipients: " + shared.Redacted +
		", note: " + shared.Redacted + "}"
}

// Format prints the redacted form for every verb.
func (d ForwardDraft) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, d.String()) }

// ForwardHeaders holds sanitized single-line headers for a plain-text forward.
//
// Each With method flattens control characters and whitespace runs into single
// spaces so a source header cannot inject extra lines. A value that is empty
// after flattening is omitted. The zero value has no headers.
type ForwardHeaders struct {
	from, date, to, cc, subject string
}

// WithFrom returns a copy with the source's From value.
func (h ForwardHeaders) WithFrom(value string) ForwardHeaders {
	h.from = sanitizeForwardHeader(value)
	return h
}

// WithDate returns a copy with the source's Date value.
func (h ForwardHeaders) WithDate(value string) ForwardHeaders {
	h.date = sanitizeForwardHeader(value)
	return h
}

// WithTo returns a copy with the source's To value.
func (h ForwardHeaders) WithTo(value string) ForwardHeaders {
	h.to = sanitizeForwardHeader(value)
	return h
}

// WithCc returns a copy with the source's Cc value.
func (h ForwardHeaders) WithCc(value string) ForwardHeaders {
	h.cc = sanitizeForwardHeader(value)
	return h
}

// WithSubject returns a copy with the source's Subject value.
func (h ForwardHeaders) WithSubject(value string) ForwardHeaders {
	h.subject = sanitizeForwardHeader(value)
	return h
}

// lines returns each non-empty header as "Name: value".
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

// Format prints the redacted form for every verb.
func (h ForwardHeaders) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, h.String()) }

func sanitizeForwardHeader(value string) string {
	flattened := strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
	return strings.Join(strings.Fields(flattened), " ")
}

// ForwardSourceText is a verified plain-text source snapshot and the safe
// header fields used for forwarding.
type ForwardSourceText struct {
	headers ForwardHeaders
	body    PlainTextBody
}

// NewForwardSourceText creates a source snapshot from sanitized headers and a plain-text body.
func NewForwardSourceText(headers ForwardHeaders, body PlainTextBody) ForwardSourceText {
	return ForwardSourceText{headers: headers, body: body}
}

// Headers returns the sanitized source headers.
func (t ForwardSourceText) Headers() ForwardHeaders { return t.headers }

// Body returns the plain-text source body.
func (t ForwardSourceText) Body() PlainTextBody { return t.body }

func (ForwardSourceText) String() string { return "ForwardSourceText(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (t ForwardSourceText) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, t.String()) }

// ForwardSubmission is the transient plain-text forward request passed from
// the application to a provider. Only ForwardDraft.Compose creates one.
type ForwardSubmission struct {
	source     ReplySource
	recipients Recipients
	body       OutgoingBody
	from       shared.Option[Recipient]
}

// Source returns the cached source identity that the provider must use.
func (s ForwardSubmission) Source() ReplySource { return s.source }

// Recipients returns the validated forward recipients.
func (s ForwardSubmission) Recipients() Recipients { return s.recipients }

// Body returns the fully composed plain-text body, or the plain-text companion
// of an HTML body.
func (s ForwardSubmission) Body() PlainTextBody { return NewPlainTextBody(s.body.plain) }

// WithOutgoingBody returns a copy that sends body, as when the application
// replaces a composed HTML body with its sanitized form.
func (s ForwardSubmission) WithOutgoingBody(body OutgoingBody) ForwardSubmission {
	s.body = body
	return s
}

// OutgoingBody returns the composed body the provider sends.
func (s ForwardSubmission) OutgoingBody() OutgoingBody { return s.body }

// From returns the chosen sender, or none for the account's primary address.
func (s ForwardSubmission) From() shared.Option[Recipient] { return s.from }

func (ForwardSubmission) String() string { return "ForwardSubmission(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (s ForwardSubmission) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, s.String()) }
