package transport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
)

const (
	// DefaultConnectTimeout is the TCP dial timeout for Graph requests.
	DefaultConnectTimeout = 10 * time.Second
	// DefaultRequestTimeout is the end-to-end HTTP request timeout for Graph requests.
	DefaultRequestTimeout = 120 * time.Second
	// MaxActiveRequests bounds concurrent in-flight Graph requests.
	MaxActiveRequests = 16

	userAgentHeader            = "Einfach Mail/go"
	preferImmutableID          = `IdType="ImmutableId"`
	preferForwardSourceText    = `IdType="ImmutableId", outlook.body-content-type="text"`
	contentTypeApplicationJSON = "application/json"
)

// ReadOperation names a safe idempotent Graph GET operation.
type ReadOperation int

const (
	ReadProfile ReadOperation = iota + 1
	ReadFolders
	ReadFolderHierarchy
	ReadFolderAlias
	ReadUnreadMessages
	ReadMessageBody
	ReadForwardSource
	ReadCalendarEvent
	ReadReplyContext
	ReadSearchMessages
	// ReadFolderMessageIDs lists only the ids of a folder's messages.
	ReadFolderMessageIDs
	// ReadCalendarSettings reads the primary calendar's online meeting settings.
	ReadCalendarSettings
	// ReadMasterCategories reads the mailbox category catalog.
	ReadMasterCategories
	// ReadContacts reads the mailbox contacts that recipient suggestions use.
	ReadContacts
	// ReadFolderUnread reads one folder's unread count.
	ReadFolderUnread
	// ReadServerDraft reads one draft for editing. A 404 means the draft changed.
	ReadServerDraft
	// ReadDraftByOperationID lists the drafts tagged with one operation ID.
	ReadDraftByOperationID
	// ReadMessageAttachments lists attachment metadata for one message.
	ReadMessageAttachments
	// ReadFolderEmptyMessages lists the id and read-receipt fields of a folder's
	// direct messages for the empty-folder preflight.
	ReadFolderEmptyMessages
	// ReadCalendars lists the mailbox's calendars. Calendar containers need no
	// ImmutableId header, so it sends none.
	ReadCalendars
)

// FolderDeltaOperation distinguishes initial vs continuation folder hierarchy delta GETs.
type FolderDeltaOperation int

const (
	FolderDeltaInitial FolderDeltaOperation = iota + 1
	FolderDeltaContinuation
)

// CalendarDeltaOperation distinguishes initial vs continuation calendar view delta GETs.
type CalendarDeltaOperation int

const (
	CalendarDeltaInitial CalendarDeltaOperation = iota + 1
	CalendarDeltaContinuation
)

// PostJSONOperation names a non-idempotent Graph JSON POST write operation (zero automatic retry).
type PostJSONOperation int

const (
	PostMessageMove PostJSONOperation = iota + 1
	PostMessageCopy
	// PostMessagePermanentDelete deletes a message so the user cannot recover it.
	PostMessagePermanentDelete
	PostFolderReadBatch
	// PostMessagePermanentDeleteBatch sends a $batch of permanentDelete sub-requests.
	PostMessagePermanentDeleteBatch
	// PostMessageMoveBatch sends a $batch of message move sub-requests.
	PostMessageMoveBatch
	PostFolderCreateRoot
	PostFolderCreateChild
	PostFolderMove
	PostCalendarEventCreate
	PostReplyAllDraftCreate
	PostForwardDraftCreate
	// PostTranslateExchangeIDs converts message ids between formats. It reads
	// and writes nothing, so it carries no recovery marker.
	PostTranslateExchangeIDs
	// PostInferenceClassificationOverride creates or updates the rule that
	// sends a sender's future messages to Focused or Other.
	PostInferenceClassificationOverride
	// PostServerDraftCreate creates a draft in the Drafts folder.
	PostServerDraftCreate
	// PostAttachmentDraftCreate creates a temporary draft before attaching files and sending.
	PostAttachmentDraftCreate
	// PostAttachmentCreate attaches a small (<3 MB) file to a temporary draft.
	PostAttachmentCreate
	// PostAttachmentUploadSession creates an upload session for a >=3 MB attachment.
	PostAttachmentUploadSession
)

// PatchOperation names a non-idempotent Graph JSON PATCH write operation (zero automatic retry).
type PatchOperation int

const (
	PatchMessageUpdate PatchOperation = iota + 1
	PatchCalendarEventUpdate
	PatchFolderRename
	// PatchServerDraftUpdate replaces fields of a draft under If-Match.
	PatchServerDraftUpdate
)

// ClientConfig customizes a Graph transport Client. Zero values apply hardened production defaults.
type ClientConfig struct {
	HTTPTransport        http.RoundTripper
	RequestTimeout       time.Duration
	MaxActiveRequests    int
	MaxResponseBodyBytes int64
	Now                  func() time.Time
	Sleep                func(ctx context.Context, d time.Duration) error
}

// Client executes validated Microsoft Graph v1.0 HTTP requests with redirects disabled,
// bounded concurrency, response-size caps, bounded Retry-After retries strictly on safe reads,
// and zero automatic retry on writes.
type Client struct {
	httpClient *http.Client
	sem        chan struct{}
	maxBytes   int64
	now        func() time.Time
	sleep      func(ctx context.Context, d time.Duration) error
}

// NewClient constructs a hardened Microsoft Graph transport Client.
func NewClient(cfg ClientConfig) *Client {
	rt := cfg.HTTPTransport
	if rt == nil {
		rt = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout: DefaultConnectTimeout,
			}).DialContext,
			ForceAttemptHTTP2: true,
		}
	}
	timeout := cfg.RequestTimeout
	if timeout <= 0 {
		timeout = DefaultRequestTimeout
	}
	concurrency := cfg.MaxActiveRequests
	if concurrency <= 0 {
		concurrency = MaxActiveRequests
	}
	maxBytes := cfg.MaxResponseBodyBytes
	if maxBytes <= 0 {
		maxBytes = MaxResponseBodyBytes
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}

	return &Client{
		httpClient: &http.Client{
			Transport: rt,
			Timeout:   timeout,
			// Never follow redirects on bearer-authenticated Graph requests.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		sem:      make(chan struct{}, concurrency),
		maxBytes: maxBytes,
		now:      nowFn,
		sleep:    sleepFn,
	}
}

type requestSpec struct {
	method          string
	target          URL
	body            []byte
	zeroLength      bool
	jsonContentType bool
	prefer          string
	ifMatch         string
	safeRead        bool
	uncertainErr    error
}

// Get executes a safe idempotent Graph read operation with bounded 429 Retry-After retry.
func (c *Client) Get(
	ctx context.Context,
	op ReadOperation,
	target URL,
	token *auth.AccessToken,
) ([]byte, error) {
	spec := requestSpec{
		method:   http.MethodGet,
		target:   target,
		prefer:   readPreferHeader(op),
		safeRead: true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if op == ReadCalendarEvent && resp.StatusCode == http.StatusNotFound {
		return nil, ErrCalendarEventChanged
	}
	if op == ReadSearchMessages && resp.StatusCode == http.StatusBadRequest {
		return nil, ErrSearchRejected
	}
	if op == ReadFolderUnread && resp.StatusCode == http.StatusNotFound {
		return nil, ErrFolderNotFound
	}
	if op == ReadServerDraft && resp.StatusCode == http.StatusNotFound {
		return nil, ErrDraftChanged
	}
	if op == ReadMessageAttachments && resp.StatusCode == http.StatusNotFound {
		return nil, ErrMessageNotFound
	}
	return classifyStandardRead(resp, c.maxBytes)
}

// GetAttachmentValue downloads raw attachment bytes via GET .../attachments/{attId}/$value
// with ImmutableId, redirects disabled, safe 429 retry, and strict maxBytes enforcement.
func (c *Client) GetAttachmentValue(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
	maxBytes int64,
) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, ErrAttachmentTooLarge
	}
	spec := requestSpec{
		method:   http.MethodGet,
		target:   target,
		prefer:   preferImmutableID,
		safeRead: true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyAttachmentValueRead(resp, maxBytes)
}

// GetFolderAlias reads a well-known folder alias, returning (nil, false, nil) on HTTP 404.
func (c *Client) GetFolderAlias(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) ([]byte, bool, error) {
	spec := requestSpec{
		method:   http.MethodGet,
		target:   target,
		safeRead: true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	body, err := classifyStandardRead(resp, c.maxBytes)
	if err != nil {
		return nil, false, err
	}
	return body, true, nil
}

// GetForwardSource fetches a forward source message requesting plain-text body conversion
// and immutable IDs, returning the bounded body alongside all Preference-Applied headers.
func (c *Client) GetForwardSource(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) (ForwardSourceResponse, error) {
	spec := requestSpec{
		method:   http.MethodGet,
		target:   target,
		prefer:   preferForwardSourceText,
		safeRead: true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return ForwardSourceResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ForwardSourceResponse{}, ErrAccessTokenRejected
	case http.StatusForbidden:
		return ForwardSourceResponse{}, ErrAccessDenied
	case http.StatusOK:
		body, err := readLimitedBody(resp, c.maxBytes)
		if err != nil {
			return ForwardSourceResponse{}, err
		}
		prefs := append([]string{}, resp.Header.Values("Preference-Applied")...)
		return ForwardSourceResponse{
			Body:              body,
			PreferenceApplied: prefs,
		}, nil
	default:
		return ForwardSourceResponse{}, ErrTransport
	}
}

// GetMessageDelta executes an initial or continuation message delta GET with
// Content-Type: application/json and Prefer: IdType="ImmutableId".
func (c *Client) GetMessageDelta(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) (MessageDeltaTransportResponse, error) {
	spec := requestSpec{
		method:          http.MethodGet,
		target:          target,
		jsonContentType: true,
		prefer:          preferImmutableID,
		safeRead:        true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return MessageDeltaTransportResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusGone {
		loc := shared.None[string]()
		if rawLoc := resp.Header.Get("Location"); rawLoc != "" {
			loc = shared.Some(rawLoc)
		}
		return MessageDeltaTransportResponse{
			IsReset:       true,
			ResetLocation: loc,
		}, nil
	}
	body, err := classifyStandardRead(resp, c.maxBytes)
	if err != nil {
		return MessageDeltaTransportResponse{}, err
	}
	return MessageDeltaTransportResponse{Body: body}, nil
}

// GetFolderDelta executes an initial or continuation folder hierarchy delta GET
// with bounded 429 Retry-After retry and no redirects. A continuation that Graph
// no longer accepts returns ErrDeltaCursorRejected.
func (c *Client) GetFolderDelta(
	ctx context.Context,
	op FolderDeltaOperation,
	target URL,
	token *auth.AccessToken,
) ([]byte, error) {
	spec := requestSpec{
		method:   http.MethodGet,
		target:   target,
		safeRead: true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if op == FolderDeltaContinuation {
		return classifyFolderDeltaContinuation(resp, c.maxBytes)
	}
	return classifyStandardRead(resp, c.maxBytes)
}

// GetCalendarDelta executes an initial or continuation calendar view delta GET with
// Content-Type: application/json and Prefer: IdType="ImmutableId".
func (c *Client) GetCalendarDelta(
	ctx context.Context,
	op CalendarDeltaOperation,
	target URL,
	token *auth.AccessToken,
) (CalendarDeltaTransportResponse, error) {
	spec := requestSpec{
		method:          http.MethodGet,
		target:          target,
		jsonContentType: true,
		prefer:          preferImmutableID,
		safeRead:        true,
	}
	resp, err := c.doWithSafeRetry(ctx, spec, token)
	if err != nil {
		return CalendarDeltaTransportResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if op == CalendarDeltaContinuation {
		return classifyCalendarDeltaContinuation(resp, c.maxBytes)
	}
	if resp.StatusCode == http.StatusNotFound {
		return CalendarDeltaTransportResponse{}, ErrCalendarNotFound
	}
	body, err := classifyStandardRead(resp, c.maxBytes)
	if err != nil {
		return CalendarDeltaTransportResponse{}, err
	}
	return CalendarDeltaTransportResponse{
		Body:          body,
		ResponseBytes: len(body),
	}, nil
}

// PostMail submits a single sendMail or reply JSON POST with zero automatic retry.
func (c *Client) PostMail(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
	body []byte,
) error {
	spec := requestSpec{
		method:          http.MethodPost,
		target:          target,
		body:            body,
		jsonContentType: true,
		uncertainErr:    ErrSendOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifySendMail(resp, c.maxBytes, c.now())
}

// SendDraft submits a zero-body POST /me/messages/{id}/send with ImmutableId and zero automatic retry.
func (c *Client) SendDraft(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) error {
	spec := requestSpec{
		method:       http.MethodPost,
		target:       target,
		zeroLength:   true,
		prefer:       preferImmutableID,
		uncertainErr: ErrSendOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyDraftSend(resp, c.maxBytes, c.now())
}

// PostCalendarEventResponse submits one accept, tentativelyAccept or decline POST with
// ImmutableId and zero automatic retry. Only a 202 with an empty body is success.
func (c *Client) PostCalendarEventResponse(
	ctx context.Context,
	target URL,
	body []byte,
	token *auth.AccessToken,
) error {
	spec := requestSpec{
		method:          http.MethodPost,
		target:          target,
		body:            body,
		jsonContentType: true,
		prefer:          preferImmutableID,
		uncertainErr:    ErrCalendarEventResponseOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyCalendarEventResponse(resp, c.maxBytes, c.now())
}

// PostJSONRequest bundles a JSON POST write operation, validated URL, and JSON payload.
type PostJSONRequest struct {
	Operation PostJSONOperation
	URL       URL
	Body      []byte
}

// PatchJSONRequest bundles a JSON PATCH write operation, validated URL, and JSON payload.
type PatchJSONRequest struct {
	Operation PatchOperation
	URL       URL
	Body      []byte
	// IfMatch is the entity tag the write is conditional on. A draft update requires it.
	IfMatch string
}

// PostJSON executes a single JSON POST write operation with zero automatic retry.
func (c *Client) PostJSON(
	ctx context.Context,
	req PostJSONRequest,
	token *auth.AccessToken,
) ([]byte, error) {
	spec := requestSpec{
		method:          http.MethodPost,
		target:          req.URL,
		body:            req.Body,
		jsonContentType: true,
		prefer:          postPreferHeader(req.Operation),
		uncertainErr:    postUncertainError(req.Operation),
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyPostJSONResponse(req.Operation, resp, c.maxBytes, c.now())
}

// PatchJSON executes a single JSON PATCH write operation with zero automatic retry.
func (c *Client) PatchJSON(
	ctx context.Context,
	req PatchJSONRequest,
	token *auth.AccessToken,
) ([]byte, error) {
	if (req.IfMatch != "" || req.Operation == PatchServerDraftUpdate) && !isValidETag(req.IfMatch) {
		return nil, ErrInvalidResponse
	}
	spec := requestSpec{
		method:          http.MethodPatch,
		target:          req.URL,
		body:            req.Body,
		jsonContentType: true,
		prefer:          patchPreferHeader(req.Operation),
		ifMatch:         req.IfMatch,
		uncertainErr:    patchUncertainError(req.Operation),
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyPatchJSONResponse(req.Operation, resp, c.maxBytes, c.now())
}

// DeleteCalendarEvent executes a single DELETE with validated If-Match ETag and zero automatic retry.
func (c *Client) DeleteCalendarEvent(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
	etag string,
) error {
	if !isValidETag(etag) {
		return ErrInvalidResponse
	}
	spec := requestSpec{
		method:       http.MethodDelete,
		target:       target,
		prefer:       preferImmutableID,
		ifMatch:      etag,
		uncertainErr: ErrCalendarEventDeletionOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyCalendarEventDelete(resp, c.now())
}

// DeleteFolder executes a single DELETE of a mail folder with zero automatic
// retry. Only a 204 is success. A request that may have been applied returns
// ErrFolderWriteOutcomeUnknown.
func (c *Client) DeleteFolder(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) error {
	spec := requestSpec{
		method:       http.MethodDelete,
		target:       target,
		uncertainErr: ErrFolderWriteOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyFolderDelete(resp, c.now())
}

// DeleteServerDraft executes a single DELETE of a draft under a validated If-Match ETag
// with zero automatic retry. Only a 204 is success.
func (c *Client) DeleteServerDraft(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
	etag string,
) error {
	if !isValidETag(etag) {
		return ErrInvalidResponse
	}
	spec := requestSpec{
		method:       http.MethodDelete,
		target:       target,
		prefer:       preferImmutableID,
		ifMatch:      etag,
		uncertainErr: ErrDraftDiscardOutcomeUnknown,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	return classifyServerDraftDelete(resp, c.maxBytes, c.now())
}

// DeleteTempDraft performs a best-effort single DELETE of a temporary attachment draft
// with Prefer: IdType="ImmutableId" and zero automatic retry.
func (c *Client) DeleteTempDraft(
	ctx context.Context,
	target URL,
	token *auth.AccessToken,
) error {
	spec := requestSpec{
		method: http.MethodDelete,
		target: target,
		prefer: preferImmutableID,
	}
	resp, err := c.doOnce(ctx, spec, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	case http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case http.StatusForbidden:
		return ErrAccessDenied
	default:
		return ErrTransport
	}
}

// PutUploadChunk uploads one sequential byte range to a validated UploadSessionURL.
// It takes NO access token and sends NO Authorization header, disables redirects,
// and performs zero automatic retry.
func (c *Client) PutUploadChunk(
	ctx context.Context,
	target UploadSessionURL,
	start, total int64,
	chunk []byte,
	isFinal bool,
) error {
	if target.raw == "" {
		return ErrUnsafeLink
	}
	if len(chunk) == 0 || start < 0 || total <= 0 {
		return ErrInvalidRecord
	}
	end := start + int64(len(chunk)) - 1
	if end >= total {
		return ErrInvalidRecord
	}
	if err := c.acquireSlot(ctx); err != nil {
		return ErrAttachmentUploadCanceled
	}
	defer c.releaseSlot()

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.raw, bytes.NewReader(chunk))
	if err != nil {
		return ErrAttachmentUploadFailed
	}
	req.ContentLength = int64(len(chunk))
	req.Header.Set("Content-Length", strconv.Itoa(len(chunk)))
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
	req.Header.Set("User-Agent", userAgentHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ErrAttachmentUploadCanceled
		}
		return ErrAttachmentUploadFailed
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxErrorBodyBytes))
		_ = resp.Body.Close()
	}()

	return classifyUploadChunkResponse(resp, isFinal, c.now())
}

// DeleteUploadSession cancels an in-progress upload session. It takes NO access token,
// sends NO Authorization header, disables redirects, and performs zero automatic retry.
func (c *Client) DeleteUploadSession(
	ctx context.Context,
	target UploadSessionURL,
) error {
	if target.raw == "" {
		return ErrUnsafeLink
	}
	if err := c.acquireSlot(ctx); err != nil {
		return ErrTransport
	}
	defer c.releaseSlot()

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target.raw, nil)
	if err != nil {
		return ErrTransport
	}
	req.Header.Set("User-Agent", userAgentHeader)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ErrTransport
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxErrorBodyBytes))
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted, http.StatusNoContent, http.StatusNotFound, http.StatusGone:
		return nil
	default:
		return ErrTransport
	}
}

func (c *Client) doWithSafeRetry(
	ctx context.Context,
	spec requestSpec,
	token *auth.AccessToken,
) (*http.Response, error) {
	var attempt uint32
	for {
		resp, err := c.doOnce(ctx, spec, token)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusTooManyRequests || !spec.safeRead {
			return resp, nil
		}
		delay, shouldRetry, rateErr := DecideThrottleRetry(resp.Header, c.now(), attempt)
		_ = resp.Body.Close()
		if !shouldRetry {
			return nil, rateErr
		}
		if err := c.sleep(ctx, delay); err != nil {
			return nil, ErrTransport
		}
		attempt++
	}
}

func (c *Client) doOnce(
	ctx context.Context,
	spec requestSpec,
	token *auth.AccessToken,
) (*http.Response, error) {
	if spec.target.raw == "" {
		return nil, ErrUnsafeLink
	}
	authHeader, err := token.AuthorizationHeader()
	if err != nil {
		return nil, ErrInvalidToken
	}

	if err := c.acquireSlot(ctx); err != nil {
		if spec.uncertainErr == ErrAttachmentUploadFailed {
			return nil, ErrAttachmentUploadCanceled
		}
		return nil, ErrTransport
	}
	defer c.releaseSlot()

	httpReq, err := buildHTTPRequest(ctx, spec, authHeader)
	if err != nil {
		return nil, ErrTransport
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if spec.uncertainErr == ErrAttachmentUploadFailed && ctx.Err() != nil {
			return nil, ErrAttachmentUploadCanceled
		}
		if spec.uncertainErr != nil {
			return nil, spec.uncertainErr
		}
		return nil, ErrTransport
	}
	return resp, nil
}

func (c *Client) acquireSlot(ctx context.Context) error {
	select {
	case c.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) releaseSlot() {
	<-c.sem
}

func buildHTTPRequest(ctx context.Context, spec requestSpec, authHeader string) (*http.Request, error) {
	var bodyReader *bytes.Reader
	if spec.body != nil {
		bodyReader = bytes.NewReader(spec.body)
	}
	var req *http.Request
	var err error
	if bodyReader != nil {
		req, err = http.NewRequestWithContext(ctx, spec.method, spec.target.raw, bodyReader)
	} else {
		req, err = http.NewRequestWithContext(ctx, spec.method, spec.target.raw, nil)
	}
	if err != nil {
		return nil, err
	}
	if spec.zeroLength {
		req.ContentLength = 0
		req.Header.Set("Content-Length", "0")
	}
	req.Header.Set("Authorization", authHeader)
	req.Header.Set("User-Agent", userAgentHeader)
	if spec.jsonContentType {
		req.Header.Set("Content-Type", contentTypeApplicationJSON)
	}
	if spec.prefer != "" {
		req.Header.Set("Prefer", spec.prefer)
	}
	if spec.ifMatch != "" {
		req.Header.Set("If-Match", spec.ifMatch)
	}
	return req, nil
}

func classifyPostJSONResponse(
	op PostJSONOperation,
	resp *http.Response,
	maxBytes int64,
	now time.Time,
) ([]byte, error) {
	switch op {
	case PostMessageMove:
		return classifyMessageMove(resp, maxBytes, now)
	case PostMessageCopy:
		return classifyMessageCopy(resp, maxBytes)
	case PostMessagePermanentDelete:
		return nil, classifyMessagePermanentDelete(resp, now)
	case PostFolderReadBatch:
		return classifyFolderReadBatch(resp, maxBytes)
	case PostMessagePermanentDeleteBatch:
		return classifyBatch(resp, maxBytes, ErrMessagePermanentDeleteBatchOutcomeUnknown, ErrMessagePermanentDeleteBatchOutcomeUnknownInvalidateAccessToken)
	case PostMessageMoveBatch:
		return classifyBatch(resp, maxBytes, ErrMessageMoveBatchOutcomeUnknown, ErrMessageMoveBatchOutcomeUnknownInvalidateAccessToken)
	case PostFolderCreateRoot, PostFolderCreateChild:
		return classifyFolderCreate(op, resp, maxBytes)
	case PostFolderMove:
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, ErrFolderWriteOutcomeUnknown
		}
		return classifyFolderWrite(resp, maxBytes)
	case PostCalendarEventCreate:
		return classifyCalendarEventCreate(resp, maxBytes)
	case PostReplyAllDraftCreate, PostForwardDraftCreate:
		return classifyDraftCreate(resp, maxBytes, now)
	case PostServerDraftCreate:
		return classifyServerDraftCreate(resp, maxBytes, now)
	case PostAttachmentDraftCreate:
		return classifyAttachmentDraftCreate(resp, maxBytes, now)
	case PostAttachmentCreate, PostAttachmentUploadSession:
		return classifyAttachmentPreSendWrite(resp, maxBytes, now)
	case PostTranslateExchangeIDs:
		return classifyTranslateExchangeIDs(resp, maxBytes, now)
	case PostInferenceClassificationOverride:
		return classifyInferenceClassificationOverride(resp, maxBytes, now)
	default:
		return nil, ErrTransport
	}
}

func classifyPatchJSONResponse(
	op PatchOperation,
	resp *http.Response,
	maxBytes int64,
	now time.Time,
) ([]byte, error) {
	switch op {
	case PatchMessageUpdate:
		return classifyMessageUpdate(resp, maxBytes, now)
	case PatchCalendarEventUpdate:
		return classifyCalendarEventUpdate(resp, maxBytes, now)
	case PatchFolderRename:
		if resp.StatusCode == http.StatusTooManyRequests {
			return nil, ErrFolderWriteOutcomeUnknown
		}
		return classifyFolderWrite(resp, maxBytes)
	case PatchServerDraftUpdate:
		return classifyServerDraftUpdate(resp, maxBytes, now)
	default:
		return nil, ErrTransport
	}
}

func readPreferHeader(op ReadOperation) string {
	switch op {
	case ReadMessageBody, ReadCalendarEvent, ReadReplyContext, ReadServerDraft, ReadDraftByOperationID, ReadMessageAttachments:
		// ReadSearchMessages is absent on purpose: Graph ignores the header on
		// $search and returns REST ids, which the provider translates.
		return preferImmutableID
	case ReadForwardSource:
		return preferForwardSourceText
	default:
		return ""
	}
}

func postPreferHeader(op PostJSONOperation) string {
	switch op {
	case PostMessageMove,
		PostMessageCopy,
		PostMessagePermanentDelete,
		PostCalendarEventCreate,
		PostReplyAllDraftCreate,
		PostForwardDraftCreate,
		PostServerDraftCreate,
		PostAttachmentDraftCreate,
		PostAttachmentCreate,
		PostAttachmentUploadSession:
		return preferImmutableID
	default:
		return ""
	}
}

func patchPreferHeader(op PatchOperation) string {
	switch op {
	case PatchMessageUpdate, PatchCalendarEventUpdate, PatchServerDraftUpdate:
		return preferImmutableID
	default:
		return ""
	}
}

func postUncertainError(op PostJSONOperation) error {
	switch op {
	case PostMessageMove:
		return ErrMessageMoveOutcomeUnknown
	case PostMessageCopy:
		return ErrMessageCopyOutcomeUnknown
	case PostMessagePermanentDelete:
		return ErrMessagePermanentDeleteOutcomeUnknown
	case PostFolderReadBatch:
		return ErrFolderReadBatchOutcomeUnknown
	case PostMessagePermanentDeleteBatch:
		return ErrMessagePermanentDeleteBatchOutcomeUnknown
	case PostMessageMoveBatch:
		return ErrMessageMoveBatchOutcomeUnknown
	case PostFolderCreateRoot, PostFolderCreateChild, PostFolderMove:
		return ErrFolderWriteOutcomeUnknown
	case PostCalendarEventCreate:
		return ErrCalendarEventCreationOutcomeUnknown
	case PostReplyAllDraftCreate, PostForwardDraftCreate:
		return ErrSendOutcomeUnknown
	case PostInferenceClassificationOverride:
		return ErrSenderClassificationOutcomeUnknown
	case PostServerDraftCreate:
		return ErrDraftSaveOutcomeUnknown
	case PostAttachmentDraftCreate, PostAttachmentCreate, PostAttachmentUploadSession:
		return ErrAttachmentUploadFailed
	default:
		return ErrTransport
	}
}

func patchUncertainError(op PatchOperation) error {
	switch op {
	case PatchMessageUpdate:
		return ErrMessageUpdateOutcomeUnknown
	case PatchCalendarEventUpdate:
		return ErrCalendarEventUpdateOutcomeUnknown
	case PatchFolderRename:
		return ErrFolderWriteOutcomeUnknown
	case PatchServerDraftUpdate:
		return ErrDraftSaveOutcomeUnknown
	default:
		return ErrTransport
	}
}

// isValidETag validates an RFC 7232 entity-tag (strong `"..."` or weak `W/"..."`) without control chars.
func isValidETag(etag string) bool {
	if strings.HasPrefix(etag, `W/"`) {
		etag = etag[2:]
	}
	if len(etag) < 2 || etag[0] != '"' || etag[len(etag)-1] != '"' {
		return false
	}
	inner := etag[1 : len(etag)-1]
	for i := range len(inner) {
		b := inner[i]
		if b == '"' || b < 0x21 || b == 0x7f {
			return false
		}
	}
	return true
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
