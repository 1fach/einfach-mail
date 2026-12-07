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

// EmptyFolderCounts is the exact item breakdown of an EmptyFolder run.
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

type wireMessageID struct {
	ID *string `json:"id"`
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
	traversal := newPageTraversal(a, transport.ReadFolderMessageIDs, token)
	seen := make(map[string]struct{})
	var ids []shared.MessageID
	_, err = collectPages(ctx, traversal, target, func(m wireMessageID) (struct{}, error) {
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
