package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

// LoadServerDraft implements [appmail.MailProvider]. It reads the draft with BodyType "Best"
// and refuses, with appmail.ErrDraftNotEditable, a draft whose server copy a save would damage.
// An HTML body passes as the server sent it, for the application to check.
func (p *Provider) LoadServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	messageID domainshared.MessageID,
) (domainmail.VersionedServerDraft, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	read, err := readDraft(ctx, session, accountID, messageID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, mapDraftReadError(err)
	}
	return read.draft, nil
}

// CreateServerDraft implements [appmail.MailProvider]. One CreateItem saves the draft to
// Drafts, tagged with operationID. Its MIME carries the files in additions, so the draft and
// its files are one write. It is never retried. With files, one GetItem after the write
// gives the files the server holds, and a failed read is a *appmail.PartialDraftSaveError
// that names the draft.
func (p *Provider) CreateServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.DraftOperationID,
	content domainmail.DraftContent,
	additions []domainmail.OutgoingAttachment,
) (domainmail.VersionedServerDraft, error) {
	if content.From().IsSome() {
		return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
	}
	if err := domainmail.ValidateOutgoingAttachments(additions); err != nil {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveRejected
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.CreateMimeMessage{
		Disposition: wire.SaveOnly,
		SavedFolder: wire.Distinguished("drafts"),
		MIME:        draftMIME(session, content, additions),
		Bcc:         mailboxesOf(content.Bcc()),
		ExtraProperties: []wire.ExtendedProperty{{
			FieldURI: wire.DraftOperationProperty,
			Value:    operationID.UUID().String(),
		}},
	})
	if err != nil {
		return domainmail.VersionedServerDraft{}, mapDraftWriteError(err, appmail.ErrDraftSaveOutcomeUnknown, appmail.ErrDraftSaveRejected)
	}
	created, err := singleWrittenItem(resp, appmail.ErrDraftSaveOutcomeUnknown, appmail.ErrDraftSaveRejected)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	session.rememberItemID(created)
	if len(additions) == 0 {
		return confirmedDraft(accountID, created, content, appmail.ErrDraftSaveOutcomeUnknown)
	}
	id, err := domainshared.NewMessageID(created.ID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	return readSavedDraft(ctx, session, accountID, id)
}

// readSavedDraft reads a draft the save has written, to give its files and version. The write
// is done, so a failed read leaves the save unconfirmed and is an uncertain stop.
func readSavedDraft(
	ctx context.Context,
	session *accountSession,
	accountID domainshared.AccountID,
	id domainshared.MessageID,
) (domainmail.VersionedServerDraft, error) {
	read, err := readDraft(ctx, session, accountID, id)
	if err != nil {
		return domainmail.VersionedServerDraft{}, &appmail.PartialDraftSaveError{
			DraftID: id, Uncertain: true, Cause: mapDraftReadError(err),
		}
	}
	return read.draft, nil
}

// RecoverServerDraftCreation implements [appmail.MailProvider]. It finds the draft tagged
// with operationID in Drafts with one FindItem of at most two results and reads it.
func (p *Provider) RecoverServerDraftCreation(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) (domainmail.VersionedServerDraft, error) {
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	want := operationID.UUID().String()
	resp, err := ews.Call[wire.FindItemResponse](ctx, session.ews, wire.FindDraftByOperation{
		Folder:      wire.Distinguished("drafts"),
		OperationID: want,
	})
	if err != nil {
		return domainmail.VersionedServerDraft{}, mapDraftReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	if err := msg.Err(); err != nil {
		return domainmail.VersionedServerDraft{}, mapDraftReadError(err)
	}
	items := msg.RootFolder.Items.Items
	switch {
	case !msg.RootFolder.Complete() || len(items) > 1:
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	case len(items) == 0:
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftCreationNotFound
	}
	id, err := domainshared.NewMessageID(items[0].ItemID.ID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	read, err := readDraft(ctx, session, accountID, id)
	if err != nil {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	if tag, ok := read.tag.Get(); !ok || !strings.EqualFold(tag, want) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	return read.draft, nil
}

// UpdateServerDraft implements [appmail.MailProvider]. It reads the draft, refuses when its
// change key is not the one held, and saves the changed fields with one UpdateItem under
// NeverOverwrite. It is never retried.
func (p *Provider) UpdateServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	update domainmail.DraftUpdate,
) (domainmail.VersionedServerDraft, error) {
	source := update.Source()
	if source.AccountID() != accountID {
		return domainmail.VersionedServerDraft{}, appshared.ErrAccountMismatch
	}
	if update.Updated().From().IsSome() {
		return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	if err := preflightDraft(ctx, session, accountID, source); err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	save := draftSave{
		session: session,
		id:      source.MessageID(),
		current: wire.ItemID{ID: source.MessageID().Value(), ChangeKey: source.Version().Value()},
	}
	if !source.Content().Equal(update.Updated()) {
		if err := save.updateFields(ctx, source.Content(), update.Updated()); err != nil {
			return domainmail.VersionedServerDraft{}, err
		}
	}
	if !update.ChangesFiles() {
		return confirmedDraftWithFiles(accountID, save.current, update.Updated(), source.Attachments())
	}
	if removals := update.Removals(); len(removals) > 0 {
		if err := save.removeFiles(ctx, removals); err != nil {
			return domainmail.VersionedServerDraft{}, err
		}
	}
	if additions := update.Additions(); len(additions) > 0 {
		if err := save.addFiles(ctx, additions); err != nil {
			return domainmail.VersionedServerDraft{}, err
		}
	}
	return readSavedDraft(ctx, session, accountID, save.id)
}

// draftSave tracks one update of a draft that may be more than one write. current is the item
// the next write names, with the change key the last confirmed write returned. A failure of the
// first write is a plain error, because nothing of this save is on the server yet. A failure
// after a confirmed write is a *appmail.PartialDraftSaveError.
type draftSave struct {
	session *accountSession
	id      domainshared.MessageID
	current wire.ItemID
	wrote   bool
}

// fail returns the error of a step. uncertain is true when the step may have reached the server.
func (d *draftSave) fail(err error, uncertain bool) error {
	if !d.wrote {
		if uncertain {
			return fmt.Errorf("%w: %w", appmail.ErrDraftSaveOutcomeUnknown, err)
		}
		return err
	}
	return &appmail.PartialDraftSaveError{DraftID: d.id, Uncertain: uncertain, Cause: err}
}

// stepFailure maps the error of a dispatched write and says whether it may have been applied.
func stepFailure(err error) (mapped error, uncertain bool) {
	mapped = mapDraftWriteError(err, appmail.ErrDraftSaveOutcomeUnknown, appmail.ErrDraftSaveRejected)
	return mapped, appshared.OutcomeUnknown(mapped, appmail.ErrDraftSaveOutcomeUnknown)
}

// responseFailure maps an Error-class response message. It is a refusal, except for the codes
// that mean Exchange may have run the operation.
func responseFailure(err error) (mapped error, uncertain bool) {
	if isUncertainEWSWriteError(err) {
		return mapDraftWriteError(err, appmail.ErrDraftSaveOutcomeUnknown, appmail.ErrDraftSaveRejected), true
	}
	if isDraftConflict(err) {
		return appmail.ErrDraftChanged, false
	}
	return mapDraftResponseError(err, appmail.ErrDraftSaveRejected), false
}

// updateFields is one UpdateItem under NeverOverwrite.
func (d *draftSave) updateFields(ctx context.Context, from, to domainmail.DraftContent) error {
	op, err := wire.UpdateDraftMessage(d.current, draftPatch(from, to))
	if err != nil {
		return appshared.ErrInvalidResponse
	}
	resp, err := ews.Call[wire.ItemResponse](ctx, d.session.ews, op)
	if err != nil {
		return d.fail(stepFailure(err))
	}
	written, err := singleWrittenItem(resp, appmail.ErrDraftSaveOutcomeUnknown, appmail.ErrDraftSaveRejected)
	if err != nil {
		return d.fail(err, errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown))
	}
	if written.ID != d.id.Value() {
		return d.fail(appmail.ErrDraftSaveOutcomeUnknown, true)
	}
	d.session.rememberItemID(written)
	d.current, d.wrote = written, true
	return nil
}

// removeFiles is one DeleteAttachment for every removal.
func (d *draftSave) removeFiles(ctx context.Context, removals []domainmail.AttachmentID) error {
	ids := make([]string, 0, len(removals))
	for _, id := range removals {
		ids = append(ids, id.Value())
	}
	resp, err := ews.Call[wire.DeleteAttachmentResponse](ctx, d.session.ews, wire.DeleteAttachment{IDs: ids})
	if err != nil {
		return d.fail(stepFailure(err))
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return d.fail(appmail.ErrDraftSaveOutcomeUnknown, true)
	}
	if err := msg.Err(); err != nil {
		return d.fail(responseFailure(err))
	}
	d.confirmRoot(msg.RootItemID)
	return nil
}

// addFiles is one CreateAttachment for every addition. Exchange answers one message for each
// file and may apply some of them, so an answer that is not a clean success for every file
// leaves the save uncertain, and the read that follows shows what landed.
func (d *draftSave) addFiles(ctx context.Context, additions []domainmail.OutgoingAttachment) error {
	files := make([]wire.FileAttachment, 0, len(additions))
	for _, addition := range additions {
		files = append(files, wire.FileAttachment{
			Name: addition.Name(), ContentType: addition.ContentType(), Content: addition.Bytes(),
		})
	}
	resp, err := ews.Call[wire.AttachmentResponse](ctx, d.session.ews, wire.CreateAttachment{Parent: d.current, Files: files})
	if err != nil {
		return d.fail(stepFailure(err))
	}
	if len(resp.Messages.Items) != len(files) {
		return d.fail(appmail.ErrDraftSaveOutcomeUnknown, true)
	}
	var root wire.AttachmentID
	for _, msg := range resp.Messages.Items {
		if err := msg.Err(); err != nil {
			mapped, _ := responseFailure(err)
			d.wrote = true
			return d.fail(mapped, true)
		}
		if len(msg.Attachments.Items) == 1 {
			root = msg.Attachments.Items[0].AttachmentID
		}
	}
	d.confirmRoot(&wire.AttachmentRootItemID{RootItemID: root.RootItemID, RootItemChangeKey: root.RootItemChangeKey})
	return nil
}

// confirmRoot takes the item and change key an attachment write answered with.
func (d *draftSave) confirmRoot(root *wire.AttachmentRootItemID) {
	d.wrote = true
	if root != nil && root.RootItemID == d.id.Value() && root.RootItemChangeKey != "" {
		d.current = wire.ItemID{ID: root.RootItemID, ChangeKey: root.RootItemChangeKey}
	}
}

// DiscardServerDraft implements [appmail.MailProvider]. It reads the draft, refuses when its
// change key is not the one held, and moves it to Deleted Items with one DeleteItem.
func (p *Provider) DiscardServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	messageID domainshared.MessageID,
	version domainmail.DraftVersion,
) error {
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	read, err := readDraft(ctx, session, accountID, messageID)
	if err != nil {
		return mapDraftReadError(err)
	}
	if !read.draft.Version().Equal(version) {
		return appmail.ErrDraftChanged
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.DeleteItem{
		Type: wire.DeleteMoveToDeletedItems,
		IDs:  wire.ItemIDs{wire.ItemID{ID: messageID.Value(), ChangeKey: version.Value()}},
	})
	if err != nil {
		return mapDraftWriteError(err, appmail.ErrDraftDiscardOutcomeUnknown, appmail.ErrDraftDiscardRejected)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.ErrDraftDiscardOutcomeUnknown
	}
	if err := msg.Err(); err != nil {
		return mapDraftResponseError(err, appmail.ErrDraftDiscardRejected)
	}
	return nil
}

// SendSavedDraft implements [appmail.MailProvider]. It reads the draft, refuses when its
// change key is not the one held, and sends it with one SendItem that saves a copy to Sent
// Items.
func (p *Provider) SendSavedDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.VersionedServerDraft,
) error {
	if draft.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	if draft.Content().From().IsSome() {
		return appshared.ErrUnsupportedOperation
	}
	session, err := p.requireSession(accountID)
	if err != nil {
		return err
	}
	if err := preflightDraft(ctx, session, accountID, draft); err != nil {
		return savedDraftSendPreflightError(err)
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.SendItem{
		IDs:              wire.ItemIDs{wire.ItemID{ID: draft.MessageID().Value(), ChangeKey: draft.Version().Value()}},
		SaveItemToFolder: true,
		SavedFolder:      wire.Distinguished("sentitems"),
	})
	if err != nil {
		if isUncertainEWSWriteError(err) {
			return fmt.Errorf("%w: %w", appmail.ErrSendOutcomeUnknown, err)
		}
		if isDraftConflict(err) {
			return appmail.ErrDraftChanged
		}
		return mapSendWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.ErrSendOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		if isDraftConflict(msgErr) {
			return appmail.ErrDraftChanged
		}
		return mapSendResponseError(msgErr)
	}
	return nil
}

type readDraftResult struct {
	draft domainmail.VersionedServerDraft
	tag   domainshared.Option[string]
}

var (
	errDraftChanged     = errors.New("ews draft changed")
	errDraftNotEditable = errors.New("ews draft is not editable")
)

func readDraft(
	ctx context.Context,
	session *accountSession,
	accountID domainshared.AccountID,
	messageID domainshared.MessageID,
) (readDraftResult, error) {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetDraftForEdit{
		IDs: wire.ItemIDs{wire.ItemID{ID: messageID.Value()}},
	})
	if err != nil {
		return readDraftResult{}, err
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return readDraftResult{}, err
	}
	if err := msg.Err(); err != nil {
		return readDraftResult{}, err
	}
	if len(msg.Items.Items) != 1 || msg.Items.Items[0].ItemID.ID != messageID.Value() {
		return readDraftResult{}, appshared.ErrInvalidResponse
	}
	return decodeDraft(accountID, msg.Items.Items[0])
}

// decodeDraft applies the fail-closed editable-draft rules to one item.
func decodeDraft(accountID domainshared.AccountID, it wire.Item) (readDraftResult, error) {
	if it.Body == nil || it.ItemID.ID == "" || it.ItemID.ChangeKey == "" {
		return readDraftResult{}, appshared.ErrInvalidResponse
	}
	if isDraft, known := it.IsDraft.Get(); !known || !isDraft {
		return readDraftResult{}, errDraftNotEditable
	}
	files, ok := draftFiles(it)
	if !ok {
		return readDraftResult{}, errDraftNotEditable
	}
	if !strings.EqualFold(strings.TrimSpace(it.ItemClass), "IPM.Note") {
		return readDraftResult{}, errDraftNotEditable
	}
	body, ok := draftBody(it.Body)
	if !ok {
		return readDraftResult{}, errDraftNotEditable
	}
	to, ok := strictMailboxes(it.ToRecipients)
	if !ok {
		return readDraftResult{}, errDraftNotEditable
	}
	cc, ok := strictMailboxes(it.CcRecipients)
	if !ok {
		return readDraftResult{}, errDraftNotEditable
	}
	bcc, ok := strictMailboxes(it.BccRecipients)
	if !ok {
		return readDraftResult{}, errDraftNotEditable
	}
	content, err := domainmail.NewDraftContent(to, cc, bcc, it.Subject, body, domainshared.None[domainmail.Recipient]())
	if err != nil {
		return readDraftResult{}, errDraftNotEditable
	}
	id, err := domainshared.NewMessageID(it.ItemID.ID)
	if err != nil {
		return readDraftResult{}, appshared.ErrInvalidResponse
	}
	version, err := domainmail.NewDraftVersion(it.ItemID.ChangeKey)
	if err != nil {
		return readDraftResult{}, appshared.ErrInvalidResponse
	}
	draft, err := domainmail.NewVersionedServerDraft(accountID, id, version, content)
	if err != nil {
		return readDraftResult{}, appshared.ErrInvalidResponse
	}
	if draft, err = draft.WithAttachments(files); err != nil {
		return readDraftResult{}, errDraftNotEditable
	}
	result := readDraftResult{draft: draft, tag: domainshared.None[string]()}
	if tag, ok := it.ExtendedProperties.Lookup(wire.DraftOperationProperty); ok {
		result.tag = domainshared.Some(tag)
	}
	return result, nil
}

// draftFiles returns the files of a draft read. It fails closed: a read that does not say whether
// the draft has attachments, or that says it has some and lists none, cannot show what a save
// would keep. Only a file attachment passes. An attached item, a reference, a contact photo and
// an inline file are not files the composer shows, and domainmail.CheckDraftAttachments decides
// the rest.
func draftFiles(it wire.Item) ([]domainmail.Attachment, bool) {
	has, known := it.HasAttachments.Get()
	if !known || (has && len(it.Attachments.Items) == 0) {
		return nil, false
	}
	files := make([]domainmail.Attachment, 0, len(it.Attachments.Items))
	for _, att := range it.Attachments.Items {
		if mapEWSAttachmentKind(att.XMLName.Local) != domainmail.AttachmentKindFile || att.IsContactPhoto {
			return nil, false
		}
		id, err := domainmail.NewAttachmentID(att.AttachmentID.ID)
		if err != nil {
			return nil, false
		}
		size := domainshared.None[int64]()
		if n, ok := att.Size.Get(); ok {
			size = domainshared.Some(n)
		}
		file, err := domainmail.NewAttachment(id, att.Name, att.ContentType, size, domainmail.AttachmentKindFile, att.IsInline)
		if err != nil {
			return nil, false
		}
		files = append(files, file)
	}
	return files, true
}

// draftBody returns a text body, or an HTML body as the server sent it. A truncated body, or
// an HTML body over the size bound, is refused, because a save would drop the rest.
func draftBody(body *wire.Body) (domainmail.OutgoingBody, bool) {
	if body.IsTruncated {
		return domainmail.OutgoingBody{}, false
	}
	switch strings.ToLower(strings.TrimSpace(body.Type)) {
	case "text":
		return domainmail.NewPlainOutgoingBody(strings.ReplaceAll(body.Content, "\r\n", "\n")), true
	case "html":
		html, err := domainmail.NewHTMLOutgoingBody(body.Content, "")
		return html, err == nil
	default:
		return domainmail.OutgoingBody{}, false
	}
}

// strictMailboxes parses every mailbox as an SMTP address and fails when one is not, so a draft
// with an address the composer cannot represent, such as an unresolved EX address, is never
// edited.
func strictMailboxes(list []wire.Mailbox) ([]domainmail.Recipient, bool) {
	out := make([]domainmail.Recipient, 0, len(list))
	for _, mailbox := range list {
		if routing := strings.TrimSpace(mailbox.RoutingType); routing != "" && !strings.EqualFold(routing, "SMTP") {
			return nil, false
		}
		parsed, err := domainmail.ParseRecipient(mailbox.EmailAddress)
		if err != nil {
			return nil, false
		}
		out = append(out, parsed)
	}
	return out, true
}

func preflightDraft(
	ctx context.Context,
	session *accountSession,
	accountID domainshared.AccountID,
	held domainmail.VersionedServerDraft,
) error {
	read, err := readDraft(ctx, session, accountID, held.MessageID())
	if err != nil {
		return mapDraftReadError(err)
	}
	if !read.draft.Version().Equal(held.Version()) {
		return appmail.ErrDraftChanged
	}
	return nil
}

func singleWrittenItem(resp wire.ItemResponse, unknown, rejected error) (wire.ItemID, error) {
	msg, err := resp.Messages.Single()
	if err != nil {
		return wire.ItemID{}, unknown
	}
	if err := msg.Err(); err != nil {
		if wire.HasCode(err, mailboxFullCode) {
			return wire.ItemID{}, fmt.Errorf("%w: %w", appmail.ErrMailboxFull, err)
		}
		return wire.ItemID{}, mapDraftResponseError(err, rejected)
	}
	if len(msg.Items.Items) != 1 || msg.Items.Items[0].ItemID.ID == "" || msg.Items.Items[0].ItemID.ChangeKey == "" {
		return wire.ItemID{}, unknown
	}
	return msg.Items.Items[0].ItemID, nil
}

// confirmedDraftWithFiles is confirmedDraft for an update that left the files alone, so the draft
// holds the files its source held.
func confirmedDraftWithFiles(
	accountID domainshared.AccountID,
	id wire.ItemID,
	content domainmail.DraftContent,
	files []domainmail.Attachment,
) (domainmail.VersionedServerDraft, error) {
	draft, err := confirmedDraft(accountID, id, content, appmail.ErrDraftSaveOutcomeUnknown)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return draft.WithAttachments(files)
}

// confirmedDraft binds the server-issued id and change key to the content that was written.
func confirmedDraft(
	accountID domainshared.AccountID,
	id wire.ItemID,
	content domainmail.DraftContent,
	unknown error,
) (domainmail.VersionedServerDraft, error) {
	messageID, err := domainshared.NewMessageID(id.ID)
	if err != nil {
		return domainmail.VersionedServerDraft{}, unknown
	}
	version, err := domainmail.NewDraftVersion(id.ChangeKey)
	if err != nil {
		return domainmail.VersionedServerDraft{}, unknown
	}
	draft, err := domainmail.NewVersionedServerDraft(accountID, messageID, version, content)
	if err != nil {
		return domainmail.VersionedServerDraft{}, unknown
	}
	return draft, nil
}

func draftMIME(session *accountSession, content domainmail.DraftContent, additions []domainmail.OutgoingAttachment) []byte {
	return buildComposeMIME(mimeComposeParams{
		From:     session.settings.MailboxAddress(),
		To:       recipientAddresses(content.To()),
		Cc:       recipientAddresses(content.Cc()),
		Subject:  content.Subject(),
		Body:     content.Body().PlainText(),
		HTMLBody: content.Body().HTML(),
		IsHTML:   content.Body().IsHTML(),
	}, additions)
}

func mailboxesOf(list []domainmail.Recipient) []wire.Mailbox {
	out := make([]wire.Mailbox, 0, len(list))
	for _, recipient := range list {
		out = append(out, wire.Mailbox{EmailAddress: recipient.Value(), RoutingType: "SMTP"})
	}
	return out
}

// draftPatch lists the fields of updated that differ from source. An emptied list becomes a
// pointer to an empty list, which clears it, and an unchanged list is left out.
func draftPatch(source, updated domainmail.DraftContent) wire.DraftPatch {
	var patch wire.DraftPatch
	if source.Subject() != updated.Subject() {
		subject := updated.Subject()
		patch.Subject = &subject
	}
	if source.Body() != updated.Body() {
		body := wire.Body{Type: "Text", Content: updated.Body().PlainText()}
		if updated.Body().IsHTML() {
			body = wire.Body{Type: "HTML", Content: updated.Body().HTML()}
		}
		patch.Body = &body
	}
	changed := func(a, b []domainmail.Recipient) *[]wire.Mailbox {
		if sameAddresses(a, b) {
			return nil
		}
		list := mailboxesOf(b)
		return &list
	}
	patch.To = changed(source.To(), updated.To())
	patch.Cc = changed(source.Cc(), updated.Cc())
	patch.Bcc = changed(source.Bcc(), updated.Bcc())
	return patch
}

func sameAddresses(a, b []domainmail.Recipient) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Value() != b[i].Value() {
			return false
		}
	}
	return true
}

// isDraftConflict reports the response codes that mean the draft changed or is gone.
func isDraftConflict(err error) bool {
	return wire.HasCode(err, wire.CodeItemNotFound, "ErrorIrresolvableConflict", "ErrorStaleObject", "ErrorInvalidChangeKey")
}

// isUncertainEWSWriteError reports post-dispatch write failures where Exchange may have
// executed the operation: transmitted-write errors, cancellation or timeouts, malformed
// replies, HTTP 503/408/409/3xx/5xx statuses, and SOAP ErrorTimeoutExpired or
// ErrorInternalServerError. Explicit throttling rejections (HTTP 429, ErrorServerBusy,
// ErrorExceededConnectionCount) stay outside this set so callers receive RateLimitedError.
func isUncertainEWSWriteError(err error) bool {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, wire.ErrMalformedResponse) {
		return true
	}
	var throttled *transport.ThrottledError
	if errors.As(err, &throttled) {
		switch throttled.Code {
		case "HTTP 503", wire.CodeTimeoutExpired, wire.CodeInternalServerError:
			return true
		}
		return false
	}
	var status *ews.StatusError
	if errors.As(err, &status) {
		return status.StatusCode == http.StatusRequestTimeout ||
			status.StatusCode == http.StatusConflict ||
			(status.StatusCode >= http.StatusMultipleChoices && status.StatusCode < http.StatusBadRequest) ||
			status.StatusCode >= http.StatusInternalServerError
	}
	return false
}

func mapDraftReadError(err error) error {
	switch {
	case errors.Is(err, errDraftNotEditable):
		return appmail.ErrDraftNotEditable
	case errors.Is(err, appmail.ErrDraftChanged), errors.Is(err, appshared.ErrInvalidResponse):
		return err
	case wire.HasCode(err, wire.CodeItemNotFound):
		return appmail.ErrDraftChanged
	default:
		return mapCommonError(err)
	}
}

// mapDraftWriteError maps the error of a dispatched write. A request that may have reached the
// server, or a canceled one, is unknown. A conflict is the draft having changed. Pre-dispatch
// outages and auth or rate-limit failures stay intact instead of becoming definite rejections.
func mapDraftWriteError(err error, unknown, rejected error) error {
	switch {
	case isUncertainEWSWriteError(err):
		return fmt.Errorf("%w: %w", unknown, err)
	case isDraftConflict(err):
		return appmail.ErrDraftChanged
	}
	mapped := mapCommonError(err)
	if errors.Is(mapped, appshared.ErrInvalidResponse) {
		return fmt.Errorf("%w: %w", rejected, mapped)
	}
	return mapped
}

// mapDraftResponseError maps an Error-class response message, which is a definite refusal.
func mapDraftResponseError(err error, rejected error) error {
	if isDraftConflict(err) {
		return appmail.ErrDraftChanged
	}
	if isAccessDeniedCode(err) {
		return fmt.Errorf("%w: %w", appshared.ErrAccessDenied, err)
	}
	return fmt.Errorf("%w: %w", rejected, err)
}

// savedDraftSendPreflightError maps a preflight failure of a saved-draft send, where a draft
// that is gone or changed is its own answer and the rest follow the send mapping.
func savedDraftSendPreflightError(err error) error {
	if errors.Is(err, appmail.ErrDraftChanged) || errors.Is(err, appmail.ErrDraftNotEditable) {
		return err
	}
	return mapSendPreflightError(err)
}
