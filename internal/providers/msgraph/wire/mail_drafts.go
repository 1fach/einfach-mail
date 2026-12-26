package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

type wireDraftProperty struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// wireServerDraft is the part of a Graph message that a draft read, create or update
// answer is checked against. A missing field stays nil so it is never read as empty.
type wireServerDraft struct {
	ETag                          *string             `json:"@odata.etag"`
	ID                            *string             `json:"id"`
	ChangeKey                     *string             `json:"changeKey"`
	Subject                       *string             `json:"subject"`
	Body                          *wireBodyContent    `json:"body"`
	To                            []WireRecipient     `json:"toRecipients"`
	Cc                            []WireRecipient     `json:"ccRecipients"`
	Bcc                           []WireRecipient     `json:"bccRecipients"`
	From                          *WireRecipient      `json:"from"`
	IsDraft                       *bool               `json:"isDraft"`
	HasAttachments                *bool               `json:"hasAttachments"`
	SingleValueExtendedProperties []wireDraftProperty `json:"singleValueExtendedProperties"`
	// Attachments is the expanded file list of a draft read. A create or update
	// answer carries none.
	Attachments         []wireAttachment `json:"attachments"`
	AttachmentsNextLink *string          `json:"attachments@odata.nextLink"`
}

// PartialDraftSave is returned by a save that wrote the draft and then stopped. DraftID names the
// draft that holds the written part. Uncertain is true when the failing step may have reached the
// server. Err is the failing step's own error.
type PartialDraftSave struct {
	DraftID   shared.MessageID
	Uncertain bool
	Err       error
}

func (e *PartialDraftSave) Error() string { return "draft save stopped after part of it was written" }

func (e *PartialDraftSave) Unwrap() error { return e.Err }

type decodedDraft struct {
	draft mail.VersionedServerDraft
	// etag is the entity tag the draft had when it was read. It is empty when Graph
	// sent none.
	etag         string
	operationTag shared.Option[string]
}

// LoadServerDraft reads one draft for editing with a single safe GET. It returns
// transport.ErrDraftNotEditable when the server copy holds more than the composer can show,
// except for an HTML body, which the application checks.
func (a *API) LoadServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	messageID shared.MessageID,
	token *auth.AccessToken,
) (mail.VersionedServerDraft, error) {
	read, err := a.readServerDraft(ctx, accountID, messageID, token)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	return read.draft, nil
}

func (a *API) readServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	messageID shared.MessageID,
	token *auth.AccessToken,
) (decodedDraft, error) {
	target, err := a.authority.ServerDraftURL(messageID.Value())
	if err != nil {
		return decodedDraft{}, err
	}
	raw, err := a.transport.Get(ctx, transport.ReadServerDraft, target, token)
	if err != nil {
		return decodedDraft{}, err
	}
	var message wireServerDraft
	if err := json.Unmarshal(raw, &message); err != nil {
		return decodedDraft{}, transport.ErrInvalidResponse
	}
	read, err := message.decode(accountID, true)
	if err != nil {
		return decodedDraft{}, err
	}
	if read.draft.MessageID() != messageID {
		return decodedDraft{}, transport.ErrInvalidRecord
	}
	return read, nil
}

// CreateServerDraft creates one draft with a single POST /me/messages, tagged with
// operationID. The write is never retried. Any answer that does not prove the draft matches
// the request is an unknown outcome, because the draft may exist.
//
// With additions it then uploads each file to the draft, one write each and never retried, and
// reads the draft once more, so the draft it returns carries its files as the server holds
// them. A step that fails after the draft exists is a *PartialDraftSave.
func (a *API) CreateServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	operationID mail.DraftOperationID,
	content mail.DraftContent,
	additions []mail.OutgoingAttachment,
	token *auth.AccessToken,
) (mail.VersionedServerDraft, error) {
	target, err := a.authority.MessagesCreateURL()
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	payload, err := encodeServerDraftCreate(operationID, content)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	raw, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostServerDraftCreate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	read, err := decodeDraftAnswer(raw, accountID, false)
	if err != nil {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if tag, echoed := read.operationTag.Get(); echoed && !strings.EqualFold(tag, operationID.UUID().String()) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if !sameDraftContent(read.draft.Content(), content) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if len(additions) == 0 {
		return read.draft, nil
	}
	steps := a.draftFileSteps(read.draft.MessageID(), nil, additions, token)
	return a.finishDraftSave(ctx, accountID, read.draft.MessageID(), content, steps, true, token)
}

// draftStep is one write of a draft save.
type draftStep func(ctx context.Context) error

// draftFileSteps lists the writes that bring a draft's files to the requested state: each removal
// is one DELETE, and each addition one POST, or an upload session for a large file.
func (a *API) draftFileSteps(
	draftID shared.MessageID,
	removals []mail.AttachmentID,
	additions []mail.OutgoingAttachment,
	token *auth.AccessToken,
) []draftStep {
	steps := make([]draftStep, 0, len(removals)+len(additions))
	for _, id := range removals {
		steps = append(steps, func(ctx context.Context) error {
			target, err := a.authority.MessageAttachmentURL(draftID.Value(), id.Value())
			if err != nil {
				return err
			}
			return a.transport.DeleteDraftAttachment(ctx, target, token)
		})
	}
	for _, addition := range additions {
		steps = append(steps, func(ctx context.Context) error {
			if addition.Size() < mail.GraphSimpleAttachmentLimitBytes {
				return a.uploadSmallAttachment(ctx, draftID, addition, token)
			}
			return a.uploadLargeAttachment(ctx, draftID, addition, token)
		})
	}
	return steps
}

// finishDraftSave runs the file writes and then reads the draft once. A save that has already
// written something (wrote) turns any later failure into a *PartialDraftSave. A failure of the
// very first write stays a plain error, because nothing of this save is on the server yet. The
// final read must show the content the save asked for, or the save is not confirmed.
func (a *API) finishDraftSave(
	ctx context.Context,
	accountID shared.AccountID,
	draftID shared.MessageID,
	want mail.DraftContent,
	steps []draftStep,
	wrote bool,
	token *auth.AccessToken,
) (mail.VersionedServerDraft, error) {
	for _, step := range steps {
		err := step(ctx)
		if err == nil {
			wrote = true
			continue
		}
		uncertain := draftStepUncertain(err)
		if !wrote {
			if uncertain {
				return mail.VersionedServerDraft{}, fmt.Errorf("%w: %w", transport.ErrDraftSaveOutcomeUnknown, err)
			}
			return mail.VersionedServerDraft{}, err
		}
		return mail.VersionedServerDraft{}, &PartialDraftSave{DraftID: draftID, Uncertain: uncertain, Err: err}
	}
	read, err := a.readServerDraft(ctx, accountID, draftID, token)
	if err != nil {
		return mail.VersionedServerDraft{}, &PartialDraftSave{DraftID: draftID, Uncertain: true, Err: err}
	}
	if !sameDraftContent(read.draft.Content(), want) {
		return mail.VersionedServerDraft{}, &PartialDraftSave{DraftID: draftID, Uncertain: true, Err: transport.ErrDraftSaveOutcomeUnknown}
	}
	return read.draft, nil
}

// draftStepUncertain reports whether a failed write may have reached the server. Only an answer
// that proves the request was refused or not processed is definite. Every other failure of a
// write to a saved draft, a lost connection, a server error or a cancellation, is uncertain, and
// so is a failed upload, because a lost final answer may follow a stored file.
func draftStepUncertain(err error) bool {
	var rateLimit *transport.RateLimitError
	switch {
	case errors.As(err, &rateLimit),
		errors.Is(err, transport.ErrAccessTokenRejected),
		errors.Is(err, transport.ErrAccessDenied),
		errors.Is(err, transport.ErrAttachmentTooLarge),
		errors.Is(err, transport.ErrMessageNotFound),
		errors.Is(err, transport.ErrDraftChanged),
		errors.Is(err, transport.ErrDraftSaveRejected):
		return false
	}
	return true
}

// RecoverServerDraftCreation lists the drafts tagged with operationID with one safe GET.
// No match is transport.ErrDraftNotFound. Several matches, or a page that does not prove
// the filter was applied, is an unknown outcome.
func (a *API) RecoverServerDraftCreation(
	ctx context.Context,
	accountID shared.AccountID,
	operationID mail.DraftOperationID,
	token *auth.AccessToken,
) (mail.VersionedServerDraft, error) {
	want := operationID.UUID().String()
	target, err := a.authority.FindDraftByOperationIDURL(want)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	raw, err := a.transport.Get(ctx, transport.ReadDraftByOperationID, target, token)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	var page struct {
		Value    []json.RawMessage `json:"value"`
		NextLink *string           `json:"@odata.nextLink"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || page.Value == nil {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if page.NextLink != nil || len(page.Value) > 1 {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if len(page.Value) == 0 {
		return mail.VersionedServerDraft{}, transport.ErrDraftNotFound
	}
	read, err := decodeDraftAnswer(page.Value[0], accountID, true)
	if err != nil {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if tag, echoed := read.operationTag.Get(); !echoed || !strings.EqualFold(tag, want) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	return read.draft, nil
}

// UpdateServerDraft replaces the draft's changed fields and files. It reads the draft first and
// refuses with transport.ErrDraftChanged when its change key is not the one the caller
// holds. The PATCH is then conditional on the entity tag of that read, so a draft changed
// in between is refused by the server. Each removal and each upload is a further write after
// it, none of them retried, and a read after the last write gives the draft's files and
// version. A step that fails after an earlier one was written is a *PartialDraftSave. A draft
// whose files the update does not touch keeps the files of its source.
func (a *API) UpdateServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	update mail.DraftUpdate,
	token *auth.AccessToken,
) (mail.VersionedServerDraft, error) {
	source := update.Source()
	current, err := a.preflightServerDraft(ctx, accountID, source, token)
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	payload, changed, err := encodeServerDraftPatch(source.Content(), update.Updated())
	if err != nil {
		return mail.VersionedServerDraft{}, err
	}
	if !changed && !update.ChangesFiles() {
		return current.draft, nil
	}
	if changed {
		target, err := a.authority.MessageUpdateURL(source.MessageID().Value())
		if err != nil {
			return mail.VersionedServerDraft{}, err
		}
		raw, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
			Operation: transport.PatchServerDraftUpdate,
			URL:       target,
			Body:      payload,
			IfMatch:   current.etag,
		}, token)
		if err != nil {
			return mail.VersionedServerDraft{}, err
		}
		read, err := decodeDraftAnswer(raw, accountID, false)
		if err != nil || read.draft.MessageID() != source.MessageID() ||
			!sameDraftContent(read.draft.Content(), update.Updated()) {
			return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
		}
		if !update.ChangesFiles() {
			return read.draft.WithAttachments(source.Attachments())
		}
	}
	steps := a.draftFileSteps(source.MessageID(), update.Removals(), update.Additions(), token)
	return a.finishDraftSave(ctx, accountID, source.MessageID(), update.Updated(), steps, changed, token)
}

// DiscardServerDraft deletes the draft under the same read-then-conditional-write rule as
// UpdateServerDraft. The write is never retried.
func (a *API) DiscardServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	messageID shared.MessageID,
	version mail.DraftVersion,
	token *auth.AccessToken,
) error {
	read, err := a.readServerDraft(ctx, accountID, messageID, token)
	if err != nil {
		return err
	}
	if !read.draft.Version().Equal(version) {
		return transport.ErrDraftChanged
	}
	target, err := a.authority.MessageUpdateURL(messageID.Value())
	if err != nil {
		return err
	}
	return a.transport.DeleteServerDraft(ctx, target, token, read.etag)
}

// SendSavedDraft sends the draft with one zero-body POST /me/messages/{id}/send after a
// read that checks its change key. Graph's send takes no If-Match, so a change between the
// read and the send is not detected. The write is never retried.
func (a *API) SendSavedDraft(
	ctx context.Context,
	accountID shared.AccountID,
	draft mail.VersionedServerDraft,
	token *auth.AccessToken,
) error {
	if _, err := a.preflightServerDraft(ctx, accountID, draft, token); err != nil {
		return err
	}
	return a.SendDraft(ctx, draft.MessageID(), token)
}

func (a *API) preflightServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	held mail.VersionedServerDraft,
	token *auth.AccessToken,
) (decodedDraft, error) {
	read, err := a.readServerDraft(ctx, accountID, held.MessageID(), token)
	if err != nil {
		return decodedDraft{}, err
	}
	if !read.draft.Version().Equal(held.Version()) {
		return decodedDraft{}, transport.ErrDraftChanged
	}
	return read, nil
}

// decodeDraftAnswer decodes one message. withFiles is true for an expanded read, which must
// carry the draft's files. A create or update answer carries none, so its draft holds none and
// the caller supplies the files it knows.
func decodeDraftAnswer(raw []byte, accountID shared.AccountID, withFiles bool) (decodedDraft, error) {
	var message wireServerDraft
	if err := json.Unmarshal(raw, &message); err != nil {
		return decodedDraft{}, transport.ErrInvalidResponse
	}
	return message.decode(accountID, withFiles)
}

// decode applies the fail-closed editable-draft rules. It returns transport.ErrDraftNotEditable
// for a message that is not known to be an attachment-free draft with a text or HTML body and
// strictly valid addresses, and transport.ErrInvalidResponse for a record that lacks a required
// field. An HTML body passes as the server sent it, for the application to check.
func (m wireServerDraft) decode(accountID shared.AccountID, withFiles bool) (decodedDraft, error) {
	if m.ID == nil || m.ChangeKey == nil || m.Body == nil || m.Body.ContentType == nil ||
		m.To == nil || m.Cc == nil || m.Bcc == nil {
		return decodedDraft{}, transport.ErrInvalidResponse
	}
	id, err := shared.NewMessageID(*m.ID)
	if err != nil {
		return decodedDraft{}, transport.ErrInvalidRecord
	}
	version, err := mail.NewDraftVersion(*m.ChangeKey)
	if err != nil {
		return decodedDraft{}, transport.ErrInvalidRecord
	}
	if m.IsDraft == nil || !*m.IsDraft {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	body, ok := draftBody(m.Body)
	if !ok {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	content, ok := m.content(body)
	if !ok {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	draft, err := mail.NewVersionedServerDraft(accountID, id, version, content)
	if err != nil {
		return decodedDraft{}, transport.ErrInvalidRecord
	}
	if withFiles {
		files, ok := m.files()
		if !ok {
			return decodedDraft{}, transport.ErrDraftNotEditable
		}
		if draft, err = draft.WithAttachments(files); err != nil {
			return decodedDraft{}, transport.ErrDraftNotEditable
		}
	}
	read := decodedDraft{draft: draft, operationTag: shared.None[string]()}
	if m.ETag != nil {
		read.etag = *m.ETag
	}
	for _, property := range m.SingleValueExtendedProperties {
		if strings.EqualFold(property.ID, transport.DraftOperationPropertyID) {
			read.operationTag = shared.Some(property.Value)
		}
	}
	return read, nil
}

// files returns the draft's files from an expanded read. It fails closed: a read that does not
// say whether the draft has attachments, that lacks the expanded list, that holds a further page
// of files, or that says the draft has files and lists none cannot show what a save would keep.
// Which files the composer supports is decided by mail.CheckDraftAttachments.
func (m wireServerDraft) files() ([]mail.Attachment, bool) {
	if m.HasAttachments == nil || m.Attachments == nil || m.AttachmentsNextLink != nil {
		return nil, false
	}
	if *m.HasAttachments && len(m.Attachments) == 0 {
		return nil, false
	}
	files := make([]mail.Attachment, 0, len(m.Attachments))
	for _, item := range m.Attachments {
		file, err := item.toDomain()
		if err != nil {
			return nil, false
		}
		files = append(files, file)
	}
	return files, true
}

// draftBody returns a text body, or an HTML body as the server sent it. An HTML body over
// the size bound is refused.
func draftBody(body *wireBodyContent) (mail.OutgoingBody, bool) {
	content := ""
	if body.Content != nil {
		content = *body.Content
	}
	switch strings.ToLower(*body.ContentType) {
	case "text":
		return mail.NewPlainOutgoingBody(content), true
	case "html":
		html, err := mail.NewHTMLOutgoingBody(content, "")
		return html, err == nil
	default:
		return mail.OutgoingBody{}, false
	}
}

func (m wireServerDraft) content(body mail.OutgoingBody) (mail.DraftContent, bool) {
	to, ok := strictRecipients(m.To)
	if !ok {
		return mail.DraftContent{}, false
	}
	cc, ok := strictRecipients(m.Cc)
	if !ok {
		return mail.DraftContent{}, false
	}
	bcc, ok := strictRecipients(m.Bcc)
	if !ok {
		return mail.DraftContent{}, false
	}
	from := shared.None[mail.Recipient]()
	if m.From != nil {
		parsed, ok := strictRecipients([]WireRecipient{*m.From})
		if !ok {
			return mail.DraftContent{}, false
		}
		from = shared.Some(parsed[0])
	}
	subject := ""
	if m.Subject != nil {
		subject = *m.Subject
	}
	content, err := mail.NewDraftContent(to, cc, bcc, subject, body, from)
	return content, err == nil
}

// strictRecipients parses every address and fails when any one does not parse, so a draft
// with an address the composer cannot represent is never edited.
func strictRecipients(list []WireRecipient) ([]mail.Recipient, bool) {
	out := make([]mail.Recipient, 0, len(list))
	for _, r := range list {
		if r.EmailAddress == nil || r.EmailAddress.Address == nil {
			return nil, false
		}
		parsed, err := mail.ParseRecipient(*r.EmailAddress.Address)
		if err != nil {
			return nil, false
		}
		out = append(out, parsed)
	}
	return out, true
}

// sameDraftContent compares what the server echoed with what was sent. Addresses compare
// ignoring case. A draft sent without a From address matches whichever From the server
// chose. The application compares the body, because the server wraps HTML.
func sameDraftContent(got, want mail.DraftContent) bool {
	if got.Subject() != want.Subject() ||
		!sameAddressList(got.To(), want.To()) ||
		!sameAddressList(got.Cc(), want.Cc()) ||
		!sameAddressList(got.Bcc(), want.Bcc()) {
		return false
	}
	wantFrom, ok := want.From().Get()
	if !ok {
		return true
	}
	gotFrom, ok := got.From().Get()
	return ok && strings.EqualFold(gotFrom.Value(), wantFrom.Value())
}

func sameAddressList(got, want []mail.Recipient) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !strings.EqualFold(got[i].Value(), want[i].Value()) {
			return false
		}
	}
	return true
}

type wireDraftBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

func newWireDraftBody(body mail.OutgoingBody) wireDraftBody {
	if body.IsHTML() {
		return wireDraftBody{ContentType: "HTML", Content: body.HTML()}
	}
	return wireDraftBody{ContentType: "Text", Content: body.PlainText()}
}

func encodeServerDraftCreate(operationID mail.DraftOperationID, content mail.DraftContent) ([]byte, error) {
	payload, err := json.Marshal(struct {
		Subject       string              `json:"subject"`
		Body          wireDraftBody       `json:"body"`
		To            []wireSendRecipient `json:"toRecipients"`
		Cc            []wireSendRecipient `json:"ccRecipients"`
		Bcc           []wireSendRecipient `json:"bccRecipients"`
		From          *wireSendRecipient  `json:"from,omitempty"`
		ExtendedProps []wireDraftProperty `json:"singleValueExtendedProperties"`
	}{
		Subject:       content.Subject(),
		Body:          newWireDraftBody(content.Body()),
		To:            wireSendRecipients(content.To()),
		Cc:            wireSendRecipients(content.Cc()),
		Bcc:           wireSendRecipients(content.Bcc()),
		From:          wireOptionalFrom(content.From()),
		ExtendedProps: []wireDraftProperty{{ID: transport.DraftOperationPropertyID, Value: operationID.UUID().String()}},
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// encodeServerDraftPatch encodes only the fields of updated that differ from source. An
// emptied recipient list is sent as an empty array. It reports false when nothing differs.
func encodeServerDraftPatch(source, updated mail.DraftContent) ([]byte, bool, error) {
	fields := map[string]any{}
	if source.Subject() != updated.Subject() {
		fields["subject"] = updated.Subject()
	}
	if source.Body() != updated.Body() {
		fields["body"] = newWireDraftBody(updated.Body())
	}
	if !sameRecipientList(source.To(), updated.To()) {
		fields["toRecipients"] = wireSendRecipients(updated.To())
	}
	if !sameRecipientList(source.Cc(), updated.Cc()) {
		fields["ccRecipients"] = wireSendRecipients(updated.Cc())
	}
	if !sameRecipientList(source.Bcc(), updated.Bcc()) {
		fields["bccRecipients"] = wireSendRecipients(updated.Bcc())
	}
	if from := wireOptionalFrom(updated.From()); from != nil && !sameFrom(source.From(), updated.From()) {
		fields["from"] = from
	}
	if len(fields) == 0 {
		return nil, false, nil
	}
	payload, err := json.Marshal(fields)
	if err != nil {
		return nil, false, transport.ErrInvalidRecord
	}
	return payload, true, nil
}

func sameRecipientList(a, b []mail.Recipient) bool {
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

func sameFrom(a, b shared.Option[mail.Recipient]) bool {
	left, leftOK := a.Get()
	right, rightOK := b.Get()
	return leftOK == rightOK && left.Value() == right.Value()
}
