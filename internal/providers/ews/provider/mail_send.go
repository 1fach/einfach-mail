package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"mime"
	"strings"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

type mimeComposeParams struct {
	From       string
	To         []string
	Cc         []string
	Bcc        []wire.Mailbox
	Subject    string
	InReplyTo  string
	References string
	// Body is the plain text, or the plain-text companion of HTMLBody.
	Body string
	// HTMLBody is a sanitized HTML fragment, empty when IsHTML is false.
	HTMLBody string
	// IsHTML marks an HTML message, even when its sanitized fragment is empty.
	IsHTML bool
}

// MimeMessageDraft is a plain-text RFC 5322 submission. Bcc is sent through EWS
// BccRecipients and left out of the MIME headers.
type MimeMessageDraft struct {
	To       []string
	Cc       []string
	Bcc      []string
	Subject  string
	Body     string
	SaveCopy bool
}

func (p *Provider) SendMimeMessage(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft MimeMessageDraft,
) error {
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	if len(draft.To) == 0 && len(draft.Cc) == 0 && len(draft.Bcc) == 0 {
		return appmail.ErrSendRejected
	}
	bcc := make([]wire.Mailbox, 0, len(draft.Bcc))
	for _, addr := range draft.Bcc {
		if trimmed := strings.TrimSpace(addr); trimmed != "" {
			bcc = append(bcc, wire.Mailbox{EmailAddress: trimmed, RoutingType: "SMTP"})
		}
	}
	rawMIME := buildComposeMIME(mimeComposeParams{
		From:    session.settings.MailboxAddress(),
		To:      draft.To,
		Cc:      draft.Cc,
		Subject: draft.Subject,
		Body:    draft.Body,
	}, nil)
	op := wire.CreateMimeMessage{
		Disposition: wire.SendOnly,
		MIME:        rawMIME,
		Bcc:         bcc,
	}
	if draft.SaveCopy {
		op.Disposition = wire.SendAndSaveCopy
		op.SavedFolder = wire.Distinguished("sentitems")
	}
	_, err = dispatchCreateMime(ctx, session, op)
	return err
}

// VerifiedSenders implements [appmail.MailProvider]. It is unsupported: EWS
// sends only from the signed-in mailbox, so no request names another From
// address.
func (*Provider) VerifiedSenders(context.Context, domainshared.AccountID) ([]domainmail.Recipient, error) {
	return nil, appshared.ErrUnsupportedOperation
}

func (p *Provider) SendMail(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.Draft,
) error {
	if draft.From().IsSome() {
		return appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	params := mimeComposeParams{
		From:     session.settings.MailboxAddress(),
		To:       []string{draft.Recipient().Value()},
		Subject:  draft.Subject().Value(),
		Body:     draft.OutgoingBody().PlainText(),
		HTMLBody: draft.OutgoingBody().HTML(),
		IsHTML:   draft.OutgoingBody().IsHTML(),
	}
	attachments := draft.Attachments()
	if err := checkOutgoingFiles(attachments); err != nil {
		return err
	}
	rawMIME := buildComposeMIME(params, attachments)
	_, err = dispatchCreateMime(ctx, session, wire.CreateMimeMessage{
		Disposition: wire.SendAndSaveCopy,
		SavedFolder: wire.Distinguished("sentitems"),
		MIME:        rawMIME,
	})
	return err
}

func (p *Provider) ReplyToMessage(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.ReplyDraft,
) error {
	if draft.Source().AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	if draft.From().IsSome() {
		return appshared.ErrUnsupportedOperation
	}
	if err := checkOutgoingFiles(draft.Attachments()); err != nil {
		return err
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	src, err := fetchSourceForCompose(ctx, session, draft.Source().MessageID().Value())
	if err != nil {
		return mapSendPreflightError(err)
	}
	toAddrs := p.replyRecipients(ctx, session, src)
	if len(toAddrs) == 0 {
		return appmail.ErrSendRejected
	}
	rawMIME := buildComposeMIME(mimeComposeParams{
		From:       session.settings.MailboxAddress(),
		To:         toAddrs,
		Subject:    ensureSubjectPrefix(src.Subject, "Re: "),
		InReplyTo:  src.InternetMessageID,
		References: buildReferencesHeader(src.References, src.InternetMessageID),
		Body:       draft.OutgoingBody().PlainText(),
		HTMLBody:   draft.OutgoingBody().HTML(),
		IsHTML:     draft.OutgoingBody().IsHTML(),
	}, draft.Attachments())
	_, err = dispatchCreateMime(ctx, session, wire.CreateMimeMessage{
		Disposition: wire.SendAndSaveCopy,
		SavedFolder: wire.Distinguished("sentitems"),
		MIME:        rawMIME,
	})
	return err
}

// ReadForwardSourceText implements [appmail.MailProvider]. It performs no write.
func (p *Provider) ReadForwardSourceText(
	ctx context.Context,
	accountID domainshared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ForwardSourceText, error) {
	if source.AccountID() != accountID {
		return domainmail.ForwardSourceText{}, appshared.ErrAccountMismatch
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.ForwardSourceText{}, err
	}
	src, err := fetchSourceForCompose(ctx, session, source.MessageID().Value())
	if err != nil {
		return domainmail.ForwardSourceText{}, mapMessageReadError(err)
	}
	body, err := p.fetchMessageBody(ctx, source.Folder(), source.MessageID())
	if err != nil {
		return domainmail.ForwardSourceText{}, err
	}

	headers := domainmail.ForwardHeaders{}
	if from := p.formatSourceOrigin(ctx, session, src); from != "" {
		headers = headers.WithFrom(from)
	}
	if received, ok := src.ReceivedAt(); ok {
		headers = headers.WithDate(received.UTC().Format(time.RFC1123Z))
	}
	if to := p.formatRecipientList(ctx, session, src.ToRecipients); to != "" {
		headers = headers.WithTo(to)
	}
	if cc := p.formatRecipientList(ctx, session, src.CcRecipients); cc != "" {
		headers = headers.WithCc(cc)
	}
	if src.Subject != "" {
		headers = headers.WithSubject(src.Subject)
	}

	plain := body.Content()
	if body.ContentType() == domainmail.BodyTypeHTML {
		plain = htmlToPlainText(plain)
	}
	return domainmail.NewForwardSourceText(headers, domainmail.NewPlainTextBody(plain)), nil
}

// ReadReplyContext implements [appmail.MailProvider]. It performs no write. The
// EWS forward is plain-text MIME, so a source with attachments is reported as
// losing them. A missing or invalid HasAttachments is unknown, and unknown may
// mean attachments, so it fails closed: only a known false hides the notice.
func (p *Provider) ReadReplyContext(
	ctx context.Context,
	accountID domainshared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ReplyContext, error) {
	if source.AccountID() != accountID {
		return domainmail.ReplyContext{}, appshared.ErrAccountMismatch
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.ReplyContext{}, err
	}
	src, err := fetchSourceForCompose(ctx, session, source.MessageID().Value())
	if err != nil {
		return domainmail.ReplyContext{}, mapMessageReadError(err)
	}
	origin := domainshared.None[domainmail.Recipient]()
	for _, sender := range []*wire.Recipient{src.From, src.Sender} {
		if sender == nil {
			continue
		}
		if mailbox, ok := p.resolveWireMailbox(ctx, session, sender.Mailbox); ok {
			if parsed, err := domainmail.ParseRecipient(mailbox.Address()); err == nil {
				origin = domainshared.Some(parsed)
				break
			}
		}
	}
	addressing := domainmail.NewReplyAddressing(
		p.parseAddresses(ctx, session, src.ReplyTo),
		origin,
		p.parseAddresses(ctx, session, src.ToRecipients),
		p.parseAddresses(ctx, session, src.CcRecipients),
	)
	hasAttachments, known := src.HasAttachments.Get()
	return domainmail.NewReplyContext(addressing, hasAttachments || !known), nil
}

func (p *Provider) CreateReplyAllDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.ReplyAllDraft,
) (domainshared.MessageID, error) {
	if draft.Source().AccountID() != accountID {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	if draft.From().IsSome() {
		return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
	}
	if err := checkOutgoingFiles(draft.Attachments()); err != nil {
		return domainshared.MessageID{}, err
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainshared.MessageID{}, err
	}
	src, err := fetchSourceForCompose(ctx, session, draft.Source().MessageID().Value())
	if err != nil {
		return domainshared.MessageID{}, mapSendPreflightError(err)
	}
	rawMIME := buildComposeMIME(mimeComposeParams{
		From:       session.settings.MailboxAddress(),
		To:         recipientAddresses(draft.Recipients().To()),
		Cc:         recipientAddresses(draft.Recipients().Cc()),
		Subject:    ensureSubjectPrefix(src.Subject, "Re: "),
		InReplyTo:  src.InternetMessageID,
		References: buildReferencesHeader(src.References, src.InternetMessageID),
		Body:       draft.OutgoingBody().PlainText(),
		HTMLBody:   draft.OutgoingBody().HTML(),
		IsHTML:     draft.OutgoingBody().IsHTML(),
	}, draft.Attachments())
	return dispatchCreateMime(ctx, session, wire.CreateMimeMessage{
		Disposition: wire.SaveOnly,
		SavedFolder: wire.Distinguished("drafts"),
		MIME:        rawMIME,
	})
}

// SetReplyAllDraftRecipients implements [appmail.MailProvider]. The EWS draft
// is created from MIME that already addresses exactly the shown set, so there
// is nothing to set or confirm and no request is made.
func (p *Provider) SetReplyAllDraftRecipients(
	context.Context,
	domainshared.AccountID,
	domainshared.MessageID,
	domainmail.ReplyAllRecipients,
) error {
	return nil
}

// AttachFilesToDraft implements [appmail.MailProvider]. The EWS reply-all and
// forward drafts are created from MIME that already holds the files, so there
// is nothing to upload and no request is made.
func (p *Provider) AttachFilesToDraft(
	context.Context,
	domainshared.AccountID,
	domainshared.MessageID,
	[]domainmail.OutgoingAttachment,
) error {
	return nil
}

func (p *Provider) CreateForwardDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	submission domainmail.ForwardSubmission,
) (domainshared.MessageID, error) {
	if submission.Source().AccountID() != accountID {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	if submission.From().IsSome() {
		return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
	}
	if err := checkOutgoingFiles(submission.Attachments()); err != nil {
		return domainshared.MessageID{}, err
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainshared.MessageID{}, err
	}
	src, err := fetchSourceForCompose(ctx, session, submission.Source().MessageID().Value())
	if err != nil {
		return domainshared.MessageID{}, mapSendPreflightError(err)
	}
	toAddrs := recipientAddresses(submission.Recipients().List())
	rawMIME := buildComposeMIME(mimeComposeParams{
		From:     session.settings.MailboxAddress(),
		To:       toAddrs,
		Subject:  ensureSubjectPrefix(src.Subject, "Fwd: "),
		Body:     submission.OutgoingBody().PlainText(),
		HTMLBody: submission.OutgoingBody().HTML(),
		IsHTML:   submission.OutgoingBody().IsHTML(),
	}, submission.Attachments())
	return dispatchCreateMime(ctx, session, wire.CreateMimeMessage{
		Disposition: wire.SaveOnly,
		SavedFolder: wire.Distinguished("drafts"),
		MIME:        rawMIME,
	})
}

func (p *Provider) SendDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draftID domainshared.MessageID,
) error {
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	it, err := fetchFreshMessageItem(ctx, session, draftID.Value())
	if err != nil {
		return mapSendPreflightError(err)
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.SendItem{
		IDs:              wire.ItemIDs{it.ItemID},
		SaveItemToFolder: true,
		SavedFolder:      wire.Distinguished("sentitems"),
	})
	if err != nil {
		return mapSendWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.ErrSendOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return mapSendResponseError(msgErr)
	}
	return nil
}

// checkOutgoingFiles refuses files that break the attachment limits before the
// MIME that carries them is built.
func checkOutgoingFiles(files []domainmail.OutgoingAttachment) error {
	if len(files) == 0 {
		return nil
	}
	if err := domainmail.ValidateOutgoingAttachments(files); err != nil {
		return appmail.ErrSendRejected
	}
	return nil
}

func dispatchCreateMime(
	ctx context.Context,
	session *accountSession,
	op wire.CreateMimeMessage,
) (domainshared.MessageID, error) {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return domainshared.MessageID{}, mapSendWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainshared.MessageID{}, appmail.ErrSendOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domainshared.MessageID{}, mapSendResponseError(msgErr)
	}
	if op.Disposition == wire.SaveOnly {
		if len(msg.Items.Items) == 0 || msg.Items.Items[0].ItemID.ID == "" {
			return domainshared.MessageID{}, appmail.ErrSendOutcomeUnknown
		}
		created := msg.Items.Items[0]
		session.rememberItemID(created.ItemID)
		id, err := domainshared.NewMessageID(created.ItemID.ID)
		if err != nil {
			return domainshared.MessageID{}, appmail.ErrSendOutcomeUnknown
		}
		return id, nil
	}
	return domainshared.MessageID{}, nil
}

var composeSourcePaths = wire.Paths{
	wire.FieldURI{FieldURI: "item:ItemClass"},
	wire.FieldURI{FieldURI: "item:Subject"},
	wire.FieldURI{FieldURI: "item:HasAttachments"},
	wire.FieldURI{FieldURI: "item:DateTimeReceived"},
	wire.FieldURI{FieldURI: "item:DateTimeSent"},
	wire.FieldURI{FieldURI: "item:DateTimeCreated"},
	wire.FieldURI{FieldURI: "message:From"},
	wire.FieldURI{FieldURI: "message:Sender"},
	wire.FieldURI{FieldURI: "message:ReplyTo"},
	wire.FieldURI{FieldURI: "message:ToRecipients"},
	wire.FieldURI{FieldURI: "message:CcRecipients"},
	wire.FieldURI{FieldURI: "message:InternetMessageId"},
	wire.FieldURI{FieldURI: "message:References"},
}

func fetchSourceForCompose(ctx context.Context, session *accountSession, id string) (wire.Item, error) {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetItem{
		IDs:   wire.ItemIDs{wire.ItemID{ID: id}},
		Shape: wire.ItemShape{BaseShape: wire.ShapeIDOnly, AdditionalProperties: composeSourcePaths},
	})
	if err != nil {
		return wire.Item{}, err
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return wire.Item{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return wire.Item{}, msgErr
	}
	it, err := msg.Items.Single()
	if err != nil {
		return wire.Item{}, appshared.ErrInvalidResponse
	}
	return it, nil
}

func (p *Provider) replyRecipients(ctx context.Context, session *accountSession, src wire.Item) []string {
	if len(src.ReplyTo) > 0 {
		if addrs := p.extractAddresses(ctx, session, src.ReplyTo); len(addrs) > 0 {
			return addrs
		}
	}
	if src.From != nil {
		if mb, ok := p.resolveWireMailbox(ctx, session, src.From.Mailbox); ok {
			return []string{mb.Address()}
		}
	}
	if src.Sender != nil {
		if mb, ok := p.resolveWireMailbox(ctx, session, src.Sender.Mailbox); ok {
			return []string{mb.Address()}
		}
	}
	return nil
}

func recipientAddresses(list []domainmail.Recipient) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		out = append(out, r.Value())
	}
	return out
}

// parseAddresses resolves wire mailboxes and keeps only addresses that parse:
// they come from an untrusted sender.
func (p *Provider) parseAddresses(ctx context.Context, session *accountSession, list []wire.Mailbox) []domainmail.Recipient {
	var out []domainmail.Recipient
	for _, addr := range p.extractAddresses(ctx, session, list) {
		if parsed, err := domainmail.ParseRecipient(addr); err == nil {
			out = append(out, parsed)
		}
	}
	return out
}

func (p *Provider) extractAddresses(ctx context.Context, session *accountSession, list []wire.Mailbox) []string {
	out := make([]string, 0, len(list))
	for _, wm := range list {
		if mb, ok := p.resolveWireMailbox(ctx, session, wm); ok {
			out = append(out, mb.Address())
		}
	}
	return out
}

func (p *Provider) formatSourceOrigin(ctx context.Context, session *accountSession, src wire.Item) string {
	rec := src.From
	if rec == nil {
		rec = src.Sender
	}
	if rec == nil {
		return ""
	}
	mb, ok := p.resolveWireMailbox(ctx, session, rec.Mailbox)
	if !ok {
		return ""
	}
	if name, hasName := mb.DisplayName().Get(); hasName && name != "" {
		return name + " <" + mb.Address() + ">"
	}
	return mb.Address()
}

func (p *Provider) formatRecipientList(ctx context.Context, session *accountSession, list []wire.Mailbox) string {
	parts := make([]string, 0, len(list))
	for _, wm := range list {
		mb, ok := p.resolveWireMailbox(ctx, session, wm)
		if !ok {
			continue
		}
		if name, hasName := mb.DisplayName().Get(); hasName && name != "" {
			parts = append(parts, name+" <"+mb.Address()+">")
		} else {
			parts = append(parts, mb.Address())
		}
	}
	return strings.Join(parts, ", ")
}

// buildComposeMIME builds the RFC 5322 message CreateItem submits as
// MimeContent.
//
// A plain-text message is one text/plain part, or multipart/mixed with the text
// and each attachment. An HTML message carries both bodies as
// multipart/alternative, plain text first, nested inside multipart/mixed when
// there are attachments. Every text part is UTF-8 in base64.
func buildComposeMIME(params mimeComposeParams, attachments []domainmail.OutgoingAttachment) []byte {
	var b bytes.Buffer
	writeComposeHeaders(&b, params)
	isHTML := params.IsHTML
	switch {
	case len(attachments) == 0 && !isHTML:
		writeTextPartHeaders(&b, "text/plain")
		writeBase64Lines(&b, []byte(params.Body))
	case len(attachments) == 0:
		boundary := newMIMEBoundary("einfachmail-alt-")
		b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
		writeAlternativeParts(&b, boundary, params)
	default:
		prefix := "einfachmail-"
		if isHTML {
			prefix = "einfachmail-mix-"
		}
		boundary := newMIMEBoundary(prefix)
		b.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")
		b.WriteString("--" + boundary + "\r\n")
		if isHTML {
			inner := newMIMEBoundary("einfachmail-alt-")
			b.WriteString("Content-Type: multipart/alternative; boundary=\"" + inner + "\"\r\n\r\n")
			writeAlternativeParts(&b, inner, params)
		} else {
			writeTextPartHeaders(&b, "text/plain")
			writeBase64Lines(&b, []byte(params.Body))
		}
		for _, att := range attachments {
			writeAttachmentPart(&b, boundary, att)
		}
		b.WriteString("--" + boundary + "--\r\n")
	}
	return b.Bytes()
}

func writeComposeHeaders(b *bytes.Buffer, params mimeComposeParams) {
	writeHeader := func(name, value string) {
		clean := sanitizeHeaderValue(value)
		if clean == "" {
			return
		}
		b.WriteString(name)
		b.WriteString(": ")
		b.WriteString(clean)
		b.WriteString("\r\n")
	}
	writeHeader("From", params.From)
	if len(params.To) > 0 {
		writeHeader("To", strings.Join(params.To, ", "))
	}
	if len(params.Cc) > 0 {
		writeHeader("Cc", strings.Join(params.Cc, ", "))
	}
	writeHeader("Subject", encodeSubjectHeader(params.Subject))
	writeHeader("Date", time.Now().UTC().Format(time.RFC1123Z))
	writeHeader("Message-ID", fmt.Sprintf("<%s@%s>", domainshared.NewRandomUUID().String(), domainFromAddress(params.From)))
	writeHeader("In-Reply-To", params.InReplyTo)
	writeHeader("References", params.References)
	b.WriteString("MIME-Version: 1.0\r\n")
}

func newMIMEBoundary(prefix string) string {
	return prefix + strings.ReplaceAll(domainshared.NewRandomUUID().String(), "-", "")
}

func writeTextPartHeaders(b *bytes.Buffer, mediaType string) {
	b.WriteString("Content-Type: " + mediaType + "; charset=utf-8\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
}

// writeAlternativeParts writes the plain part first, so a client that renders
// the last part it understands shows the HTML.
func writeAlternativeParts(b *bytes.Buffer, boundary string, params mimeComposeParams) {
	b.WriteString("--" + boundary + "\r\n")
	writeTextPartHeaders(b, "text/plain")
	writeBase64Lines(b, []byte(params.Body))
	b.WriteString("--" + boundary + "\r\n")
	writeTextPartHeaders(b, "text/html")
	writeBase64Lines(b, []byte(htmlDocument(params.HTMLBody)))
	b.WriteString("--" + boundary + "--\r\n")
}

func htmlDocument(fragment string) string {
	return `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>` + fragment + `</body></html>`
}

func writeAttachmentPart(b *bytes.Buffer, boundary string, att domainmail.OutgoingAttachment) {
	cleanName := domainmail.SanitizeAttachmentName(att.Name())
	cleanCT := domainmail.SanitizeAttachmentContentType(att.ContentType())
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": cleanName})
	if disposition == "" {
		disposition = `attachment; filename="attachment"`
	}
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: " + cleanCT + "\r\n")
	b.WriteString("Content-Disposition: " + sanitizeHeaderValue(disposition) + "\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("\r\n")
	writeBase64Lines(b, att.Bytes())
}

func writeBase64Lines(b *bytes.Buffer, raw []byte) {
	encoded := base64.StdEncoding.EncodeToString(raw)
	for i := 0; i < len(encoded); i += 76 {
		end := min(i+76, len(encoded))
		b.WriteString(encoded[i:end])
		b.WriteString("\r\n")
	}
}

func sanitizeHeaderValue(v string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, v))
}

func encodeSubjectHeader(subject string) string {
	clean := sanitizeHeaderValue(subject)
	for i := range len(clean) {
		if clean[i] >= 0x80 {
			return mime.QEncoding.Encode("utf-8", clean)
		}
	}
	return clean
}

func domainFromAddress(addr string) string {
	_, domain, ok := strings.Cut(strings.TrimSpace(addr), "@")
	if !ok || domain == "" {
		return "localhost"
	}
	return domain
}

func ensureSubjectPrefix(subject, prefix string) string {
	trimmed := strings.TrimSpace(subject)
	if trimmed == "" {
		return strings.TrimSpace(prefix)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "re:") && strings.HasPrefix(strings.ToLower(prefix), "re:") {
		return trimmed
	}
	if (strings.HasPrefix(lower, "fwd:") || strings.HasPrefix(lower, "fw:")) &&
		strings.HasPrefix(strings.ToLower(prefix), "fwd:") {
		return trimmed
	}
	return prefix + trimmed
}

func buildReferencesHeader(existing, msgID string) string {
	existing = sanitizeHeaderValue(existing)
	msgID = sanitizeHeaderValue(msgID)
	switch {
	case existing == "":
		return msgID
	case msgID == "":
		return existing
	case strings.Contains(existing, msgID):
		return existing
	default:
		return existing + " " + msgID
	}
}

// htmlToPlainText extracts readable text from untrusted HTML without an external
// HTML parser.
func htmlToPlainText(raw string) string {
	var out strings.Builder
	var inTag, skipContent bool
	var tagBuf strings.Builder

	for _, r := range raw {
		switch {
		case r == '<':
			inTag = true
			tagBuf.Reset()
		case r == '>' && inTag:
			inTag = false
			tag := strings.ToLower(strings.TrimSpace(tagBuf.String()))
			name := strings.Fields(strings.TrimPrefix(tag, "/"))
			if len(name) > 0 {
				tagName := strings.TrimSuffix(name[0], "/")
				isEnd := strings.HasPrefix(tag, "/")
				if tagName == "script" || tagName == "style" {
					skipContent = !isEnd
				} else if isBlockBreakTag(tagName) {
					out.WriteByte('\n')
				}
			}
		case inTag:
			tagBuf.WriteRune(r)
		case !skipContent:
			out.WriteRune(r)
		}
	}
	return strings.TrimSpace(html.UnescapeString(out.String()))
}

func isBlockBreakTag(tag string) bool {
	switch tag {
	case "br", "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "h5", "h6", "blockquote", "pre":
		return true
	default:
		return false
	}
}

// sendBlockCodes are the EWS response codes that mean the server blocks this account from
// sending. Both are in the Exchange Web Services response code reference.
var sendBlockCodes = []string{
	"ErrorAccountDisabled",
	"ErrorSubmissionQuotaExceeded",
}

// sendPermissionCodes are the EWS response codes that mean the account may not send.
// ErrorAccessDenied and ErrorSendAsDenied are in the Exchange Web Services response code
// reference. ErrorInsufficientPrivilege is not, and is kept from before.
var sendPermissionCodes = []string{
	"ErrorAccessDenied",
	"ErrorSendAsDenied",
	"ErrorInsufficientPrivilege",
}

// mailboxFullCode is in the Exchange Web Services response code reference as the mailbox
// quota being exceeded.
const mailboxFullCode = "ErrorQuotaExceeded"

// sendRefusalByCode returns the refusal a known response code means, or nil. An HTTP 403 has
// no code and a code outside the lists is not known, so neither is a permission problem.
func sendRefusalByCode(err error) error {
	switch {
	case wire.HasCode(err, sendBlockCodes...):
		return fmt.Errorf("%w: %w", appmail.ErrSendBlocked, err)
	case wire.HasCode(err, mailboxFullCode):
		return fmt.Errorf("%w: %w", appmail.ErrMailboxFull, err)
	case wire.HasCode(err, sendPermissionCodes...):
		return fmt.Errorf("%w: %w", appmail.ErrSendPermissionRequired, err)
	default:
		return nil
	}
}

func mapSendPreflightError(err error) error {
	if wire.HasCode(err, wire.CodeItemNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrSendRejected, err)
	}
	if refusal := sendRefusalByCode(err); refusal != nil {
		return refusal
	}
	mapped := mapCommonError(err)
	if errors.Is(mapped, appshared.ErrAccessDenied) {
		// The composer reads ErrAccessDenied as a missing permission, so it is left out.
		return fmt.Errorf("%w: %w", appmail.ErrSendRefused, err)
	}
	return mapped
}

func mapSendWriteError(err error) error {
	if isUncertainEWSWriteError(err) {
		return fmt.Errorf("%w: %w", appmail.ErrSendOutcomeUnknown, err)
	}
	return mapSendPreflightError(err)
}

func mapSendResponseError(err error) error {
	if refusal := sendRefusalByCode(err); refusal != nil {
		return refusal
	}
	if wire.HasCode(err, "ErrorMessageSizeExceeded") {
		return fmt.Errorf("%w: %w", appmail.ErrAttachmentTooLarge, fmt.Errorf("%w: %w", appmail.ErrSendRejected, err))
	}
	// A response-level timeout or server fault after dispatch leaves the outcome unknown: the
	// server may still have submitted the message, so it must never clear the pending marker.
	if wire.HasCode(err, wire.CodeTimeoutExpired, wire.CodeInternalServerError) {
		return fmt.Errorf("%w: %w", appmail.ErrSendOutcomeUnknown, err)
	}
	if wire.HasCode(err, "ErrorInvalidRecipients", "ErrorNonExistentMailbox", wire.CodeItemNotFound, "ErrorInvalidOperation") {
		return fmt.Errorf("%w: %w", appmail.ErrSendRejected, err)
	}
	return refusedSend(err)
}

// refusedSend is ErrSendRefused for a response code that is not known. It carries the common
// mapping of the error, except appshared.ErrAccessDenied, which the composer reads as a
// missing permission.
func refusedSend(err error) error {
	if mapped := mapCommonError(err); !errors.Is(mapped, appshared.ErrAccessDenied) {
		return fmt.Errorf("%w: %w", appmail.ErrSendRefused, mapped)
	}
	return fmt.Errorf("%w: %w", appmail.ErrSendRefused, err)
}
