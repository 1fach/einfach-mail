package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

const (
	batchMaxSubrequests            = 20
	forwardTextPreferenceAppliedID = `outlook.body-content-type="text"`
)

// MessageDeltaRequest requests either an initial folder delta sync or continuation from link.
type MessageDeltaRequest struct {
	ContinueLink shared.Option[mail.DeltaLink]
}

// InitialMessageDeltaRequest starts a fresh folder message delta query.
func InitialMessageDeltaRequest() MessageDeltaRequest {
	return MessageDeltaRequest{ContinueLink: shared.None[mail.DeltaLink]()}
}

// ContinueMessageDeltaRequest resumes a folder message delta query from an opaque link.
func ContinueMessageDeltaRequest(link mail.DeltaLink) MessageDeltaRequest {
	return MessageDeltaRequest{ContinueLink: shared.Some(link)}
}

// MessageDeltaResponse is either a validated delta page or a validated 410 Gone reset link.
type MessageDeltaResponse struct {
	Page          mail.DeltaPage
	ResponseBytes int
	IsReset       bool
	ResetLink     mail.DeltaLink
}

// MarkFolderReadCounts reports the exact item breakdown of a mark-folder-read batch execution.
type MarkFolderReadCounts struct {
	Total        int
	Confirmed    int
	Failed       int
	Uncertain    int
	NotAttempted int
}

// MarkFolderReadResult carries the report and whether the caller must invalidate the access token.
type MarkFolderReadResult struct {
	NoUnread              bool
	Counts                MarkFolderReadCounts
	InvalidateAccessToken bool
}

// MessageDeltaPage fetches and decodes one page (or validated 410 reset) for folder.
func (a *API) MessageDeltaPage(
	ctx context.Context,
	folder mail.FolderReference,
	req MessageDeltaRequest,
	token *auth.AccessToken,
) (MessageDeltaResponse, error) {
	var target transport.URL
	var err error
	if link, ok := req.ContinueLink.Get(); ok {
		target, err = a.authority.OpaqueLink(link.Value())
	} else {
		target, err = a.authority.FolderMessageDeltaURL(folder.FolderID().Value())
	}
	if err != nil {
		return MessageDeltaResponse{}, err
	}

	resp, err := a.transport.GetMessageDelta(ctx, target, token)
	if err != nil {
		return MessageDeltaResponse{}, err
	}
	if resp.IsReset {
		rawLoc, ok := resp.ResetLocation.Get()
		if !ok {
			return MessageDeltaResponse{}, transport.ErrInvalidResponse
		}
		validatedReset, err := a.authority.MessageDeltaResetLink(folder.FolderID().Value(), rawLoc)
		if err != nil {
			return MessageDeltaResponse{}, err
		}
		return MessageDeltaResponse{
			IsReset:   true,
			ResetLink: mail.NewDeltaLink(validatedReset.Raw()),
		}, nil
	}

	page, err := a.DecodeMessageDeltaPage(resp.Body)
	if err != nil {
		return MessageDeltaResponse{}, err
	}
	return MessageDeltaResponse{
		Page:          page,
		ResponseBytes: len(resp.Body),
	}, nil
}

// DecodeMessageDeltaPage decodes a Graph message delta JSON page and validates its next/delta link.
func (a *API) DecodeMessageDeltaPage(raw []byte) (mail.DeltaPage, error) {
	var envelope DeltaPageEnvelope[WireMessageChange]
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Value == nil {
		return mail.DeltaPage{}, transport.ErrInvalidResponse
	}
	progress, err := a.messageDeltaProgress(envelope.NextLink, envelope.DeltaLink)
	if err != nil {
		return mail.DeltaPage{}, err
	}
	changes := make([]mail.DeltaChange, 0, len(envelope.Value))
	for _, rec := range envelope.Value {
		change, err := rec.ToDomain()
		if err != nil {
			return mail.DeltaPage{}, err
		}
		changes = append(changes, change)
	}
	return mail.NewDeltaPage(changes, progress), nil
}

func (a *API) messageDeltaProgress(nextLink, deltaLink *string) (mail.DeltaProgress, error) {
	if nextLink != nil && deltaLink == nil {
		validated, err := a.authority.OpaqueLink(*nextLink)
		if err != nil {
			return mail.DeltaProgress{}, err
		}
		return mail.NextDeltaPage(mail.NewDeltaLink(validated.Raw())), nil
	}
	if nextLink == nil && deltaLink != nil {
		validated, err := a.authority.OpaqueLink(*deltaLink)
		if err != nil {
			return mail.DeltaProgress{}, err
		}
		return mail.CompletedDeltaRound(mail.NewDeltaLink(validated.Raw())), nil
	}
	return mail.DeltaProgress{}, transport.ErrInvalidResponse
}

// FetchMessageBody fetches GET /me/messages/{id}?$select=body with ImmutableId.
func (a *API) FetchMessageBody(
	ctx context.Context,
	messageID shared.MessageID,
	token *auth.AccessToken,
) (mail.MessageBody, error) {
	target, err := a.authority.MessageBodyURL(messageID.Value())
	if err != nil {
		return mail.MessageBody{}, err
	}
	body, err := a.transport.Get(ctx, transport.ReadMessageBody, target, token)
	if err != nil {
		return mail.MessageBody{}, err
	}
	return DecodeMessageBody(body)
}

// DecodeMessageBody decodes Graph's {"body":{"contentType":"...","content":"..."}} payload.
func DecodeMessageBody(raw []byte) (mail.MessageBody, error) {
	var wire struct {
		Body *wireBodyContent `json:"body"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || wire.Body == nil || wire.Body.ContentType == nil || wire.Body.Content == nil {
		return mail.MessageBody{}, transport.ErrInvalidResponse
	}
	switch *wire.Body.ContentType {
	case "html":
		return mail.NewMessageBody(mail.BodyTypeHTML, *wire.Body.Content), nil
	case "text":
		return mail.NewMessageBody(mail.BodyTypeText, *wire.Body.Content), nil
	default:
		return mail.MessageBody{}, transport.ErrInvalidRecord
	}
}

// SetMessageReadState sends a single PATCH {"isRead":...} and confirms the echoed read state.
func (a *API) SetMessageReadState(
	ctx context.Context,
	messageID shared.MessageID,
	requested mail.ReadState,
	token *auth.AccessToken,
) (mail.ReadState, error) {
	payload, err := ReadStatePatchBody(requested)
	if err != nil {
		return 0, err
	}
	target, err := a.authority.MessageUpdateURL(messageID.Value())
	if err != nil {
		return 0, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchMessageUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return 0, err
	}
	return ConfirmReadStateResponse(body, requested)
}

// SetMessageFollowUpFlagStatus sends a single PATCH {"flag":{"flagStatus":...}} and confirms it.
func (a *API) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	messageID shared.MessageID,
	status mail.FollowUpFlagStatus,
	token *auth.AccessToken,
) (mail.FollowUpFlagStatus, error) {
	payload, err := FollowUpFlagPatchBody(status)
	if err != nil {
		return 0, err
	}
	target, err := a.authority.MessageUpdateURL(messageID.Value())
	if err != nil {
		return 0, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchMessageUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return 0, err
	}
	return ConfirmFollowUpFlagResponse(body, status)
}

// SetMessageInferenceClassification sends a single PATCH
// {"inferenceClassification":...} and confirms the echoed value.
func (a *API) SetMessageInferenceClassification(
	ctx context.Context,
	messageID shared.MessageID,
	requested mail.InferenceClassification,
	token *auth.AccessToken,
) (mail.InferenceClassification, error) {
	payload, err := InferenceClassificationPatchBody(requested)
	if err != nil {
		return 0, err
	}
	target, err := a.authority.MessageUpdateURL(messageID.Value())
	if err != nil {
		return 0, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchMessageUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return 0, err
	}
	return ConfirmInferenceClassificationResponse(body, requested)
}

// SetSenderInferenceClassificationOverride sends a single POST to
// /me/inferenceClassification/overrides and confirms the echoed rule. Graph
// answers 201 for a new rule and 200 when it updates the sender's existing one.
func (a *API) SetSenderInferenceClassificationOverride(
	ctx context.Context,
	override mail.SenderClassificationOverride,
	token *auth.AccessToken,
) (mail.InferenceClassification, error) {
	payload, err := EncodeSenderClassificationOverrideRequest(override)
	if err != nil {
		return 0, err
	}
	target, err := a.authority.InferenceClassificationOverridesURL()
	if err != nil {
		return 0, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostInferenceClassificationOverride,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return 0, err
	}
	return ConfirmSenderClassificationOverrideResponse(body, override)
}

// MoveMessage moves messageID via POST /move with Prefer: IdType="ImmutableId" and confirms
// that Graph preserved the exact immutable messageID and moved it into destination.
func (a *API) MoveMessage(
	ctx context.Context,
	messageID shared.MessageID,
	destination mail.FolderReference,
	token *auth.AccessToken,
) (shared.MessageID, error) {
	target, err := a.authority.MessageMoveURL(messageID.Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	payload, err := messageDestinationBody(destination.FolderID().Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostMessageMove,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return shared.MessageID{}, err
	}
	return ConfirmMessageMoveResponse(body, messageID, destination.FolderID().Value())
}

// CopyMessage copies messageID via POST /copy with Prefer: IdType="ImmutableId" and confirms
// that Graph created a distinct message ID inside destination.
func (a *API) CopyMessage(
	ctx context.Context,
	messageID shared.MessageID,
	destination mail.FolderReference,
	token *auth.AccessToken,
) (shared.MessageID, error) {
	target, err := a.authority.MessageCopyURL(messageID.Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	payload, err := messageDestinationBody(destination.FolderID().Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostMessageCopy,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return shared.MessageID{}, err
	}
	return ConfirmMessageCopyResponse(body, messageID, destination.FolderID().Value())
}

// PermanentDeleteMessage deletes messageID via POST /permanentDelete, which
// takes no body and answers 204. Any other success-looking answer is not a
// confirmation, so the transport reports it as an unknown outcome.
func (a *API) PermanentDeleteMessage(
	ctx context.Context,
	messageID shared.MessageID,
	token *auth.AccessToken,
) error {
	target, err := a.authority.MessagePermanentDeleteURL(messageID.Value())
	if err != nil {
		return err
	}
	_, err = a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostMessagePermanentDelete,
		URL:       target,
	}, token)
	return err
}

// JunkStatusRequest specifies the message, requested junk classification, and destination folder.
type JunkStatusRequest struct {
	MessageID   shared.MessageID
	Status      mail.JunkStatus
	Destination mail.FolderReference
}

// SetMessageJunkStatus moves a message to the resolved Junk Email or Inbox destination folder.
func (a *API) SetMessageJunkStatus(
	ctx context.Context,
	req JunkStatusRequest,
	token *auth.AccessToken,
) (shared.MessageID, error) {
	if req.Status != mail.JunkStatusJunk && req.Status != mail.JunkStatusNotJunk {
		return shared.MessageID{}, transport.ErrInvalidRecord
	}
	return a.MoveMessage(ctx, req.MessageID, req.Destination, token)
}

// SendMail submits a single POST /me/sendMail request when draft has no
// attachments, or creates a temporary draft, uploads attachments, and dispatches
// POST /me/messages/{draftId}/send once when attachments are present.
func (a *API) SendMail(ctx context.Context, draft mail.Draft, token *auth.AccessToken) error {
	if attachments := draft.Attachments(); len(attachments) > 0 {
		return a.sendMailWithAttachments(ctx, draft, attachments, token)
	}
	target, err := a.authority.MailSendURL()
	if err != nil {
		return err
	}
	payload, err := EncodeSendMailRequest(draft)
	if err != nil {
		return err
	}
	return a.transport.PostMail(ctx, target, token, payload)
}

// ReplyToMessage submits a single POST /me/messages/{id}/reply request.
func (a *API) ReplyToMessage(ctx context.Context, draft mail.ReplyDraft, token *auth.AccessToken) error {
	target, err := a.authority.MessageReplyURL(draft.Source().MessageID().Value())
	if err != nil {
		return err
	}
	payload, err := encodeReplyBody(draft.OutgoingBody(), draft.From())
	if err != nil {
		return err
	}
	return a.transport.PostMail(ctx, target, token, payload)
}

// CreateReplyAllDraft creates a reply-all draft via POST /createReplyAll.
func (a *API) CreateReplyAllDraft(
	ctx context.Context,
	draft mail.ReplyAllDraft,
	token *auth.AccessToken,
) (shared.MessageID, error) {
	target, err := a.authority.MessageCreateReplyAllURL(draft.Source().MessageID().Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	payload, err := encodeReplyBody(draft.OutgoingBody(), draft.From())
	if err != nil {
		return shared.MessageID{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostReplyAllDraftCreate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return shared.MessageID{}, err
	}
	return confirmCreatedDraft(body)
}

// ReadReplyContext reads the source's addressing headers with one safe GET and
// verifies the response is for the requested message. Graph's createForward
// carries attachments server-side, so no omission is ever reported.
func (a *API) ReadReplyContext(
	ctx context.Context,
	source mail.ReplySource,
	token *auth.AccessToken,
) (mail.ReplyContext, error) {
	target, err := a.authority.MessageReplyContextURL(source.MessageID().Value())
	if err != nil {
		return mail.ReplyContext{}, err
	}
	raw, err := a.transport.Get(ctx, transport.ReadReplyContext, target, token)
	if err != nil {
		return mail.ReplyContext{}, err
	}
	return DecodeReplyContext(raw, source.MessageID())
}

// SetReplyAllDraftRecipients makes the draft's To and Cc exactly recipients
// with one PATCH /v1.0/me/messages/{draftID} and no retry, per Microsoft's
// message update API. Both arrays are always sent, so an empty Cc clears the
// recipients createReplyAll expanded on its own. It returns nil only when the
// echoed toRecipients and ccRecipients are the same sets, ignoring case and order.
func (a *API) SetReplyAllDraftRecipients(
	ctx context.Context,
	draftID shared.MessageID,
	recipients mail.ReplyAllRecipients,
	token *auth.AccessToken,
) error {
	target, err := a.authority.MessageUpdateURL(draftID.Value())
	if err != nil {
		return err
	}
	payload, err := encodeDraftRecipientsPatch(recipients)
	if err != nil {
		return err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchMessageUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return err
	}
	return confirmDraftRecipients(body, recipients)
}

// ReadForwardSourceText fetches the forward source with plain-text preference and verifies
// Preference-Applied confirmation, exact message ID, and contentType == "text".
func (a *API) ReadForwardSourceText(
	ctx context.Context,
	source mail.ReplySource,
	token *auth.AccessToken,
) (mail.ForwardSourceText, error) {
	target, err := a.authority.MessageForwardSourceURL(source.MessageID().Value())
	if err != nil {
		return mail.ForwardSourceText{}, err
	}
	resp, err := a.transport.GetForwardSource(ctx, target, token)
	if err != nil {
		return mail.ForwardSourceText{}, err
	}
	if !transport.PreferenceAppliedContains(resp.PreferenceApplied, forwardTextPreferenceAppliedID) {
		return mail.ForwardSourceText{}, transport.ErrInvalidResponse
	}
	return DecodeForwardSourceText(resp.Body, source.MessageID())
}

// CreateForwardDraft creates a forward draft via POST /createForward.
func (a *API) CreateForwardDraft(
	ctx context.Context,
	submission mail.ForwardSubmission,
	token *auth.AccessToken,
) (shared.MessageID, error) {
	target, err := a.authority.MessageCreateForwardURL(submission.Source().MessageID().Value())
	if err != nil {
		return shared.MessageID{}, err
	}
	payload, err := EncodeForwardDraftRequest(submission)
	if err != nil {
		return shared.MessageID{}, err
	}
	body, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostForwardDraftCreate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return shared.MessageID{}, err
	}
	return confirmCreatedDraft(body)
}

// SendDraft dispatches a previously created draft via POST /me/messages/{id}/send.
func (a *API) SendDraft(
	ctx context.Context,
	draftID shared.MessageID,
	token *auth.AccessToken,
) error {
	target, err := a.authority.MessageSendDraftURL(draftID.Value())
	if err != nil {
		return err
	}
	return a.transport.SendDraft(ctx, target, token)
}

// MarkFolderRead scans unread messages, refuses read-receipt risk, and submits <=20-item $batch PATCHes.
func (a *API) MarkFolderRead(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) (MarkFolderReadResult, error) {
	unreadIDs, err := a.collectUnreadMessageIDs(ctx, folder, token)
	if err != nil {
		return MarkFolderReadResult{}, err
	}
	if len(unreadIDs) == 0 {
		return MarkFolderReadResult{NoUnread: true}, nil
	}
	return a.submitFolderReadBatches(ctx, unreadIDs, token)
}

func (a *API) submitFolderReadBatches(
	ctx context.Context,
	unreadIDs []shared.MessageID,
	token *auth.AccessToken,
) (MarkFolderReadResult, error) {
	batchURL, err := a.authority.BatchURL()
	if err != nil {
		return MarkFolderReadResult{}, err
	}

	// Every batch is built before the first dispatch so a construction error is
	// always pre-dispatch and cannot hide counts from an already-sent batch.
	batches, err := buildFolderReadBatches(a.authority, unreadIDs)
	if err != nil {
		return MarkFolderReadResult{}, err
	}

	progress := folderReadProgress{total: len(unreadIDs)}
	for _, batch := range batches {
		keepGoing, err := a.dispatchBatch(ctx, batchDispatchInput{
			op:       markFolderReadBatch,
			batch:    batch,
			batchURL: batchURL,
			token:    token,
			progress: &progress,
		})
		if err != nil {
			return MarkFolderReadResult{}, err
		}
		if !keepGoing {
			break
		}
	}
	return progress.toResult(), nil
}

func (a *API) collectUnreadMessageIDs(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) ([]shared.MessageID, error) {
	traversal := newPageTraversal(a, transport.ReadUnreadMessages, token)
	target, err := a.authority.FolderUnreadMessagesURL(folder.FolderID().Value())
	if err != nil {
		return nil, err
	}
	rawMsgs, err := collectPages(ctx, traversal, target, func(m wireUnreadMessage) (wireUnreadMessage, error) {
		return m, nil
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(rawMsgs))
	ids := make([]shared.MessageID, 0, len(rawMsgs))
	for _, m := range rawMsgs {
		if m.ID == nil {
			return nil, transport.ErrInvalidRecord
		}
		id, err := shared.NewMessageID(*m.ID)
		if err != nil {
			return nil, transport.ErrInvalidRecord
		}
		if _, dup := seen[id.Value()]; dup {
			return nil, transport.ErrInvalidResponse
		}
		seen[id.Value()] = struct{}{}
		// Only proceed when isReadReceiptRequested is explicitly boolean false.
		requested, ok := m.IsReadReceiptRequested.Get()
		if !ok || requested {
			return nil, transport.ErrReadReceiptRisk
		}
		ids = append(ids, id)
	}
	return ids, nil
}

type folderReadProgress struct {
	total                 int
	confirmed             int
	failed                int
	uncertain             int
	attempted             int
	invalidateAccessToken bool
}

func (p *folderReadProgress) recordUncertain(count int) {
	p.attempted += count
	p.uncertain += count
}

func (p *folderReadProgress) toResult() MarkFolderReadResult {
	notAttempted := max(0, p.total-p.attempted)
	return MarkFolderReadResult{
		Counts: MarkFolderReadCounts{
			Total:        p.total,
			Confirmed:    p.confirmed,
			Failed:       p.failed,
			Uncertain:    p.uncertain,
			NotAttempted: notAttempted,
		},
		InvalidateAccessToken: p.invalidateAccessToken,
	}
}

type folderReadBatch struct {
	size   int
	body   []byte
	reqIDs []string
}

// batchOperation names one kind of $batch: how the transport sends it, which
// errors mean its outcome is unknown, and how one sub-response reads.
type batchOperation struct {
	post              transport.PostJSONOperation
	unknown           error
	unknownInvalidate error
	classify          func(status int, body json.RawMessage) FolderReadItemOutcome
}

var markFolderReadBatch = batchOperation{
	post:              transport.PostFolderReadBatch,
	unknown:           transport.ErrFolderReadBatchOutcomeUnknown,
	unknownInvalidate: transport.ErrFolderReadBatchOutcomeUnknownInvalidateAccessToken,
	classify:          classifyFolderReadSubresponse,
}

type batchDispatchInput struct {
	op       batchOperation
	batch    folderReadBatch
	batchURL transport.URL
	token    *auth.AccessToken
	progress *folderReadProgress
}

// dispatchBatch sends one batch exactly once and records each sub-response in
// progress. It reports whether the next batch may follow: only a batch every
// sub-request of which was confirmed lets the run go on. A transport failure
// before anything was attempted is returned, so that no write is reported as
// possibly sent.
func (a *API) dispatchBatch(
	ctx context.Context,
	in batchDispatchInput,
) (bool, error) {
	respBody, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: in.op.post,
		URL:       in.batchURL,
		Body:      in.batch.body,
	}, in.token)
	if err != nil {
		if errors.Is(err, in.op.unknownInvalidate) {
			in.progress.invalidateAccessToken = true
			in.progress.recordUncertain(in.batch.size)
			return false, nil
		}
		if errors.Is(err, in.op.unknown) {
			in.progress.recordUncertain(in.batch.size)
			return false, nil
		}
		if in.progress.attempted == 0 {
			return false, err
		}
		return false, nil
	}

	responses, err := parseBatchResponses(respBody, in.batch.reqIDs)
	if err != nil {
		in.progress.recordUncertain(in.batch.size)
		return false, nil
	}
	in.progress.attempted += len(responses)
	for _, sub := range responses {
		outcome := in.op.classify(sub.status, sub.body)
		switch outcome {
		case FolderReadItemConfirmed:
			in.progress.confirmed++
		case FolderReadItemFailed:
			in.progress.failed++
		default:
			in.progress.uncertain++
		}
	}
	return in.progress.failed == 0 && in.progress.uncertain == 0, nil
}

// FolderReadItemOutcome classifies one subresponse in a Graph $batch call: the
// request was confirmed, definitely refused, or may have run.
type FolderReadItemOutcome int

const (
	FolderReadItemConfirmed FolderReadItemOutcome = iota + 1
	FolderReadItemFailed
	FolderReadItemUncertain
)

func buildFolderReadBatches(authority transport.Authority, ids []shared.MessageID) ([]folderReadBatch, error) {
	return buildBatches(ids, func(chunk []shared.MessageID) ([]byte, []string, error) {
		return buildFolderReadBatchBody(authority, chunk)
	})
}

// buildBatches splits ids into batches of at most batchMaxSubrequests, the
// $batch limit, and builds every body before returning, so that a failure here
// precedes any dispatch.
func buildBatches(
	ids []shared.MessageID,
	buildBody func(chunk []shared.MessageID) ([]byte, []string, error),
) ([]folderReadBatch, error) {
	batches := make([]folderReadBatch, 0, (len(ids)+batchMaxSubrequests-1)/batchMaxSubrequests)
	for start := 0; start < len(ids); start += batchMaxSubrequests {
		chunk := ids[start:min(start+batchMaxSubrequests, len(ids))]
		body, reqIDs, err := buildBody(chunk)
		if err != nil {
			return nil, err
		}
		batches = append(batches, folderReadBatch{size: len(chunk), body: body, reqIDs: reqIDs})
	}
	return batches, nil
}

func buildFolderReadBatchBody(authority transport.Authority, ids []shared.MessageID) ([]byte, []string, error) {
	type patchBody struct {
		IsRead bool `json:"isRead"`
	}
	type subHeaders struct {
		ContentType string `json:"Content-Type"`
	}
	type subReq struct {
		ID      string     `json:"id"`
		Method  string     `json:"method"`
		URL     string     `json:"url"`
		Headers subHeaders `json:"headers"`
		Body    patchBody  `json:"body"`
	}
	reqs := make([]subReq, 0, len(ids))
	reqIDs := make([]string, 0, len(ids))
	for i, id := range ids {
		relURL, err := authority.MessageBatchUpdatePath(id.Value())
		if err != nil {
			return nil, nil, err
		}
		rid := strconv.Itoa(i + 1)
		reqIDs = append(reqIDs, rid)
		reqs = append(reqs, subReq{
			ID:      rid,
			Method:  "PATCH",
			URL:     relURL,
			Headers: subHeaders{ContentType: "application/json"},
			Body:    patchBody{IsRead: true},
		})
	}
	payload, err := json.Marshal(struct {
		Requests []subReq `json:"requests"`
	}{Requests: reqs})
	if err != nil {
		return nil, nil, transport.ErrInvalidRecord
	}
	return payload, reqIDs, nil
}

// ParseFolderReadBatchOutcomes validates and classifies every subresponse in a $batch response.
func ParseFolderReadBatchOutcomes(raw []byte, requestIDs []string) ([]FolderReadItemOutcome, error) {
	responses, err := parseBatchResponses(raw, requestIDs)
	if err != nil {
		return nil, err
	}
	ordered := make([]FolderReadItemOutcome, 0, len(responses))
	for _, sub := range responses {
		ordered = append(ordered, classifyFolderReadSubresponse(sub.status, sub.body))
	}
	return ordered, nil
}

type batchSubresponse struct {
	status int
	body   json.RawMessage
}

// parseBatchResponses returns the sub-responses of a $batch answer in request
// order. The answer is untrusted: it must hold exactly one response for each
// request id and no other.
func parseBatchResponses(raw []byte, requestIDs []string) ([]batchSubresponse, error) {
	var resp struct {
		Responses []struct {
			ID     string          `json:"id"`
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		} `json:"responses"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || len(resp.Responses) != len(requestIDs) {
		return nil, transport.ErrInvalidResponse
	}
	expectedSet := make(map[string]struct{}, len(requestIDs))
	for _, id := range requestIDs {
		expectedSet[id] = struct{}{}
	}
	byID := make(map[string]batchSubresponse, len(requestIDs))
	for _, sub := range resp.Responses {
		if _, ok := expectedSet[sub.ID]; !ok {
			return nil, transport.ErrInvalidResponse
		}
		if _, dup := byID[sub.ID]; dup {
			return nil, transport.ErrInvalidResponse
		}
		byID[sub.ID] = batchSubresponse{status: sub.Status, body: sub.Body}
	}
	ordered := make([]batchSubresponse, 0, len(requestIDs))
	for _, id := range requestIDs {
		sub, ok := byID[id]
		if !ok {
			return nil, transport.ErrInvalidResponse
		}
		ordered = append(ordered, sub)
	}
	return ordered, nil
}

func classifyFolderReadSubresponse(status int, body json.RawMessage) FolderReadItemOutcome {
	if status == 200 {
		var parsed struct {
			IsRead *bool `json:"isRead"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.IsRead != nil && *parsed.IsRead {
			return FolderReadItemConfirmed
		}
		return FolderReadItemUncertain
	}
	if status >= 400 && status <= 499 {
		return FolderReadItemFailed
	}
	return FolderReadItemUncertain
}

type wireUnreadMessage struct {
	ID                     *string     `json:"id"`
	IsReadReceiptRequested Field[bool] `json:"isReadReceiptRequested"`
}

// WireEmailAddress models Graph's emailAddress object.
type WireEmailAddress struct {
	Address *string `json:"address"`
	Name    *string `json:"name"`
}

// WireRecipient models Graph's recipient object.
type WireRecipient struct {
	EmailAddress *WireEmailAddress `json:"emailAddress"`
}

// ToMailbox maps a Graph recipient to a validated domain mail.Mailbox.
func (r WireRecipient) ToMailbox() (mail.Mailbox, error) {
	if r.EmailAddress == nil || r.EmailAddress.Address == nil {
		return mail.Mailbox{}, transport.ErrInvalidRecord
	}
	nameOpt := shared.None[string]()
	if r.EmailAddress.Name != nil {
		nameOpt = shared.Some(*r.EmailAddress.Name)
	}
	mb, err := mail.NewMailbox(*r.EmailAddress.Address, nameOpt)
	if err != nil {
		return mail.Mailbox{}, transport.ErrInvalidRecord
	}
	return mb, nil
}

// WireFollowUpFlag models Graph's followupFlag object.
type WireFollowUpFlag struct {
	FlagStatus *string `json:"flagStatus"`
}

// WireMessageChange models a sparse Graph message delta record.
type WireMessageChange struct {
	ID               *string                 `json:"id"`
	Subject          Field[string]           `json:"subject"`
	From             Field[WireRecipient]    `json:"from"`
	Sender           Field[WireRecipient]    `json:"sender"`
	ReceivedDateTime Field[string]           `json:"receivedDateTime"`
	IsRead           Field[bool]             `json:"isRead"`
	Flag             Field[WireFollowUpFlag] `json:"flag"`
	BodyPreview      Field[string]           `json:"bodyPreview"`
	// HasAttachments stays raw so a value that is not a JSON boolean can
	// become "unknown" instead of failing the whole page.
	HasAttachments Field[json.RawMessage] `json:"hasAttachments"`
	// Importance stays raw for the same reason: a value that is not a known
	// importance name becomes "unknown" instead of failing the page.
	Importance Field[json.RawMessage] `json:"importance"`
	// InferenceClassification stays raw for the same reason: a value that is
	// neither focused nor other becomes "unknown" instead of failing the page.
	InferenceClassification Field[json.RawMessage] `json:"inferenceClassification"`
	// Categories stays raw so a list that is not an array of valid names
	// becomes "unknown" instead of failing the page.
	Categories Field[json.RawMessage] `json:"categories"`
	// IsDraft stays raw so a value that is not a JSON boolean becomes "unknown"
	// instead of failing the page, and is never read as a draft.
	IsDraft Field[json.RawMessage] `json:"isDraft"`
	Removed *Removed               `json:"@removed"`
}

// ToDomain maps a sparse Graph message delta record into a domain mail.DeltaChange,
// preserving the distinction between omitted fields and explicit JSON nulls.
func (c WireMessageChange) ToDomain() (mail.DeltaChange, error) {
	if c.ID == nil {
		return mail.DeltaChange{}, transport.ErrInvalidRecord
	}
	id, err := shared.NewMessageID(*c.ID)
	if err != nil {
		return mail.DeltaChange{}, transport.ErrInvalidRecord
	}
	if c.Removed != nil {
		return mail.NewRemovedChange(id), nil
	}

	var patch mail.MessageMetadataPatch
	if err := applyNullableMailFields(c, &patch); err != nil {
		return mail.DeltaChange{}, err
	}
	if err := applyRequiredMailFields(c, &patch); err != nil {
		return mail.DeltaChange{}, err
	}
	if err := applyFollowUpFlagField(c.Flag, &patch); err != nil {
		return mail.DeltaChange{}, err
	}
	applyPreviewField(c.BodyPreview, &patch)
	applyHasAttachmentsField(c.HasAttachments, &patch)
	applyImportanceField(c.Importance, &patch)
	applyInferenceClassificationField(c.InferenceClassification, &patch)
	applyCategoriesField(c.Categories, &patch)
	applyIsDraftField(c.IsDraft, &patch)
	return mail.NewUpsertChange(id, patch), nil
}

func applyNullableMailFields(c WireMessageChange, patch *mail.MessageMetadataPatch) error {
	switch c.Subject.State {
	case FieldNull:
		patch.SetSubject(shared.None[string]())
	case FieldValue:
		patch.SetSubject(shared.Some(c.Subject.Value))
	}
	switch c.From.State {
	case FieldNull:
		patch.SetFrom(shared.None[mail.Mailbox]())
	case FieldValue:
		mb, err := c.From.Value.ToMailbox()
		if err != nil {
			return err
		}
		patch.SetFrom(shared.Some(mb))
	}
	switch c.Sender.State {
	case FieldNull:
		patch.SetSender(shared.None[mail.Mailbox]())
	case FieldValue:
		mb, err := c.Sender.Value.ToMailbox()
		if err != nil {
			return err
		}
		patch.SetSender(shared.Some(mb))
	}
	return nil
}

// applyRequiredMailFields applies receivedDateTime and isRead when present and non-null.
// Explicit JSON nulls leave the sparse patch fields unset because Graph delta responses
// can emit "isRead": null or "receivedDateTime": null on incomplete/non-mail records;
// CompleteMessage skips uncached incomplete records instead of aborting folder sync.
func applyRequiredMailFields(c WireMessageChange, patch *mail.MessageMetadataPatch) error {
	if c.ReceivedDateTime.State == FieldValue {
		parsed, err := time.Parse(time.RFC3339Nano, c.ReceivedDateTime.Value)
		if err != nil {
			return transport.ErrInvalidRecord
		}
		patch.SetReceivedAt(parsed.UTC())
	}
	if c.IsRead.State == FieldValue {
		if c.IsRead.Value {
			patch.SetReadState(mail.ReadStateRead)
		} else {
			patch.SetReadState(mail.ReadStateUnread)
		}
	}
	return nil
}

func applyFollowUpFlagField(flag Field[WireFollowUpFlag], patch *mail.MessageMetadataPatch) error {
	switch flag.State {
	case FieldNull:
		patch.SetFollowUpFlagStatus(shared.None[mail.FollowUpFlagStatus]())
	case FieldValue:
		if flag.Value.FlagStatus == nil {
			patch.SetFollowUpFlagStatus(shared.None[mail.FollowUpFlagStatus]())
			return nil
		}
		status, err := parseFollowUpFlagStatus(*flag.Value.FlagStatus)
		if err != nil {
			return err
		}
		patch.SetFollowUpFlagStatus(shared.Some(status))
	}
	return nil
}

func applyPreviewField(preview Field[string], patch *mail.MessageMetadataPatch) {
	switch preview.State {
	case FieldNull:
		patch.SetPreview(shared.None[mail.Preview]())
	case FieldValue:
		if p, ok := mail.PreviewFromUntrusted(preview.Value); ok {
			patch.SetPreview(shared.Some(p))
		} else {
			patch.SetPreview(shared.None[mail.Preview]())
		}
	}
}

// applyHasAttachmentsField leaves the flag unchanged when Graph omits it. Only
// the JSON literals true and false are known; null or any other value makes
// the flag unknown and never true.
func applyHasAttachmentsField(hasAttachments Field[json.RawMessage], patch *mail.MessageMetadataPatch) {
	if hasAttachments.State == FieldMissing {
		return
	}
	switch string(bytes.TrimSpace(hasAttachments.Value)) {
	case "true":
		patch.SetHasAttachments(shared.Some(true))
	case "false":
		patch.SetHasAttachments(shared.Some(false))
	default:
		patch.SetHasAttachments(shared.None[bool]())
	}
}

// applyIsDraftField leaves the flag unchanged when Graph omits it. Only the JSON
// literals true and false are known; null or any other value makes the flag
// unknown and never true.
func applyIsDraftField(isDraft Field[json.RawMessage], patch *mail.MessageMetadataPatch) {
	if isDraft.State == FieldMissing {
		return
	}
	switch string(bytes.TrimSpace(isDraft.Value)) {
	case "true":
		patch.SetIsDraft(shared.Some(true))
	case "false":
		patch.SetIsDraft(shared.Some(false))
	default:
		patch.SetIsDraft(shared.None[bool]())
	}
}

// applyImportanceField leaves the importance unchanged when Graph omits it.
// Only a JSON string that names a level is known; null or any other value makes
// the importance unknown and never high.
func applyImportanceField(importance Field[json.RawMessage], patch *mail.MessageMetadataPatch) {
	if importance.State == FieldMissing {
		return
	}
	var name string
	if err := json.Unmarshal(importance.Value, &name); err == nil {
		if level, ok := mail.ParseImportance(name); ok {
			patch.SetImportance(shared.Some(level))
			return
		}
	}
	patch.SetImportance(shared.None[mail.Importance]())
}

// applyInferenceClassificationField leaves the classification unchanged when
// Graph omits it. Only a JSON string that is focused or other is known; null or
// any other value makes it unknown and never focused.
func applyInferenceClassificationField(classification Field[json.RawMessage], patch *mail.MessageMetadataPatch) {
	if classification.State == FieldMissing {
		return
	}
	var name string
	if err := json.Unmarshal(classification.Value, &name); err == nil {
		if value, ok := mail.ParseInferenceClassification(name); ok {
			patch.SetInferenceClassification(shared.Some(value))
			return
		}
	}
	patch.SetInferenceClassification(shared.None[mail.InferenceClassification]())
}

func parseFollowUpFlagStatus(raw string) (mail.FollowUpFlagStatus, error) {
	switch raw {
	case "notFlagged":
		return mail.FollowUpNotFlagged, nil
	case "flagged":
		return mail.FollowUpFlagged, nil
	case "complete":
		return mail.FollowUpComplete, nil
	default:
		return 0, transport.ErrInvalidRecord
	}
}

// ReadStatePatchBody encodes the PATCH body for updating message read state.
func ReadStatePatchBody(state mail.ReadState) ([]byte, error) {
	switch state {
	case mail.ReadStateRead:
		return []byte(`{"isRead":true}`), nil
	case mail.ReadStateUnread:
		return []byte(`{"isRead":false}`), nil
	default:
		return nil, transport.ErrInvalidRecord
	}
}

// ConfirmReadStateResponse verifies Graph's PATCH response echoes requested read state.
func ConfirmReadStateResponse(raw []byte, requested mail.ReadState) (mail.ReadState, error) {
	var resp struct {
		IsRead *bool `json:"isRead"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.IsRead == nil {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	confirmed := mail.ReadStateUnread
	if *resp.IsRead {
		confirmed = mail.ReadStateRead
	}
	if confirmed != requested {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	return confirmed, nil
}

// InferenceClassificationPatchBody encodes the PATCH body for moving a message
// to Focused or Other.
func InferenceClassificationPatchBody(classification mail.InferenceClassification) ([]byte, error) {
	switch classification {
	case mail.InferenceClassificationFocused:
		return []byte(`{"inferenceClassification":"focused"}`), nil
	case mail.InferenceClassificationOther:
		return []byte(`{"inferenceClassification":"other"}`), nil
	default:
		return nil, transport.ErrInvalidRecord
	}
}

// ConfirmInferenceClassificationResponse verifies Graph's PATCH response echoes
// the requested classification.
func ConfirmInferenceClassificationResponse(
	raw []byte,
	requested mail.InferenceClassification,
) (mail.InferenceClassification, error) {
	var resp struct {
		InferenceClassification *string `json:"inferenceClassification"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.InferenceClassification == nil {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	confirmed, ok := mail.ParseInferenceClassification(*resp.InferenceClassification)
	if !ok || confirmed != requested {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	return confirmed, nil
}

// EncodeSenderClassificationOverrideRequest encodes the POST body of a sender
// classification rule. The name is left out when the override has none.
func EncodeSenderClassificationOverrideRequest(override mail.SenderClassificationOverride) ([]byte, error) {
	if !override.ClassifyAs().Valid() || override.Sender().Value() == "" {
		return nil, transport.ErrInvalidRecord
	}
	type senderAddress struct {
		Address string  `json:"address"`
		Name    *string `json:"name,omitempty"`
	}
	request := struct {
		ClassifyAs         string        `json:"classifyAs"`
		SenderEmailAddress senderAddress `json:"senderEmailAddress"`
	}{
		ClassifyAs:         strings.ToLower(override.ClassifyAs().String()),
		SenderEmailAddress: senderAddress{Address: override.Sender().Value()},
	}
	if name, ok := override.DisplayName().Get(); ok {
		request.SenderEmailAddress.Name = &name
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// ConfirmSenderClassificationOverrideResponse verifies Graph echoes the rule it
// saved: the requested classification for the requested sender. The address
// compares without case. Anything else is an unknown outcome, because the rule
// may exist for another sender or view.
func ConfirmSenderClassificationOverrideResponse(
	raw []byte,
	override mail.SenderClassificationOverride,
) (mail.InferenceClassification, error) {
	var resp struct {
		ClassifyAs         *string `json:"classifyAs"`
		SenderEmailAddress *struct {
			Address *string `json:"address"`
		} `json:"senderEmailAddress"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil ||
		resp.ClassifyAs == nil || resp.SenderEmailAddress == nil || resp.SenderEmailAddress.Address == nil {
		return 0, transport.ErrSenderClassificationOutcomeUnknown
	}
	confirmed, ok := mail.ParseInferenceClassification(*resp.ClassifyAs)
	if !ok || confirmed != override.ClassifyAs() ||
		!strings.EqualFold(*resp.SenderEmailAddress.Address, override.Sender().Value()) {
		return 0, transport.ErrSenderClassificationOutcomeUnknown
	}
	return confirmed, nil
}

// FollowUpFlagPatchBody encodes the PATCH body for updating message follow-up flag status.
func FollowUpFlagPatchBody(status mail.FollowUpFlagStatus) ([]byte, error) {
	switch status {
	case mail.FollowUpNotFlagged:
		return []byte(`{"flag":{"flagStatus":"notFlagged"}}`), nil
	case mail.FollowUpFlagged:
		return []byte(`{"flag":{"flagStatus":"flagged"}}`), nil
	case mail.FollowUpComplete:
		return []byte(`{"flag":{"flagStatus":"complete"}}`), nil
	default:
		return nil, transport.ErrInvalidRecord
	}
}

// ConfirmFollowUpFlagResponse verifies Graph's PATCH response echoes requested flag status.
func ConfirmFollowUpFlagResponse(raw []byte, requested mail.FollowUpFlagStatus) (mail.FollowUpFlagStatus, error) {
	var resp struct {
		Flag *WireFollowUpFlag `json:"flag"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Flag == nil || resp.Flag.FlagStatus == nil {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	confirmed, err := parseFollowUpFlagStatus(*resp.Flag.FlagStatus)
	if err != nil || confirmed != requested {
		return 0, transport.ErrMessageUpdateOutcomeUnknown
	}
	return confirmed, nil
}

func messageDestinationBody(destinationID string) ([]byte, error) {
	payload, err := json.Marshal(struct {
		DestinationID string `json:"destinationId"`
	}{DestinationID: destinationID})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// ConfirmMessageMoveResponse verifies that Graph honored ImmutableId (exact same message ID)
// and moved the message into requestedDestinationID.
func ConfirmMessageMoveResponse(
	raw []byte,
	requestedMessageID shared.MessageID,
	requestedDestinationID string,
) (shared.MessageID, error) {
	var moved struct {
		ID             *string `json:"id"`
		ParentFolderID *string `json:"parentFolderId"`
	}
	if err := json.Unmarshal(raw, &moved); err != nil || moved.ID == nil || moved.ParentFolderID == nil {
		return shared.MessageID{}, transport.ErrMessageMoveOutcomeUnknown
	}
	if *moved.ID != requestedMessageID.Value() || *moved.ParentFolderID != requestedDestinationID {
		return shared.MessageID{}, transport.ErrMessageMoveOutcomeUnknown
	}
	return requestedMessageID, nil
}

// ConfirmMessageCopyResponse verifies Graph returned a distinct valid message ID in destination.
func ConfirmMessageCopyResponse(
	raw []byte,
	requestedMessageID shared.MessageID,
	requestedDestinationID string,
) (shared.MessageID, error) {
	var copied struct {
		ID             *string `json:"id"`
		ParentFolderID *string `json:"parentFolderId"`
	}
	if err := json.Unmarshal(raw, &copied); err != nil || copied.ID == nil || copied.ParentFolderID == nil {
		return shared.MessageID{}, transport.ErrMessageCopyOutcomeUnknown
	}
	copiedID, err := shared.NewMessageID(*copied.ID)
	if err != nil || copiedID.Value() == requestedMessageID.Value() || *copied.ParentFolderID != requestedDestinationID {
		return shared.MessageID{}, transport.ErrMessageCopyOutcomeUnknown
	}
	return copiedID, nil
}

type wireSendBody struct {
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
}

// wireSendBodyFor encodes an outgoing body as Graph's "HTML" content type for
// a sanitized HTML body and "Text" for plain text.
func wireSendBodyFor(body mail.OutgoingBody) wireSendBody {
	if body.IsHTML() {
		return wireSendBody{ContentType: "HTML", Content: body.HTML()}
	}
	return wireSendBody{ContentType: "Text", Content: body.PlainText()}
}

type wireSendAddress struct {
	Address string `json:"address"`
}

type wireSendRecipient struct {
	EmailAddress wireSendAddress `json:"emailAddress"`
}

// wireOptionalFrom returns the message's "from" value, or nil so omitempty
// leaves the key out and Graph sends from the account's primary address.
func wireOptionalFrom(from shared.Option[mail.Recipient]) *wireSendRecipient {
	sender, ok := from.Get()
	if !ok {
		return nil
	}
	return &wireSendRecipient{EmailAddress: wireSendAddress{Address: sender.Value()}}
}

// EncodeSendMailRequest encodes a /me/sendMail payload saving to Sent Items.
func EncodeSendMailRequest(draft mail.Draft) ([]byte, error) {
	type sendMsg struct {
		Subject      string              `json:"subject"`
		Body         wireSendBody        `json:"body"`
		ToRecipients []wireSendRecipient `json:"toRecipients"`
		From         *wireSendRecipient  `json:"from,omitempty"`
	}
	payload, err := json.Marshal(struct {
		Message         sendMsg `json:"message"`
		SaveToSentItems bool    `json:"saveToSentItems"`
	}{
		Message: sendMsg{
			Subject: draft.Subject().Value(),
			Body:    wireSendBodyFor(draft.OutgoingBody()),
			ToRecipients: []wireSendRecipient{
				{EmailAddress: wireSendAddress{Address: draft.Recipient().Value()}},
			},
			From: wireOptionalFrom(draft.From()),
		},
		SaveToSentItems: true,
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

func encodeReplyBody(body mail.OutgoingBody, from shared.Option[mail.Recipient]) ([]byte, error) {
	type replyMsg struct {
		Body wireSendBody       `json:"body"`
		From *wireSendRecipient `json:"from,omitempty"`
	}
	payload, err := json.Marshal(struct {
		Message replyMsg `json:"message"`
	}{
		Message: replyMsg{
			Body: wireSendBodyFor(body),
			From: wireOptionalFrom(from),
		},
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// EncodeForwardDraftRequest encodes a /createForward payload with the complete composed body and recipients.
func EncodeForwardDraftRequest(submission mail.ForwardSubmission) ([]byte, error) {
	recipients := submission.Recipients().List()
	wireRecips := make([]wireSendRecipient, 0, len(recipients))
	for _, r := range recipients {
		wireRecips = append(wireRecips, wireSendRecipient{
			EmailAddress: wireSendAddress{Address: r.Value()},
		})
	}
	type forwardMsg struct {
		Body         wireSendBody        `json:"body"`
		ToRecipients []wireSendRecipient `json:"toRecipients"`
		From         *wireSendRecipient  `json:"from,omitempty"`
	}
	payload, err := json.Marshal(struct {
		Message forwardMsg `json:"message"`
	}{
		Message: forwardMsg{
			Body:         wireSendBodyFor(submission.OutgoingBody()),
			ToRecipients: wireRecips,
			From:         wireOptionalFrom(submission.From()),
		},
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

func confirmCreatedDraft(raw []byte) (shared.MessageID, error) {
	var created struct {
		ID *string `json:"id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == nil {
		return shared.MessageID{}, transport.ErrSendOutcomeUnknown
	}
	id, err := shared.NewMessageID(*created.ID)
	if err != nil {
		return shared.MessageID{}, transport.ErrSendOutcomeUnknown
	}
	return id, nil
}

type wireBodyContent struct {
	ContentType *string `json:"contentType"`
	Content     *string `json:"content"`
}

// DecodeForwardSourceText decodes a Graph forward source response and checks exact ID and text body.
func DecodeForwardSourceText(raw []byte, expectedID shared.MessageID) (mail.ForwardSourceText, error) {
	var src struct {
		ID           *string          `json:"id"`
		From         *WireRecipient   `json:"from"`
		ToRecipients []WireRecipient  `json:"toRecipients"`
		CcRecipients []WireRecipient  `json:"ccRecipients"`
		Subject      *string          `json:"subject"`
		SentDateTime *string          `json:"sentDateTime"`
		Body         *wireBodyContent `json:"body"`
	}
	if err := json.Unmarshal(raw, &src); err != nil || src.ID == nil || src.Body == nil || src.Body.ContentType == nil || src.Body.Content == nil {
		return mail.ForwardSourceText{}, transport.ErrInvalidResponse
	}
	if *src.ID != expectedID.Value() || *src.Body.ContentType != "text" {
		return mail.ForwardSourceText{}, transport.ErrInvalidRecord
	}

	var headers mail.ForwardHeaders
	if src.From != nil {
		fromHeader, err := formatRecipientHeader(*src.From)
		if err != nil {
			return mail.ForwardSourceText{}, err
		}
		headers = headers.WithFrom(fromHeader)
	}
	if src.SentDateTime != nil {
		headers = headers.WithDate(*src.SentDateTime)
	}
	if toHeader, err := formatRecipientListHeader(src.ToRecipients); err != nil {
		return mail.ForwardSourceText{}, err
	} else if toHeader != "" {
		headers = headers.WithTo(toHeader)
	}
	if ccHeader, err := formatRecipientListHeader(src.CcRecipients); err != nil {
		return mail.ForwardSourceText{}, err
	} else if ccHeader != "" {
		headers = headers.WithCc(ccHeader)
	}
	if src.Subject != nil {
		headers = headers.WithSubject(*src.Subject)
	}
	return mail.NewForwardSourceText(headers, mail.NewPlainTextBody(*src.Body.Content)), nil
}

func formatRecipientHeader(r WireRecipient) (string, error) {
	mb, err := r.ToMailbox()
	if err != nil {
		return "", err
	}
	if name, ok := mb.DisplayName().Get(); ok && name != "" {
		return name + " <" + mb.Address() + ">", nil
	}
	return mb.Address(), nil
}

func formatRecipientListHeader(list []WireRecipient) (string, error) {
	if len(list) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(list))
	for _, r := range list {
		formatted, err := formatRecipientHeader(r)
		if err != nil {
			return "", err
		}
		parts = append(parts, formatted)
	}
	return strings.Join(parts, ", "), nil
}

func wireSendRecipients(list []mail.Recipient) []wireSendRecipient {
	out := make([]wireSendRecipient, 0, len(list))
	for _, r := range list {
		out = append(out, wireSendRecipient{EmailAddress: wireSendAddress{Address: r.Value()}})
	}
	return out
}

func encodeDraftRecipientsPatch(recipients mail.ReplyAllRecipients) ([]byte, error) {
	payload, err := json.Marshal(struct {
		ToRecipients []wireSendRecipient `json:"toRecipients"`
		CcRecipients []wireSendRecipient `json:"ccRecipients"`
	}{
		ToRecipients: wireSendRecipients(recipients.To()),
		CcRecipients: wireSendRecipients(recipients.Cc()),
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// confirmDraftRecipients compares the PATCH response to the requested set. Any
// difference, missing field, unparsable address or any Bcc fails, because the
// draft then does not provably address exactly who the user was shown. Reply
// all sets no Bcc, so a non-empty Bcc echo is a server-added recipient.
func confirmDraftRecipients(raw []byte, want mail.ReplyAllRecipients) error {
	var echoed struct {
		To  []WireRecipient `json:"toRecipients"`
		Cc  []WireRecipient `json:"ccRecipients"`
		Bcc []WireRecipient `json:"bccRecipients"`
	}
	if err := json.Unmarshal(raw, &echoed); err != nil || echoed.To == nil || echoed.Cc == nil || echoed.Bcc == nil {
		return transport.ErrInvalidResponse
	}
	if len(echoed.Bcc) != 0 || !sameAddresses(echoed.To, want.To()) || !sameAddresses(echoed.Cc, want.Cc()) {
		return transport.ErrInvalidResponse
	}
	return nil
}

func sameAddresses(got []WireRecipient, want []mail.Recipient) bool {
	wanted := make(map[string]struct{}, len(want))
	for _, r := range want {
		wanted[strings.ToLower(r.Value())] = struct{}{}
	}
	seen := make(map[string]struct{}, len(got))
	for _, r := range got {
		if r.EmailAddress == nil || r.EmailAddress.Address == nil {
			return false
		}
		key := strings.ToLower(strings.TrimSpace(*r.EmailAddress.Address))
		if _, ok := wanted[key]; !ok {
			return false
		}
		seen[key] = struct{}{}
	}
	return len(seen) == len(wanted)
}

// DecodeReplyContext decodes a Graph reply-context response for expectedID.
// Addresses that do not parse are dropped: they come from an untrusted sender.
func DecodeReplyContext(raw []byte, expectedID shared.MessageID) (mail.ReplyContext, error) {
	var src struct {
		ID      *string         `json:"id"`
		From    *WireRecipient  `json:"from"`
		Sender  *WireRecipient  `json:"sender"`
		ReplyTo []WireRecipient `json:"replyTo"`
		To      []WireRecipient `json:"toRecipients"`
		Cc      []WireRecipient `json:"ccRecipients"`
	}
	if err := json.Unmarshal(raw, &src); err != nil || src.ID == nil {
		return mail.ReplyContext{}, transport.ErrInvalidResponse
	}
	if *src.ID != expectedID.Value() {
		return mail.ReplyContext{}, transport.ErrInvalidRecord
	}
	origin := src.From
	if origin == nil {
		origin = src.Sender
	}
	from := shared.None[mail.Recipient]()
	if origin != nil {
		if parsed := parseWireRecipients([]WireRecipient{*origin}); len(parsed) == 1 {
			from = shared.Some(parsed[0])
		}
	}
	addressing := mail.NewReplyAddressing(parseWireRecipients(src.ReplyTo), from, parseWireRecipients(src.To), parseWireRecipients(src.Cc))
	return mail.NewReplyContext(addressing, false), nil
}

func parseWireRecipients(list []WireRecipient) []mail.Recipient {
	out := make([]mail.Recipient, 0, len(list))
	for _, r := range list {
		if r.EmailAddress == nil || r.EmailAddress.Address == nil {
			continue
		}
		if parsed, err := mail.ParseRecipient(*r.EmailAddress.Address); err == nil {
			out = append(out, parsed)
		}
	}
	return out
}
