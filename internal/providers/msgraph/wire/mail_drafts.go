package wire

import (
	"context"
	"encoding/json"
	"strings"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// wireDraftProperty is one single-value extended property of a message.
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
}

// decodedDraft is a draft read from the server with what a write needs to be
// conditional on it.
type decodedDraft struct {
	draft mail.VersionedServerDraft
	// etag is the entity tag the draft had when it was read. It is empty when Graph
	// sent none.
	etag string
	// operationTag is the operation ID the draft is tagged with, when one was echoed.
	operationTag shared.Option[string]
}

// LoadServerDraft reads one draft for editing with a single safe GET. It returns
// transport.ErrDraftNotEditable when the server copy holds more than the composer can show.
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
	read, err := message.decode(accountID)
	if err != nil {
		return decodedDraft{}, err
	}
	if read.draft.MessageID() != messageID {
		return decodedDraft{}, transport.ErrInvalidRecord
	}
	return read, nil
}

// CreateServerDraft creates one draft with a single POST /me/messages, tagged with
// operationID, and returns the draft the server confirms. The write is never retried.
// Any answer that does not prove the draft matches the request is an unknown outcome,
// because the draft may exist.
func (a *API) CreateServerDraft(
	ctx context.Context,
	accountID shared.AccountID,
	operationID mail.DraftOperationID,
	content mail.DraftContent,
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
	read, err := decodeDraftAnswer(raw, accountID)
	if err != nil {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if tag, echoed := read.operationTag.Get(); echoed && !strings.EqualFold(tag, operationID.UUID().String()) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if !sameDraftContent(read.draft.Content(), content) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	return read.draft, nil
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
	read, err := decodeDraftAnswer(page.Value[0], accountID)
	if err != nil {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	if tag, echoed := read.operationTag.Get(); !echoed || !strings.EqualFold(tag, want) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	return read.draft, nil
}

// UpdateServerDraft replaces the draft's changed fields. It reads the draft first and
// refuses with transport.ErrDraftChanged when its change key is not the one the caller
// holds. The PATCH is then conditional on the entity tag of that read, so a draft changed
// in between is refused by the server. The write is never retried.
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
	if !changed {
		return current.draft, nil
	}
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
	read, err := decodeDraftAnswer(raw, accountID)
	if err != nil || read.draft.MessageID() != source.MessageID() ||
		!sameDraftContent(read.draft.Content(), update.Updated()) {
		return mail.VersionedServerDraft{}, transport.ErrDraftSaveOutcomeUnknown
	}
	return read.draft, nil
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

func decodeDraftAnswer(raw []byte, accountID shared.AccountID) (decodedDraft, error) {
	var message wireServerDraft
	if err := json.Unmarshal(raw, &message); err != nil {
		return decodedDraft{}, transport.ErrInvalidResponse
	}
	return message.decode(accountID)
}

// decode applies the fail-closed editable-draft rules. It returns transport.ErrDraftNotEditable
// for a message that is not known to be an attachment-free draft with a plain-text or empty
// body and strictly valid addresses, and transport.ErrInvalidResponse for a record that lacks
// a required field.
func (m wireServerDraft) decode(accountID shared.AccountID) (decodedDraft, error) {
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
	if m.IsDraft == nil || !*m.IsDraft || m.HasAttachments == nil || *m.HasAttachments {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	text, ok := editableDraftText(m.Body)
	if !ok {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	content, ok := m.content(text)
	if !ok {
		return decodedDraft{}, transport.ErrDraftNotEditable
	}
	draft, err := mail.NewVersionedServerDraft(accountID, id, version, content)
	if err != nil {
		return decodedDraft{}, transport.ErrInvalidRecord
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

// editableDraftText returns the body text when the body is plain text or is HTML with no
// content. Non-empty HTML is refused so a save cannot strip its formatting.
func editableDraftText(body *wireBodyContent) (string, bool) {
	text := ""
	if body.Content != nil {
		text = *body.Content
	}
	switch strings.ToLower(*body.ContentType) {
	case "text":
		return text, true
	case "html":
		return "", strings.TrimSpace(text) == ""
	default:
		return "", false
	}
}

func (m wireServerDraft) content(text string) (mail.DraftContent, bool) {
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
	content, err := mail.NewDraftContent(to, cc, bcc, subject, mail.NewPlainTextBody(text), from)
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
// ignoring case and the body ignoring line-ending style, which servers may normalize. A
// draft sent without a From address matches whichever From the server chose.
func sameDraftContent(got, want mail.DraftContent) bool {
	if got.Subject() != want.Subject() ||
		normalizeLineEndings(got.Body().Value()) != normalizeLineEndings(want.Body().Value()) ||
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

func normalizeLineEndings(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

type wireDraftBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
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
		Body:          wireDraftBody{ContentType: "Text", Content: content.Body().Value()},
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
	if source.Body().Value() != updated.Body().Value() {
		fields["body"] = wireDraftBody{ContentType: "Text", Content: updated.Body().Value()}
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
