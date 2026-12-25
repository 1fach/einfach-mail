package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

const (
	maxCursorBytes      = 256 * 1024
	maxMimeBodyBytes    = 32 * 1024 * 1024
	syncItemsPageSize   = 200
	getItemChunkSize    = 50
	maxMimeNestingDepth = 16
)

type ewsSyncCursor struct {
	Version   int    `json:"version"`
	FolderID  string `json:"folder_id"`
	SyncState string `json:"sync_state"`
}

const syncCursorVersion = 1

// MessageDeltaPage syncs in two EWS steps: SyncFolderItems (IdOnly), then
// chunked GetItem for metadata.
func (p *Provider) MessageDeltaPage(
	ctx context.Context,
	folder domainmail.FolderReference,
	continuation domainshared.Option[domainmail.DeltaLink],
) (appmail.DeltaResponse, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return appmail.DeltaResponse{}, err
	}

	var syncState string
	if link, ok := continuation.Get(); ok {
		cursor, err := decodeSyncCursor(link, folder.FolderID().Value())
		if err != nil {
			return appmail.DeltaResponse{}, err
		}
		syncState = cursor.SyncState
	}

	syncResp, syncBytes, err := ews.CallWithSize[wire.SyncFolderItemsResponse](ctx, session.ews, wire.SyncFolderItems{
		Folder:     wire.FolderID{ID: folder.FolderID().Value()},
		SyncState:  syncState,
		MaxChanges: syncItemsPageSize,
	})
	if err != nil {
		return appmail.DeltaResponse{}, mapSessionReadError(err)
	}

	msg, err := syncResp.Messages.Single()
	if err != nil {
		return appmail.DeltaResponse{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.HasCode(msgErr, wire.CodeInvalidSyncStateData) {
			resetLink, encErr := encodeSyncCursor(folder.FolderID().Value(), "")
			if encErr != nil {
				return appmail.DeltaResponse{}, encErr
			}
			return appmail.NewDeltaResetResponse(resetLink), nil
		}
		if wire.HasCode(msgErr, wire.CodeFolderNotFound) {
			return appmail.DeltaResponse{}, fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, msgErr)
		}
		return appmail.DeltaResponse{}, mapSessionReadError(msgErr)
	}
	if len(msg.SyncState) > maxSyncStateBytes {
		return appmail.DeltaResponse{}, appshared.ErrResourceLimitExceeded
	}

	changes, totalBytes, err := p.resolveSyncItemChanges(ctx, session, msg.Changes.Items, syncBytes)
	if err != nil {
		return appmail.DeltaResponse{}, err
	}

	nextLink, err := encodeSyncCursor(folder.FolderID().Value(), msg.SyncState)
	if err != nil {
		return appmail.DeltaResponse{}, err
	}
	progress := domainmail.NextDeltaPage(nextLink)
	if msg.IncludesLastItemInRange {
		progress = domainmail.CompletedDeltaRound(nextLink)
	}
	return appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(changes, progress), totalBytes), nil
}

func (p *Provider) resolveSyncItemChanges(
	ctx context.Context,
	session *accountSession,
	rawChanges []wire.ItemSyncChange,
	initialBytes int,
) ([]domainmail.DeltaChange, int, error) {
	out, upsertIDs, err := classifySyncItemChanges(rawChanges)
	if err != nil {
		return nil, 0, err
	}
	if len(upsertIDs) == 0 {
		return out, initialBytes, nil
	}
	return p.fetchSyncItemMetadata(ctx, session, out, upsertIDs, initialBytes, true)
}

func classifySyncItemChanges(rawChanges []wire.ItemSyncChange) ([]domainmail.DeltaChange, []wire.ItemID, error) {
	out := make([]domainmail.DeltaChange, 0, len(rawChanges))
	upsertIDs := make([]wire.ItemID, 0, len(rawChanges))
	seenUpsert := make(map[string]bool, len(rawChanges))

	for _, ch := range rawChanges {
		id, ok := ch.ID()
		if !ok || id.ID == "" {
			return nil, nil, appshared.ErrInvalidResponse
		}
		switch ch.Kind() {
		case wire.ChangeDelete:
			msgID, err := domainshared.NewMessageID(id.ID)
			if err != nil {
				return nil, nil, appshared.ErrInvalidResponse
			}
			out = append(out, domainmail.NewRemovedChange(msgID))
		case wire.ChangeReadFlagChange:
			msgID, err := domainshared.NewMessageID(id.ID)
			if err != nil {
				return nil, nil, appshared.ErrInvalidResponse
			}
			var patch domainmail.MessageMetadataPatch
			patch.SetReadState(readStateFromBool(ch.IsRead))
			out = append(out, domainmail.NewUpsertChange(msgID, patch))
		case wire.ChangeCreate, wire.ChangeUpdate:
			if !seenUpsert[id.ID] {
				seenUpsert[id.ID] = true
				upsertIDs = append(upsertIDs, wire.ItemID{ID: id.ID})
			}
		}
	}
	return out, upsertIDs, nil
}

// fetchSyncItemMetadata fetches list metadata for upsertIDs in chunks and
// appends the mapped changes to out. A message that vanished becomes a removal.
// Sync remembers each item's ChangeKey for later writes. A search reads the
// same metadata with remember false, so it leaves no session state behind.
func (p *Provider) fetchSyncItemMetadata(
	ctx context.Context,
	session *accountSession,
	out []domainmail.DeltaChange,
	upsertIDs []wire.ItemID,
	totalBytes int,
	remember bool,
) ([]domainmail.DeltaChange, int, error) {
	baseIDs := make(wire.ItemIDs, len(upsertIDs))
	for i, id := range upsertIDs {
		baseIDs[i] = id
	}
	for _, chunk := range wire.ChunkItemIDs(baseIDs, getItemChunkSize) {
		resp, n, err := ews.CallWithSize[wire.ItemResponse](ctx, session.ews, wire.GetMessageMetadata{IDs: chunk})
		if err != nil {
			return nil, 0, mapSessionReadError(err)
		}
		totalBytes += n
		if len(resp.Messages.Items) != len(chunk) {
			return nil, 0, appshared.ErrInvalidResponse
		}
		for i, itemMsg := range resp.Messages.Items {
			reqID := chunk[i].(wire.ItemID).ID
			if msgErr := itemMsg.Err(); msgErr != nil {
				if wire.HasCode(msgErr, wire.CodeItemNotFound) {
					if mid, err := domainshared.NewMessageID(reqID); err == nil {
						out = append(out, domainmail.NewRemovedChange(mid))
					}
					continue
				}
				return nil, 0, mapSessionReadError(msgErr)
			}
			for _, it := range itemMsg.Items.Items {
				change, keep, err := p.mapWireMessageToDelta(ctx, session, it)
				if err != nil {
					return nil, 0, err
				}
				if keep {
					out = append(out, change)
					if remember {
						session.rememberItemID(it.ItemID)
					}
				}
			}
		}
	}
	return out, totalBytes, nil
}

func (p *Provider) mapWireMessageToDelta(
	ctx context.Context,
	session *accountSession,
	it wire.Item,
) (domainmail.DeltaChange, bool, error) {
	if !isMailSyncItem(it) {
		return domainmail.DeltaChange{}, false, nil
	}
	msgID, err := domainshared.NewMessageID(it.ItemID.ID)
	if err != nil {
		return domainmail.DeltaChange{}, false, appshared.ErrInvalidResponse
	}

	var patch domainmail.MessageMetadataPatch
	if it.Subject != "" {
		patch.SetSubject(domainshared.Some(it.Subject))
	} else {
		patch.SetSubject(domainshared.None[string]())
	}
	patch.SetFrom(p.mapOptionalRecipient(ctx, session, it.From))
	patch.SetSender(p.mapOptionalRecipient(ctx, session, it.Sender))

	receivedAt, ok := it.ReceivedAt()
	if !ok {
		receivedAt = time.Unix(0, 0).UTC()
	}
	patch.SetReceivedAt(receivedAt)
	patch.SetReadState(readStateFromBool(it.IsRead))
	patch.SetFollowUpFlagStatus(domainshared.Some(toDomainFlagStatus(it.FlagStatus())))

	if preview, ok := domainmail.PreviewFromUntrusted(it.Preview); ok {
		patch.SetPreview(domainshared.Some(preview))
	} else {
		patch.SetPreview(domainshared.None[domainmail.Preview]())
	}
	if hasAttachments, known := it.HasAttachments.Get(); known {
		patch.SetHasAttachments(domainshared.Some(hasAttachments))
	} else {
		patch.SetHasAttachments(domainshared.None[bool]())
	}
	// An absent or invalid IsDraft is unknown, and unknown is never a draft.
	if isDraft, known := it.IsDraft.Get(); known {
		patch.SetIsDraft(domainshared.Some(isDraft))
	} else {
		patch.SetIsDraft(domainshared.None[bool]())
	}
	// Exchange data is untrusted: an absent or unlisted importance is unknown.
	if importance, ok := domainmail.ParseImportance(strings.TrimSpace(it.Importance)); ok {
		patch.SetImportance(domainshared.Some(importance))
	} else {
		patch.SetImportance(domainshared.None[domainmail.Importance]())
	}
	return domainmail.NewUpsertChange(msgID, patch), true, nil
}

func (p *Provider) mapOptionalRecipient(
	ctx context.Context,
	session *accountSession,
	rec *wire.Recipient,
) domainshared.Option[domainmail.Mailbox] {
	if rec == nil {
		return domainshared.None[domainmail.Mailbox]()
	}
	mb, ok := p.resolveWireMailbox(ctx, session, rec.Mailbox)
	if !ok {
		return domainshared.None[domainmail.Mailbox]()
	}
	return domainshared.Some(mb)
}

func (p *Provider) resolveWireMailbox(
	ctx context.Context,
	session *accountSession,
	wm wire.Mailbox,
) (domainmail.Mailbox, bool) {
	name := domainshared.None[string]()
	if trimmed := strings.TrimSpace(wm.Name); trimmed != "" {
		name = domainshared.Some(trimmed)
	}
	if smtp, ok := wm.SMTPAddress(); ok {
		mb, err := domainmail.NewMailbox(smtp, name)
		return mb, err == nil
	}
	raw := strings.TrimSpace(wm.EmailAddress)
	if raw == "" {
		return domainmail.Mailbox{}, false
	}
	// Resolve Exchange EX/X.500 addresses via ResolveNames when available,
	// caching results and falling back to the raw address so items never drop.
	if strings.EqualFold(strings.TrimSpace(wm.RoutingType), "EX") {
		if resolved, ok := p.lookupEXAddress(ctx, session, raw); ok {
			mb, err := domainmail.NewMailbox(resolved, name)
			if err == nil {
				return mb, true
			}
		}
	}
	mb, err := domainmail.NewMailbox(raw, name)
	return mb, err == nil
}

func (p *Provider) lookupEXAddress(ctx context.Context, session *accountSession, ex string) (string, bool) {
	if smtp, cached := session.cachedEXAddress(ex); cached {
		return smtp, smtp != ""
	}
	return p.resolveEXAddress(ctx, session, ex)
}

// resolveEXAddress asks the server and remembers an answer, including that
// there is none. A failed call is not remembered.
func (p *Provider) resolveEXAddress(ctx context.Context, session *accountSession, ex string) (string, bool) {
	key := strings.ToLower(ex)
	resp, err := ews.Call[wire.ResolveNamesResponse](ctx, session.ews, wire.ResolveNames{Entry: ex})
	if err != nil {
		return "", false
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return "", false
	}
	results, err := msg.Results()
	if err != nil {
		return "", false
	}
	for _, res := range results {
		if smtp, ok := res.SMTPAddress(); ok {
			session.stateMu.Lock()
			session.exToSMTP[key] = smtp
			session.stateMu.Unlock()
			return smtp, true
		}
	}
	session.stateMu.Lock()
	session.exToSMTP[key] = ""
	session.stateMu.Unlock()
	return "", false
}

// FetchMessageContent implements [appmail.MailProvider]. It reads the body and
// the To, Cc and Bcc recipients in the same request. A server that rejects the
// recipient properties still opens the message, with no recipients.
//
// Looking up a legacy Exchange address costs one ResolveNames call. At most
// [maxNewRecipientLookups] new addresses are looked up, within
// [recipientLookupWindow] in total. Past that, an entry keeps its name and has
// no address. The body never waits longer than that for a lookup.
func (p *Provider) FetchMessageContent(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (domainmail.MessageContent, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return domainmail.MessageContent{}, err
	}
	read, err := p.readMessage(ctx, session, messageID, true)
	if err != nil {
		return domainmail.MessageContent{}, err
	}
	return domainmail.NewMessageContent(read.body, p.mapRecipients(ctx, session, read.item)), nil
}

// fetchMessageBody reads only the body. A reply or forward asks the server for
// its own recipients.
func (p *Provider) fetchMessageBody(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (domainmail.MessageBody, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return domainmail.MessageBody{}, err
	}
	read, err := p.readMessage(ctx, session, messageID, false)
	return read.body, err
}

// messageRead is what one message read returned: the body and the item that
// carried it, which holds the recipients when they were asked for.
type messageRead struct {
	body domainmail.MessageBody
	item wire.Item
}

// readMessage reads the body, and with recipients also the To, Cc and Bcc
// properties. If the server rejected those properties, and the read failed
// for it, it reads once more without them: a message that opened before must
// still open. A message that changed or is gone, a denied mailbox, a lost
// connection and throttling are not retried, because asking for less does not
// help.
func (p *Provider) readMessage(
	ctx context.Context,
	session *accountSession,
	messageID domainshared.MessageID,
	recipients bool,
) (messageRead, error) {
	read, rejected, err := p.readMessageOnce(ctx, session, messageID, recipients)
	if err != nil && recipients && (recipientsRejected(err) || rejected && failedAtTheServer(err)) {
		read, _, err = p.readMessageOnce(ctx, session, messageID, false)
	}
	return read, err
}

// readMessageOnce tries IncludeMimeContent first and falls back to
// GetItem(BodyType=Best), treating an empty <Body/> as "". It reports whether
// the MIME request was rejected because of the recipient properties.
func (p *Provider) readMessageOnce(
	ctx context.Context,
	session *accountSession,
	messageID domainshared.MessageID,
	recipients bool,
) (read messageRead, rejected bool, err error) {
	ids := wire.ItemIDs{wire.ItemID{ID: messageID.Value()}}
	mimeResp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetMimeContent{IDs: ids, Recipients: recipients})
	if err == nil {
		mime, mimeErr := extractMimeBody(session, mimeResp)
		switch {
		case mimeErr != nil:
			return messageRead{}, false, mimeErr
		case mime.outcome == mimeRead:
			return mime.read, false, nil
		}
		rejected = mime.outcome == mimeRejected
	} else if !shouldFallbackFromMime(err) {
		return messageRead{}, false, mapMessageReadError(err)
	} else {
		rejected = recipientsRejected(err)
	}

	read, err = p.readBodyFallback(ctx, session, ids, recipients)
	return read, rejected, err
}

func (p *Provider) readBodyFallback(
	ctx context.Context,
	session *accountSession,
	ids wire.ItemIDs,
	recipients bool,
) (messageRead, error) {
	bodyResp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetItemBody{IDs: ids, Recipients: recipients})
	if err != nil {
		return messageRead{}, mapMessageReadError(err)
	}
	msg, err := bodyResp.Messages.Single()
	if err != nil {
		return messageRead{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return messageRead{}, mapMessageReadError(msgErr)
	}
	it, err := msg.Items.Single()
	if err != nil {
		return messageRead{}, appshared.ErrInvalidResponse
	}
	session.rememberItemID(it.ItemID)
	if it.Body == nil {
		return messageRead{body: domainmail.NewMessageBody(domainmail.BodyTypeText, ""), item: it}, nil
	}
	if len(it.Body.Content) > maxMimeBodyBytes {
		return messageRead{}, appshared.ErrResourceLimitExceeded
	}
	bodyType := domainmail.BodyTypeText
	if strings.EqualFold(it.Body.Type, "HTML") {
		bodyType = domainmail.BodyTypeHTML
	}
	return messageRead{body: domainmail.NewMessageBody(bodyType, it.Body.Content), item: it}, nil
}

// recipientsRejected reports whether err is the server refusing a property of
// the request.
func recipientsRejected(err error) bool {
	return wire.HasCode(err, wire.CodeSchemaValidation, wire.CodeInvalidPropertyRequest, wire.CodeInvalidPropertyForOperation)
}

// failedAtTheServer reports whether a read failed because of what the server
// answered, and not because the message changed, the mailbox denied it, the
// connection was lost or the server was busy. Only the first can come from a
// request the server could not serve with the recipient properties.
func failedAtTheServer(err error) bool {
	var limited *appshared.RateLimitedError
	return !(errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, appmail.ErrMessageChanged) || errors.Is(err, appmail.ErrFolderNotFound) ||
		errors.Is(err, appshared.ErrSignInRequired) || errors.Is(err, appshared.ErrAccessDenied) ||
		errors.Is(err, appshared.ErrServiceUnavailable) || errors.As(err, &limited))
}

type mimeOutcome int

const (
	// mimeUnusable means the response held no MIME body, so the fallback runs.
	mimeUnusable mimeOutcome = iota
	// mimeRead means the response held the body.
	mimeRead
	// mimeRejected means the server refused the recipient properties for this
	// item, so the fallback runs.
	mimeRejected
)

type mimeAttempt struct {
	read    messageRead
	outcome mimeOutcome
}

func extractMimeBody(session *accountSession, resp wire.ItemResponse) (mimeAttempt, error) {
	msg, err := resp.Messages.Single()
	if err != nil {
		return mimeAttempt{}, nil
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.HasCode(msgErr, wire.CodeItemNotFound) {
			return mimeAttempt{}, appmail.ErrMessageChanged
		}
		if recipientsRejected(msgErr) {
			return mimeAttempt{outcome: mimeRejected}, nil
		}
		return mimeAttempt{}, nil
	}
	it, err := msg.Items.Single()
	if err != nil {
		return mimeAttempt{}, nil
	}
	session.rememberItemID(it.ItemID)
	if it.MimeContent == nil || strings.TrimSpace(it.MimeContent.Content) == "" {
		return mimeAttempt{}, nil
	}
	rawMIME, err := it.MimeContent.Decode()
	if err != nil {
		return mimeAttempt{}, nil
	}
	if len(rawMIME) > maxMimeBodyBytes {
		return mimeAttempt{}, appshared.ErrResourceLimitExceeded
	}
	body, ok := parseRFC5322Body(rawMIME)
	if !ok {
		return mimeAttempt{}, nil
	}
	return mimeAttempt{read: messageRead{body: body, item: it}, outcome: mimeRead}, nil
}

func shouldFallbackFromMime(err error) bool {
	if wire.HasCode(err, wire.CodeItemNotFound) {
		return false
	}
	return !isAuthError(err) && !isAccessDeniedCode(err)
}

func parseRFC5322Body(raw []byte) (domainmail.MessageBody, bool) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return domainmail.MessageBody{}, false
	}
	contentType := msg.Header.Get("Content-Type")
	cte := msg.Header.Get("Content-Transfer-Encoding")
	htmlText, plainText, hasHTML, hasPlain := extractMIMEPart(
		msg.Body,
		contentType,
		cte,
		msg.Header.Get("Content-Disposition"),
		0,
	)
	if hasHTML {
		return domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlText), true
	}
	if hasPlain {
		return domainmail.NewMessageBody(domainmail.BodyTypeText, plainText), true
	}
	return domainmail.MessageBody{}, false
}

func extractMIMEPart(
	r io.Reader,
	contentType string,
	transferEncoding string,
	disposition string,
	depth int,
) (htmlOut, plainOut string, hasHTML, hasPlain bool) {
	if depth > maxMimeNestingDepth {
		return "", "", false, false
	}
	if dispType, _, _ := mime.ParseMediaType(disposition); strings.EqualFold(dispType, "attachment") {
		return "", "", false, false
	}
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		mediaType = "text/plain"
		params = map[string]string{}
	}
	mediaType = strings.ToLower(mediaType)

	if strings.HasPrefix(mediaType, "multipart/") {
		return extractMultipartBody(r, params["boundary"], depth)
	}

	if mediaType != "text/html" && mediaType != "text/plain" {
		return "", "", false, false
	}
	decoded, err := decodeMIMETransfer(r, transferEncoding)
	if err != nil {
		return "", "", false, false
	}
	text := decodeMIMECharset(decoded, params["charset"])
	if mediaType == "text/html" {
		return text, "", true, false
	}
	return "", text, false, true
}

func extractMultipartBody(r io.Reader, boundary string, depth int) (htmlOut, plainOut string, hasHTML, hasPlain bool) {
	if boundary == "" {
		return "", "", false, false
	}
	mr := multipart.NewReader(r, boundary)
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		h, p, okH, okP := extractMIMEPart(
			part,
			part.Header.Get("Content-Type"),
			part.Header.Get("Content-Transfer-Encoding"),
			part.Header.Get("Content-Disposition"),
			depth+1,
		)
		_ = part.Close()
		if okH && !hasHTML {
			htmlOut, hasHTML = h, true
		}
		if okP && !hasPlain {
			plainOut, hasPlain = p, true
		}
	}
	return htmlOut, plainOut, hasHTML, hasPlain
}

func decodeMIMETransfer(r io.Reader, encoding string) ([]byte, error) {
	var reader io.Reader = r
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		reader = base64.NewDecoder(base64.StdEncoding, stripWhitespaceReader{r: r})
	case "quoted-printable":
		reader = quotedprintable.NewReader(r)
	}
	return io.ReadAll(io.LimitReader(reader, maxMimeBodyBytes+1))
}

func decodeMIMECharset(raw []byte, charset string) string {
	cs := strings.ToLower(strings.TrimSpace(charset))
	if cs == "iso-8859-1" || cs == "latin1" || cs == "latin-1" {
		runes := make([]rune, len(raw))
		for i, b := range raw {
			runes[i] = rune(b)
		}
		return string(runes)
	}
	return string(raw)
}

type stripWhitespaceReader struct{ r io.Reader }

func (s stripWhitespaceReader) Read(p []byte) (int, error) {
	buf := make([]byte, len(p))
	n, err := s.r.Read(buf)
	out := 0
	for _, b := range buf[:n] {
		if b != ' ' && b != '\t' && b != '\r' && b != '\n' {
			p[out] = b
			out++
		}
	}
	return out, err
}

func isMailSyncItem(it wire.Item) bool {
	if it.ItemClass != "" {
		return wire.IsMailClass(it.ItemClass)
	}
	return isMessageDerivedElement(it.Kind())
}

func isMessageDerivedElement(kind string) bool {
	switch kind {
	case "Message", "MeetingMessage", "MeetingRequest", "MeetingResponse", "MeetingCancellation", "PostItem":
		return true
	default:
		return false
	}
}

func readStateFromBool(isRead bool) domainmail.ReadState {
	if isRead {
		return domainmail.ReadStateRead
	}
	return domainmail.ReadStateUnread
}

func toDomainFlagStatus(status wire.FlagStatus) domainmail.FollowUpFlagStatus {
	switch status {
	case wire.Flagged:
		return domainmail.FollowUpFlagged
	case wire.FlagComplete:
		return domainmail.FollowUpComplete
	default:
		return domainmail.FollowUpNotFlagged
	}
}

func encodeSyncCursor(folderID, syncState string) (domainmail.DeltaLink, error) {
	if len(syncState) > maxSyncStateBytes {
		return domainmail.DeltaLink{}, appshared.ErrResourceLimitExceeded
	}
	encoded, err := json.Marshal(ewsSyncCursor{
		Version:   syncCursorVersion,
		FolderID:  folderID,
		SyncState: syncState,
	})
	if err != nil || len(encoded) > maxCursorBytes {
		return domainmail.DeltaLink{}, appshared.ErrResourceLimitExceeded
	}
	return domainmail.NewDeltaLink(string(encoded)), nil
}

func decodeSyncCursor(link domainmail.DeltaLink, expectedFolderID string) (ewsSyncCursor, error) {
	raw := link.Value()
	if len(raw) > maxCursorBytes {
		return ewsSyncCursor{}, appshared.ErrResourceLimitExceeded
	}
	var cursor ewsSyncCursor
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cursor); err != nil {
		return ewsSyncCursor{}, appshared.ErrInvalidResponse
	}
	if cursor.Version != syncCursorVersion || cursor.FolderID != expectedFolderID {
		return ewsSyncCursor{}, appshared.ErrInvalidResponse
	}
	if len(cursor.SyncState) > maxSyncStateBytes {
		return ewsSyncCursor{}, appshared.ErrResourceLimitExceeded
	}
	return cursor, nil
}

func mapMessageReadError(err error) error {
	if wire.HasCode(err, wire.CodeItemNotFound, "ErrorStaleObject", "ErrorInvalidChangeKey") {
		return fmt.Errorf("%w: %w", appmail.ErrMessageChanged, err)
	}
	if wire.HasCode(err, wire.CodeFolderNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, err)
	}
	return mapCommonError(err)
}
