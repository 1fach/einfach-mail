package wire

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// EmptyFolderMaxMessages is the most messages one EmptyFolder run deletes.
// It bounds the listing, and with it the number of irreversible requests one
// confirmation can authorize: 5000 messages are 250 sequential $batch calls.
// A larger folder is refused whole, never emptied in part.
const EmptyFolderMaxMessages = 5000

// ErrEmptyFolderTooLarge reports a folder with more than EmptyFolderMaxMessages
// messages. It is returned before any request that deletes.
var ErrEmptyFolderTooLarge = errors.New("folder holds more messages than one empty run takes")

// EmptyFolderCounts is the exact item breakdown of an EmptyFolder run. For
// EmptyFolderToDeletedItems, Deleted counts the messages moved.
type EmptyFolderCounts struct {
	Total        int
	Deleted      int
	Failed       int
	Uncertain    int
	NotAttempted int
}

// EmptyFolderResult carries the counts and whether the caller must drop the access token.
type EmptyFolderResult struct {
	Counts                EmptyFolderCounts
	InvalidateAccessToken bool
}

var permanentDeleteBatch = batchOperation{
	post:              transport.PostMessagePermanentDeleteBatch,
	unknown:           transport.ErrMessagePermanentDeleteBatchOutcomeUnknown,
	unknownInvalidate: transport.ErrMessagePermanentDeleteBatchOutcomeUnknownInvalidateAccessToken,
	classify:          classifyPermanentDeleteSubresponse,
}

// EmptyFolder permanently deletes every message of folder. Graph v1.0 has no
// empty-folder call, so it lists the folder's ids on the server, builds every
// $batch of at most 20 permanentDelete sub-requests, and only then sends the
// first. Each batch is sent once; the run stops after the first batch that did
// not confirm every sub-request, and no sub-request is ever resent.
func (a *API) EmptyFolder(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) (EmptyFolderResult, error) {
	ids, err := a.collectFolderMessageIDs(ctx, folder, token)
	if err != nil {
		return EmptyFolderResult{}, err
	}
	if len(ids) == 0 {
		return EmptyFolderResult{}, nil
	}
	batchURL, err := a.authority.BatchURL()
	if err != nil {
		return EmptyFolderResult{}, err
	}
	batches, err := buildBatches(ids, func(chunk []shared.MessageID) ([]byte, []string, error) {
		return buildPermanentDeleteBatchBody(a.authority, chunk)
	})
	if err != nil {
		return EmptyFolderResult{}, err
	}

	progress := folderReadProgress{total: len(ids)}
	for _, batch := range batches {
		keepGoing, err := a.dispatchBatch(ctx, batchDispatchInput{
			op:       permanentDeleteBatch,
			batch:    batch,
			batchURL: batchURL,
			token:    token,
			progress: &progress,
		})
		if err != nil {
			return EmptyFolderResult{}, err
		}
		if !keepGoing {
			break
		}
	}
	return progress.toEmptyFolderResult(), nil
}

var moveToDeletedItemsBatch = batchOperation{
	post:              transport.PostMessageMoveBatch,
	unknown:           transport.ErrMessageMoveBatchOutcomeUnknown,
	unknownInvalidate: transport.ErrMessageMoveBatchOutcomeUnknownInvalidateAccessToken,
	classify:          classifyMoveMessageSubresponse,
}

// EmptyFolderToDeletedItems moves the direct messages of folder to deletedItems
// so the user can recover them. Graph v1.0 has no move-all call, so it lists
// the folder's messages on the server, refuses the run before any write when a
// message could send a read receipt or the folder is over EmptyFolderMaxMessages,
// builds every $batch of at most 20 move sub-requests, and only then sends the
// first. Each batch is sent once; the run stops after the first batch that did
// not confirm every sub-request, and no sub-request is ever resent. Subfolders
// are untouched.
func (a *API) EmptyFolderToDeletedItems(
	ctx context.Context,
	folder, deletedItems mail.FolderReference,
	token *auth.AccessToken,
) (EmptyFolderResult, error) {
	target, err := a.authority.FolderEmptyMessageListURL(folder.FolderID().Value())
	if err != nil {
		return EmptyFolderResult{}, err
	}
	ids, err := a.collectMessageIDs(ctx, target, transport.ReadFolderEmptyMessages, token, requireNoReadReceiptRisk)
	if err != nil {
		return EmptyFolderResult{}, err
	}
	if len(ids) == 0 {
		return EmptyFolderResult{}, nil
	}
	batchURL, err := a.authority.BatchURL()
	if err != nil {
		return EmptyFolderResult{}, err
	}
	destination, err := messageDestinationBody(deletedItems.FolderID().Value())
	if err != nil {
		return EmptyFolderResult{}, err
	}
	batches, err := buildBatches(ids, func(chunk []shared.MessageID) ([]byte, []string, error) {
		return buildMoveBatchBody(a.authority, destination, chunk)
	})
	if err != nil {
		return EmptyFolderResult{}, err
	}

	progress := folderReadProgress{total: len(ids)}
	for _, batch := range batches {
		keepGoing, err := a.dispatchBatch(ctx, batchDispatchInput{
			op:       moveToDeletedItemsBatch,
			batch:    batch,
			batchURL: batchURL,
			token:    token,
			progress: &progress,
		})
		if err != nil {
			return EmptyFolderResult{}, err
		}
		if !keepGoing {
			break
		}
	}
	return progress.toEmptyFolderResult(), nil
}

// requireNoReadReceiptRisk refuses a message that could send a read receipt.
// Microsoft documents no guarantee that a move leaves the receipt unsent, so
// the check is conservative: a read message is safe whatever it requested, and
// an unread one is safe only when isReadReceiptRequested is explicitly false.
// A missing or null isRead is unknown, so it refuses too.
func requireNoReadReceiptRisk(m wireListedMessage) error {
	read, known := m.IsRead.Get()
	if !known {
		return transport.ErrReadReceiptRisk
	}
	if read {
		return nil
	}
	requested, known := m.IsReadReceiptRequested.Get()
	if !known || requested {
		return transport.ErrReadReceiptRisk
	}
	return nil
}

func (p *folderReadProgress) toEmptyFolderResult() EmptyFolderResult {
	return EmptyFolderResult{
		Counts: EmptyFolderCounts{
			Total:        p.total,
			Deleted:      p.confirmed,
			Failed:       p.failed,
			Uncertain:    p.uncertain,
			NotAttempted: max(0, p.total-p.attempted),
		},
		InvalidateAccessToken: p.invalidateAccessToken,
	}
}

// wireListedMessage is one entry of a folder message listing. The permanent
// delete listing selects only the id, so its receipt fields stay missing.
type wireListedMessage struct {
	ID                     *string     `json:"id"`
	IsRead                 Field[bool] `json:"isRead"`
	IsReadReceiptRequested Field[bool] `json:"isReadReceiptRequested"`
}

// collectFolderMessageIDs lists every message id of folder on the server, not
// the cache, which holds a 90-day window. It stops at once when the folder
// outgrows EmptyFolderMaxMessages, so a refusal costs at most one page past the
// limit.
func (a *API) collectFolderMessageIDs(
	ctx context.Context,
	folder mail.FolderReference,
	token *auth.AccessToken,
) ([]shared.MessageID, error) {
	target, err := a.authority.FolderMessageIDsURL(folder.FolderID().Value())
	if err != nil {
		return nil, err
	}
	return a.collectMessageIDs(ctx, target, transport.ReadFolderMessageIDs, token, nil)
}

// collectMessageIDs lists the messages at target and returns their ids. admit,
// when set, vets each listed message before it counts toward the limit.
func (a *API) collectMessageIDs(
	ctx context.Context,
	target transport.URL,
	operation transport.ReadOperation,
	token *auth.AccessToken,
	admit func(wireListedMessage) error,
) ([]shared.MessageID, error) {
	traversal := newPageTraversal(a, operation, token)
	seen := make(map[string]struct{})
	var ids []shared.MessageID
	_, err := collectPages(ctx, traversal, target, func(m wireListedMessage) (struct{}, error) {
		if m.ID == nil {
			return struct{}{}, transport.ErrInvalidRecord
		}
		id, err := shared.NewMessageID(*m.ID)
		if err != nil {
			return struct{}{}, transport.ErrInvalidRecord
		}
		if _, dup := seen[id.Value()]; dup {
			return struct{}{}, transport.ErrInvalidResponse
		}
		if len(ids) >= EmptyFolderMaxMessages {
			return struct{}{}, ErrEmptyFolderTooLarge
		}
		if admit != nil {
			if err := admit(m); err != nil {
				return struct{}{}, err
			}
		}
		seen[id.Value()] = struct{}{}
		ids = append(ids, id)
		return struct{}{}, nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// buildPermanentDeleteBatchBody builds one $batch of permanentDelete POSTs.
//
// permanentDelete takes no request body, but Microsoft's JSON batching page
// (https://learn.microsoft.com/en-us/graph/json-batching) shows its own
// body-less POST action as "body": {} with "headers": {"Content-Type":
// "application/json"}, and says a request that supplies a body must carry that
// header. Each sub-request follows that example exactly, as the verified
// mark-all-read PATCH sub-requests also carry both.
func buildPermanentDeleteBatchBody(authority transport.Authority, ids []shared.MessageID) ([]byte, []string, error) {
	type subHeaders struct {
		ContentType string `json:"Content-Type"`
	}
	type subReq struct {
		ID      string     `json:"id"`
		Method  string     `json:"method"`
		URL     string     `json:"url"`
		Headers subHeaders `json:"headers"`
		Body    struct{}   `json:"body"`
	}
	reqs := make([]subReq, 0, len(ids))
	reqIDs := make([]string, 0, len(ids))
	for i, id := range ids {
		relURL, err := authority.MessagePermanentDeleteBatchPath(id.Value())
		if err != nil {
			return nil, nil, err
		}
		rid := strconv.Itoa(i + 1)
		reqIDs = append(reqIDs, rid)
		reqs = append(reqs, subReq{
			ID:      rid,
			Method:  http.MethodPost,
			URL:     relURL,
			Headers: subHeaders{ContentType: "application/json"},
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

// buildMoveBatchBody builds one $batch of message move POSTs, each carrying the
// same destinationId body and the Content-Type header JSON batching requires.
func buildMoveBatchBody(
	authority transport.Authority,
	destination []byte,
	ids []shared.MessageID,
) ([]byte, []string, error) {
	type subHeaders struct {
		ContentType string `json:"Content-Type"`
	}
	type subReq struct {
		ID      string          `json:"id"`
		Method  string          `json:"method"`
		URL     string          `json:"url"`
		Headers subHeaders      `json:"headers"`
		Body    json.RawMessage `json:"body"`
	}
	reqs := make([]subReq, 0, len(ids))
	reqIDs := make([]string, 0, len(ids))
	for i, id := range ids {
		relURL, err := authority.MessageMoveBatchPath(id.Value())
		if err != nil {
			return nil, nil, err
		}
		rid := strconv.Itoa(i + 1)
		reqIDs = append(reqIDs, rid)
		reqs = append(reqs, subReq{
			ID:      rid,
			Method:  http.MethodPost,
			URL:     relURL,
			Headers: subHeaders{ContentType: "application/json"},
			Body:    destination,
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

// classifyMoveMessageSubresponse accepts only the documented 201 Created as a
// move. Any other 4xx except 408 is a definite refusal, and a 429 inside a
// batch was throttled before it ran, so it is definite too. Everything else,
// including an unexpected 2xx or a redirect, may follow a move that happened.
func classifyMoveMessageSubresponse(status int, _ json.RawMessage) FolderReadItemOutcome {
	switch {
	case status == http.StatusCreated:
		return FolderReadItemConfirmed
	case status >= 400 && status <= 499 && status != http.StatusRequestTimeout:
		return FolderReadItemFailed
	default:
		return FolderReadItemUncertain
	}
}

// errorItemNotFound is the code Outlook mail returns, in the sub-response's
// error body, for a message that does not exist. It is the Exchange response
// code of the same name ("The specified object was not found in the store",
// https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/responsecode).
// Graph's error page (https://learn.microsoft.com/en-us/graph/errors) defines a
// 404 only as "the requested resource doesn't exist" and lists no item code, so
// the live batch check is what confirms this exact string.
const errorItemNotFound = "ErrorItemNotFound"

// classifyPermanentDeleteSubresponse accepts only the documented 204 as a
// deletion. A 404 is "already gone" only when its error body names the item as
// not found; any other 404, such as an unrouted URL, deleted nothing and is a
// definite failure. Any other 4xx except 408 is a definite refusal, and a 429
// inside a batch was throttled before it ran, so it is definite too. Everything
// else, including an unexpected 2xx, may follow a delete that happened.
func classifyPermanentDeleteSubresponse(status int, body json.RawMessage) FolderReadItemOutcome {
	switch {
	case status == http.StatusNoContent:
		return FolderReadItemConfirmed
	case status == http.StatusNotFound:
		if subresponseErrorCode(body) == errorItemNotFound {
			return FolderReadItemConfirmed
		}
		return FolderReadItemFailed
	case status >= 400 && status <= 499 && status != http.StatusRequestTimeout:
		return FolderReadItemFailed
	default:
		return FolderReadItemUncertain
	}
}

// subresponseErrorCode returns the Graph error code of a sub-response body, or
// "" when the body holds none.
func subresponseErrorCode(body json.RawMessage) string {
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	return parsed.Error.Code
}
