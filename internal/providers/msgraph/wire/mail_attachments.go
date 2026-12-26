package wire

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

const (
	maxAttachmentListPages   = 20
	maxAttachmentListBytes   = 8 * 1024 * 1024
	attachmentCleanupTimeout = 5 * time.Second
)

type wireAttachment struct {
	ODataType   string          `json:"@odata.type"`
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	ContentType string          `json:"contentType"`
	Size        json.RawMessage `json:"size"`
	IsInline    bool            `json:"isInline"`
}

func (wireAttachment) String() string   { return "WireAttachment(" + shared.Redacted + ")" }
func (wireAttachment) GoString() string { return "WireAttachment(" + shared.Redacted + ")" }
func (wireAttachment) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "WireAttachment("+shared.Redacted+")")
}

func (w wireAttachment) toDomain() (mail.Attachment, error) {
	id, err := mail.NewAttachmentID(w.ID)
	if err != nil {
		return mail.Attachment{}, transport.ErrInvalidRecord
	}
	size := parseOptionalInt64(w.Size)
	kind := mapGraphAttachmentKind(w.ODataType)
	att, err := mail.NewAttachment(id, w.Name, w.ContentType, size, kind, w.IsInline)
	if err != nil {
		return mail.Attachment{}, transport.ErrInvalidRecord
	}
	return att, nil
}

func parseOptionalInt64(raw json.RawMessage) shared.Option[int64] {
	if len(raw) == 0 {
		return shared.None[int64]()
	}
	var v *int64
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return shared.None[int64]()
	}
	return shared.Some(*v)
}

func mapGraphAttachmentKind(odataType string) mail.AttachmentKind {
	switch odataType {
	case "#microsoft.graph.fileAttachment":
		return mail.AttachmentKindFile
	case "#microsoft.graph.itemAttachment":
		return mail.AttachmentKindItem
	case "#microsoft.graph.referenceAttachment":
		return mail.AttachmentKindReference
	default:
		return mail.AttachmentKindOther
	}
}

type wireAttachmentListPage struct {
	Value    []wireAttachment `json:"value"`
	NextLink *string          `json:"@odata.nextLink"`
}

// ListMessageAttachments checks pagination for cycles and bounds it to 20 pages,
// 8 MiB of cumulative body and mail.MaxListedAttachments.
func (a *API) ListMessageAttachments(
	ctx context.Context,
	messageID shared.MessageID,
	token *auth.AccessToken,
) ([]mail.Attachment, error) {
	target, err := a.authority.MessageAttachmentsURL(messageID.Value())
	if err != nil {
		return nil, err
	}

	var (
		out        []mail.Attachment
		totalBytes int64
		seenLinks  = map[string]struct{}{target.Raw(): {}}
	)

	for pageNum := 1; ; pageNum++ {
		if pageNum > maxAttachmentListPages {
			return nil, transport.ErrPaginationLimitExceeded
		}
		raw, err := a.transport.Get(ctx, transport.ReadMessageAttachments, target, token)
		if err != nil {
			return nil, err
		}
		totalBytes += int64(len(raw))
		if totalBytes > maxAttachmentListBytes {
			return nil, transport.ErrPaginationLimitExceeded
		}

		var page wireAttachmentListPage
		if err := json.Unmarshal(raw, &page); err != nil || page.Value == nil {
			return nil, transport.ErrInvalidResponse
		}
		if len(out)+len(page.Value) > mail.MaxListedAttachments {
			return nil, transport.ErrPaginationLimitExceeded
		}
		for _, item := range page.Value {
			att, err := item.toDomain()
			if err != nil {
				return nil, err
			}
			out = append(out, att)
		}

		if page.NextLink == nil {
			return out, nil
		}
		nextTarget, err := a.authority.OpaqueLink(*page.NextLink)
		if err != nil {
			return nil, err
		}
		if _, duplicate := seenLinks[nextTarget.Raw()]; duplicate {
			return nil, transport.ErrInvalidResponse
		}
		seenLinks[nextTarget.Raw()] = struct{}{}
		target = nextTarget
	}
}

func (a *API) DownloadMessageAttachment(
	ctx context.Context,
	messageID shared.MessageID,
	attachmentID mail.AttachmentID,
	token *auth.AccessToken,
) ([]byte, error) {
	target, err := a.authority.MessageAttachmentValueURL(messageID.Value(), attachmentID.Value())
	if err != nil {
		return nil, err
	}
	return a.transport.GetAttachmentValue(ctx, target, token, mail.MaxAttachmentDownloadBytes)
}

type wireFileAttachmentCreate struct {
	ODataType    string `json:"@odata.type"`
	Name         string `json:"name"`
	ContentType  string `json:"contentType"`
	ContentBytes string `json:"contentBytes"`
	IsInline     bool   `json:"isInline"`
}

func (wireFileAttachmentCreate) String() string {
	return "WireFileAttachmentCreate(" + shared.Redacted + ")"
}
func (wireFileAttachmentCreate) GoString() string {
	return "WireFileAttachmentCreate(" + shared.Redacted + ")"
}
func (wireFileAttachmentCreate) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "WireFileAttachmentCreate("+shared.Redacted+")")
}

type wireUploadSessionAttachmentItem struct {
	AttachmentType string `json:"attachmentType"`
	Name           string `json:"name"`
	ContentType    string `json:"contentType"`
	Size           int64  `json:"size"`
	IsInline       bool   `json:"isInline"`
}

type wireCreateUploadSessionRequest struct {
	AttachmentItem wireUploadSessionAttachmentItem `json:"AttachmentItem"`
}

type wireCreateUploadSessionResponse struct {
	UploadURL string `json:"uploadUrl"`
}

func (wireCreateUploadSessionResponse) String() string {
	return "WireCreateUploadSessionResponse(" + shared.Redacted + ")"
}
func (wireCreateUploadSessionResponse) GoString() string {
	return "WireCreateUploadSessionResponse(" + shared.Redacted + ")"
}
func (wireCreateUploadSessionResponse) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "WireCreateUploadSessionResponse("+shared.Redacted+")")
}

func encodeAttachmentTempDraftRequest(draft mail.Draft) ([]byte, error) {
	type tempDraftMsg struct {
		Subject      string              `json:"subject"`
		Body         wireSendBody        `json:"body"`
		ToRecipients []wireSendRecipient `json:"toRecipients"`
		From         *wireSendRecipient  `json:"from,omitempty"`
	}
	payload, err := json.Marshal(tempDraftMsg{
		Subject: draft.Subject().Value(),
		Body:    wireSendBodyFor(draft.OutgoingBody()),
		ToRecipients: []wireSendRecipient{
			{EmailAddress: wireSendAddress{Address: draft.Recipient().Value()}},
		},
		From: wireOptionalFrom(draft.From()),
	})
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	return payload, nil
}

// sendMailWithAttachments sends a new message with files through a temporary draft.
func (a *API) sendMailWithAttachments(
	ctx context.Context,
	draft mail.Draft,
	attachments []mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	createURL, err := a.authority.MessagesCreateURL()
	if err != nil {
		return err
	}
	payload, err := encodeAttachmentTempDraftRequest(draft)
	if err != nil {
		return err
	}
	return a.sendTempDraftWithAttachments(ctx, createURL, payload, attachments, token)
}

// replyWithAttachments sends a reply with files through a createReply draft.
func (a *API) replyWithAttachments(
	ctx context.Context,
	draft mail.ReplyDraft,
	token *auth.AccessToken,
) error {
	createURL, err := a.authority.MessageCreateReplyURL(draft.Source().MessageID().Value())
	if err != nil {
		return err
	}
	payload, err := encodeReplyBody(draft.OutgoingBody(), draft.From())
	if err != nil {
		return err
	}
	return a.sendTempDraftWithAttachments(ctx, createURL, payload, draft.Attachments(), token)
}

// sendTempDraftWithAttachments creates a temporary draft with one POST, uploads each attachment
// (small < 3 MB via POST /attachments, >= 3 MB via createUploadSession + 320 KiB-aligned
// sequential PUT chunks without Authorization), and dispatches POST /send once with zero retry.
// Any failure before SendDraft cleans up the upload session and temp draft on a best-effort
// basis and returns a pre-send error (never ErrSendOutcomeUnknown). A definite SendDraft
// rejection also deletes the temp draft. An uncertain one never does.
func (a *API) sendTempDraftWithAttachments(
	ctx context.Context,
	createURL transport.URL,
	createPayload []byte,
	attachments []mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	if err := mail.ValidateOutgoingAttachments(attachments); err != nil {
		return transport.ErrAttachmentUploadFailed
	}
	if ctx.Err() != nil {
		return transport.ErrAttachmentUploadCanceled
	}
	createdRaw, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostAttachmentDraftCreate,
		URL:       createURL,
		Body:      createPayload,
	}, token)
	if err != nil {
		if ctx.Err() != nil {
			return transport.ErrAttachmentUploadCanceled
		}
		return err
	}
	draftID, err := decodeTempDraftID(createdRaw)
	if err != nil {
		return err
	}

	cleanupDraft := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attachmentCleanupTimeout)
		defer cancel()
		if delURL, urlErr := a.authority.MessageUpdateURL(draftID.Value()); urlErr == nil {
			_ = a.transport.DeleteTempDraft(cleanupCtx, delURL, token)
		}
	}

	if err := a.uploadAttachments(ctx, draftID, attachments, token); err != nil {
		cleanupDraft()
		return err
	}

	err = a.SendDraft(ctx, draftID, token)
	// A definite rejection (for example 4xx) must not orphan the temporary draft and its
	// attachments in Drafts. Uncertain outcomes keep the draft as server-side evidence.
	if err != nil && ctx.Err() == nil && !errors.Is(err, transport.ErrSendOutcomeUnknown) {
		cleanupDraft()
	}
	return err
}

// AttachFilesToDraft uploads every file to an existing draft, one write each,
// and never retries. It stops at the first failure and leaves the draft as it
// is, so the caller can keep it unsent.
func (a *API) AttachFilesToDraft(
	ctx context.Context,
	draftID shared.MessageID,
	attachments []mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	if err := mail.ValidateOutgoingAttachments(attachments); err != nil {
		return transport.ErrAttachmentUploadFailed
	}
	return a.uploadAttachments(ctx, draftID, attachments, token)
}

func (a *API) uploadAttachments(
	ctx context.Context,
	draftID shared.MessageID,
	attachments []mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	for _, att := range attachments {
		if ctx.Err() != nil {
			return transport.ErrAttachmentUploadCanceled
		}
		var err error
		if att.Size() < mail.GraphSimpleAttachmentLimitBytes {
			err = a.uploadSmallAttachment(ctx, draftID, att, token)
		} else {
			err = a.uploadLargeAttachment(ctx, draftID, att, token)
		}
		if err != nil {
			if ctx.Err() != nil {
				return transport.ErrAttachmentUploadCanceled
			}
			return err
		}
	}
	return nil
}

func decodeTempDraftID(raw []byte) (shared.MessageID, error) {
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		return shared.MessageID{}, transport.ErrAttachmentUploadFailed
	}
	id, err := shared.NewMessageID(created.ID)
	if err != nil {
		return shared.MessageID{}, transport.ErrAttachmentUploadFailed
	}
	return id, nil
}

func (a *API) uploadSmallAttachment(
	ctx context.Context,
	draftID shared.MessageID,
	att mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	target, err := a.authority.MessageAttachmentsCreateURL(draftID.Value())
	if err != nil {
		return err
	}
	payload, err := json.Marshal(wireFileAttachmentCreate{
		ODataType:    "#microsoft.graph.fileAttachment",
		Name:         att.Name(),
		ContentType:  att.ContentType(),
		ContentBytes: base64.StdEncoding.EncodeToString(att.Bytes()),
		IsInline:     false,
	})
	if err != nil {
		return transport.ErrInvalidRecord
	}
	_, err = a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostAttachmentCreate,
		URL:       target,
		Body:      payload,
	}, token)
	return err
}

func (a *API) uploadLargeAttachment(
	ctx context.Context,
	draftID shared.MessageID,
	att mail.OutgoingAttachment,
	token *auth.AccessToken,
) error {
	sessionCreateURL, err := a.authority.MessageAttachmentCreateUploadSessionURL(draftID.Value())
	if err != nil {
		return err
	}
	rawBytes := att.Bytes()
	total := int64(len(rawBytes))
	sessionReq, err := json.Marshal(wireCreateUploadSessionRequest{
		AttachmentItem: wireUploadSessionAttachmentItem{
			AttachmentType: "file",
			Name:           att.Name(),
			ContentType:    att.ContentType(),
			Size:           total,
			IsInline:       false,
		},
	})
	if err != nil {
		return transport.ErrInvalidRecord
	}
	sessionRaw, err := a.transport.PostJSON(ctx, transport.PostJSONRequest{
		Operation: transport.PostAttachmentUploadSession,
		URL:       sessionCreateURL,
		Body:      sessionReq,
	}, token)
	if err != nil {
		return err
	}
	var sessionResp wireCreateUploadSessionResponse
	if err := json.Unmarshal(sessionRaw, &sessionResp); err != nil || sessionResp.UploadURL == "" {
		return transport.ErrAttachmentUploadFailed
	}
	uploadURL, err := a.authority.AttachmentUploadSessionURL(sessionResp.UploadURL)
	if err != nil {
		return err
	}

	cancelSession := func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attachmentCleanupTimeout)
		defer cancel()
		_ = a.transport.DeleteUploadSession(cleanupCtx, uploadURL)
	}

	chunkSize := mail.GraphUploadChunkBytes
	for start := int64(0); start < total; start += chunkSize {
		if ctx.Err() != nil {
			cancelSession()
			return transport.ErrAttachmentUploadCanceled
		}
		endExclusive := min(start+chunkSize, total)
		isFinal := endExclusive == total
		if err := a.transport.PutUploadChunk(ctx, uploadURL, start, total, rawBytes[start:endExclusive], isFinal); err != nil {
			cancelSession()
			return err
		}
	}
	return nil
}
