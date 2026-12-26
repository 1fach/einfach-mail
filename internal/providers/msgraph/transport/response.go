package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"einfach-mail/internal/domain/shared"
)

const (
	MaxResponseBodyBytes   int64 = 8 * 1024 * 1024
	MaxMailPaginationBytes int64 = 64 * 1024 * 1024
	MaxErrorBodyBytes      int64 = 1 * 1024 * 1024
)

type ForwardSourceResponse struct {
	Body              []byte
	PreferenceApplied []string
}

// MessageDeltaTransportResponse holds a delta page body or a 410 Gone reset
// Location.
type MessageDeltaTransportResponse struct {
	Body          []byte
	IsReset       bool
	ResetLocation shared.Option[string]
}

type CalendarDeltaTransportResponse struct {
	Body          []byte
	IsReset       bool
	ResetLocation shared.Option[string]
	ResponseBytes int
}

func PreferenceAppliedContains(headers []string, token string) bool {
	for _, header := range headers {
		for _, part := range strings.Split(header, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func ParseCalendarResetLocation(headers http.Header) (shared.Option[string], error) {
	values := headers.Values("Location")
	if len(values) == 0 {
		return shared.None[string](), nil
	}
	if len(values) > 1 {
		return shared.None[string](), ErrUnsafeLink
	}
	location := values[0]
	if len(location) > MaxCalendarDeltaURLBytes {
		return shared.None[string](), ErrResponseTooLarge
	}
	if strings.TrimSpace(location) != location || location == "" {
		return shared.None[string](), ErrUnsafeLink
	}
	return shared.Some(location), nil
}

func readLimitedBody(resp *http.Response, maxBytes int64) ([]byte, error) {
	if resp.ContentLength > maxBytes {
		return nil, ErrResponseTooLarge
	}
	limited := io.LimitReader(resp.Body, maxBytes+1)
	buf, err := io.ReadAll(limited)
	if err != nil {
		return nil, ErrTransport
	}
	if int64(len(buf)) > maxBytes {
		return nil, ErrResponseTooLarge
	}
	return buf, nil
}

func classifyStandardRead(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case isSuccessStatus(resp.StatusCode):
		return readLimitedBody(resp, maxBytes)
	default:
		return nil, ErrTransport
	}
}

func classifySendMail(resp *http.Response, maxBytes int64, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return classifySendDenial(resp, maxBytes, ErrSendRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return NewRateLimitError(RetryAfterHint(resp.Header, now))
	case resp.StatusCode == http.StatusRequestTimeout:
		return ErrSendOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return classifySendDenial(resp, maxBytes, ErrSendRejected)
	default:
		return ErrSendOutcomeUnknown
	}
}

func classifyDraftSend(resp *http.Response, maxBytes int64, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return classifySendDenial(resp, maxBytes, ErrSendRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusAccepted:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil || len(body) != 0 {
			return ErrSendOutcomeUnknown
		}
		return nil
	case resp.StatusCode == http.StatusRequestTimeout:
		return ErrSendOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode) || isSuccessStatus(resp.StatusCode):
		return ErrSendOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return classifySendDenial(resp, maxBytes, ErrSendRejected)
	default:
		return ErrSendOutcomeUnknown
	}
}

func classifyDraftCreate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, classifySendDenial(resp, maxBytes, ErrSendRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusRequestTimeout:
		return nil, ErrSendOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode):
		return nil, ErrSendOutcomeUnknown
	case resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrSendOutcomeUnknown
		}
		return body, nil
	case isClientErrorStatus(resp.StatusCode):
		return nil, classifySendDenial(resp, maxBytes, ErrSendRejected)
	default:
		return nil, ErrSendOutcomeUnknown
	}
}

// classifyServerDraftCreate accepts only the documented 201. A 4xx other than the token,
// permission, throttle and timeout answers is a definite refusal. A timeout, a conflict, a
// server error, a redirect or an unexpected success may follow a draft that was created.
func classifyServerDraftCreate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, classifySendDenial(resp, maxBytes, ErrDraftSaveRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrDraftSaveOutcomeUnknown
		}
		return body, nil
	case isUncertainDraftWriteStatus(resp.StatusCode):
		return nil, ErrDraftSaveOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return nil, classifySendDenial(resp, maxBytes, ErrDraftSaveRejected)
	default:
		return nil, ErrDraftSaveOutcomeUnknown
	}
}

// classifyServerDraftUpdate accepts only the documented 200. A 404 or 412 means the draft
// is gone or changed, so nothing was written.
func classifyServerDraftUpdate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, classifySendDenial(resp, maxBytes, ErrDraftSaveRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed:
		return nil, ErrDraftChanged
	case resp.StatusCode == http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrDraftSaveOutcomeUnknown
		}
		return body, nil
	case isUncertainDraftWriteStatus(resp.StatusCode):
		return nil, ErrDraftSaveOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return nil, classifySendDenial(resp, maxBytes, ErrDraftSaveRejected)
	default:
		return nil, ErrDraftSaveOutcomeUnknown
	}
}

// classifyServerDraftDelete accepts only the documented 204. A 404 or 412 means the draft is
// gone or changed, so this request deleted nothing it should not have.
func classifyServerDraftDelete(resp *http.Response, _ int64, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed:
		return ErrDraftChanged
	case isUncertainDraftWriteStatus(resp.StatusCode):
		return ErrDraftDiscardOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return ErrDraftDiscardRejected
	default:
		return ErrDraftDiscardOutcomeUnknown
	}
}

// classifyDraftAttachmentDelete accepts only the documented 204. A 404 means the draft or
// the file is gone, so this request removed nothing.
func classifyDraftAttachmentDelete(resp *http.Response, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound:
		return ErrDraftChanged
	case isUncertainDraftWriteStatus(resp.StatusCode):
		return ErrDraftSaveOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return ErrDraftSaveRejected
	default:
		return ErrDraftSaveOutcomeUnknown
	}
}

func isUncertainDraftWriteStatus(code int) bool {
	return code == http.StatusRequestTimeout || code == http.StatusConflict ||
		isServerErrorStatus(code) || isRedirectionStatus(code)
}

// senderRejectionCodes are the Graph error codes that mean the From address was
// refused, not that the account may not send at all.
var senderRejectionCodes = []string{
	"ErrorSendAsDenied",
	"ErrorSendAsNotAllowed",
	"ErrorInvalidSender",
	"ErrorCannotUseFromAddress",
}

// sendBlockCodes are the error codes that mean the service blocks this account from sending.
// ErrorAccountDisabled and ErrorSubmissionQuotaExceeded are in the Exchange Web Services
// response code reference. ErrorAccountSuspend is only known from reports of Outlook.com
// refusing a send with 403.
var sendBlockCodes = []string{
	"ErrorAccountSuspend",
	"ErrorAccountDisabled",
	"ErrorSubmissionQuotaExceeded",
}

// mailboxFullCode is in the Exchange Web Services response code reference as the mailbox
// quota being exceeded.
const mailboxFullCode = "ErrorQuotaExceeded"

// sendPermissionCodes are the error codes that mean the signed-in account lacks the right
// to send. ErrorAccessDenied is in the Exchange Web Services response code reference.
// accessDenied is in the Microsoft Graph SDK error code list.
var sendPermissionCodes = []string{
	"ErrorAccessDenied",
	"accessDenied",
}

func hasCode(codes []string, code string) bool {
	return slices.ContainsFunc(codes, func(known string) bool { return strings.EqualFold(known, code) })
}

// classifySendDenial classifies a client-error response to a request that sends or prepares
// a message by the Graph error code alone. The message text is never read into the result.
// A refused sender is ErrSenderRejected and a blocked account is ErrSendBlocked, whatever the
// status, and a full mailbox is ErrMailboxFull. A 403 is ErrAccessDenied only for a known
// permission code. Any other 403, and one whose body cannot be read or does not validate, is
// ErrSendRefused, because the reason is not known. A client error with another status is the
// given rejection.
func classifySendDenial(resp *http.Response, maxBytes int64, rejection error) error {
	var code string
	if body, err := readLimitedBody(resp, min(maxBytes, MaxErrorBodyBytes)); err == nil {
		code, _ = graphErrorCode(body)
	}
	switch {
	case hasCode(senderRejectionCodes, code):
		return ErrSenderRejected
	case hasCode(sendBlockCodes, code):
		return ErrSendBlocked
	case strings.EqualFold(code, mailboxFullCode):
		return ErrMailboxFull
	case resp.StatusCode != http.StatusForbidden:
		return rejection
	case hasCode(sendPermissionCodes, code):
		return ErrAccessDenied
	default:
		return ErrSendRefused
	}
}

// classifyTranslateExchangeIDs classifies the id translation. It is a read, so
// every failure is a plain transport failure, never a write-outcome-unknown.
func classifyTranslateExchangeIDs(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrTransport
		}
		return body, nil
	default:
		return nil, ErrTransport
	}
}

func classifyMessageMove(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	if resp.StatusCode == http.StatusCreated {
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrMessageMoveOutcomeUnknown
		}
		return body, nil
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusRequestTimeout:
		return nil, ErrMessageMoveOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isSuccessStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode):
		return nil, ErrMessageMoveOutcomeUnknown
	default:
		return nil, ErrTransport
	}
}

func classifyMessageCopy(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrMessageCopyOutcomeUnknown
		}
		return body, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout:
		return nil, ErrMessageCopyOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		body, err := readLimitedBody(resp, min(maxBytes, MaxErrorBodyBytes))
		if err == nil && isValidGraphErrorResponse(body) {
			return nil, ErrTransport
		}
		return nil, ErrMessageCopyOutcomeUnknown
	default:
		return nil, ErrMessageCopyOutcomeUnknown
	}
}

func classifyFolderReadBatch(resp *http.Response, maxBytes int64) ([]byte, error) {
	return classifyBatch(resp, maxBytes, ErrFolderReadBatchOutcomeUnknown, ErrFolderReadBatchOutcomeUnknownInvalidateAccessToken)
}

// classifyBatch accepts only a 200 $batch envelope. Any other answer may follow
// sub-requests that ran, so it is an unknown outcome. A rejected token also
// tells the caller to drop it.
func classifyBatch(resp *http.Response, maxBytes int64, unknown, unknownInvalidate error) ([]byte, error) {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, unknownInvalidate
	}
	if resp.StatusCode != http.StatusOK {
		return nil, unknown
	}
	body, err := readLimitedBody(resp, maxBytes)
	if err != nil {
		return nil, unknown
	}
	return body, nil
}

func classifyFolderCreate(op PostJSONOperation, resp *http.Response, maxBytes int64) ([]byte, error) {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrFolderCreateOutcomeUnknownInvalidateAccessToken
	}
	accepted := (op == PostFolderCreateRoot && resp.StatusCode == http.StatusCreated) ||
		(op == PostFolderCreateChild && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated))
	if !accepted {
		return nil, ErrFolderWriteOutcomeUnknown
	}
	body, err := readLimitedBody(resp, maxBytes)
	if err != nil {
		return nil, ErrFolderWriteOutcomeUnknown
	}
	return body, nil
}

func classifyFolderWrite(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case http.StatusForbidden:
		return nil, ErrAccessDenied
	case http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrFolderWriteOutcomeUnknown
		}
		return body, nil
	default:
		return nil, ErrFolderWriteOutcomeUnknown
	}
}

// classifyFolderMove accepts 200 OK and 201 Created: Microsoft Learn documents
// 200, but Outlook.com answers a successful folder move with 201. Every other
// status may follow a move that happened, so it is outcome-unknown.
func classifyFolderMove(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case http.StatusForbidden:
		return nil, ErrAccessDenied
	case http.StatusOK, http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrFolderWriteOutcomeUnknown
		}
		return body, nil
	default:
		return nil, ErrFolderWriteOutcomeUnknown
	}
}

func classifyMessageUpdate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrMessageUpdateOutcomeUnknown
		}
		return body, nil
	case isSuccessStatus(resp.StatusCode) || isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode) || resp.StatusCode == http.StatusRequestTimeout:
		return nil, ErrMessageUpdateOutcomeUnknown
	default:
		return nil, ErrTransport
	}
}

// classifyInferenceClassificationOverride accepts the documented 201 and the 200
// Graph answers when a rule for the sender already exists. A 4xx other than the
// token, permission and throttle answers is a definite refusal. Any other
// answer, or a body that cannot be read, may follow a rule that was saved.
func classifyInferenceClassificationOverride(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrSenderClassificationOutcomeUnknown
		}
		return body, nil
	case isClientErrorStatus(resp.StatusCode) && resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusConflict:
		return nil, ErrTransport
	default:
		return nil, ErrSenderClassificationOutcomeUnknown
	}
}

func classifyCalendarEventCreate(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusConflict:
		return nil, ErrCalendarEventCreationOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode):
		return nil, ErrCalendarEventCreationOutcomeUnknown
	case resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrCalendarEventCreationOutcomeUnknown
		}
		return body, nil
	case isClientErrorStatus(resp.StatusCode):
		return nil, ErrCalendarEventCreationRejected
	default:
		return nil, ErrCalendarEventCreationOutcomeUnknown
	}
}

func classifyCalendarEventUpdate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed:
		return nil, ErrCalendarEventChanged
	case resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusRequestTimeout:
		return nil, ErrCalendarEventUpdateOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode):
		return nil, ErrCalendarEventUpdateOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return nil, ErrCalendarEventUpdateRejected
	case resp.StatusCode == http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrCalendarEventUpdateOutcomeUnknown
		}
		return body, nil
	case isSuccessStatus(resp.StatusCode):
		return nil, ErrCalendarEventUpdateOutcomeUnknown
	default:
		return nil, ErrInvalidResponse
	}
}

// classifyMessagePermanentDelete accepts only the documented 204. A 404 is a
// definite refusal: the message was not deleted by this request. Any other
// answer, including an unexpected 2xx, may follow a delete that happened.
func classifyMessagePermanentDelete(resp *http.Response, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound:
		return ErrMessageNotFound
	case isClientErrorStatus(resp.StatusCode) && resp.StatusCode != http.StatusRequestTimeout:
		return ErrTransport
	default:
		return ErrMessagePermanentDeleteOutcomeUnknown
	}
}

func classifyCalendarEventDelete(resp *http.Response, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusNoContent:
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed:
		return ErrCalendarEventChanged
	case resp.StatusCode == http.StatusRequestTimeout:
		return ErrCalendarEventDeletionOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode) || isSuccessStatus(resp.StatusCode):
		return ErrCalendarEventDeletionOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return ErrCalendarEventDeletionRejected
	default:
		return ErrCalendarEventDeletionOutcomeUnknown
	}
}

// classifyCalendarEventResponse accepts only the documented 202 with an empty body.
// The server applies the response afterwards, so any other success, a redirect, a
// timeout, a conflict or a server error may follow a response that was accepted.
func classifyCalendarEventResponse(resp *http.Response, maxBytes int64, now time.Time) error {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return ErrAccessDenied
	case resp.StatusCode == http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusPreconditionFailed:
		return ErrCalendarEventChanged
	case resp.StatusCode == http.StatusAccepted:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil || len(body) != 0 {
			return ErrCalendarEventResponseOutcomeUnknown
		}
		return nil
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusConflict:
		return ErrCalendarEventResponseOutcomeUnknown
	case isServerErrorStatus(resp.StatusCode) || isRedirectionStatus(resp.StatusCode) || isSuccessStatus(resp.StatusCode):
		return ErrCalendarEventResponseOutcomeUnknown
	case isClientErrorStatus(resp.StatusCode):
		return ErrCalendarEventResponseRejected
	default:
		return ErrCalendarEventResponseOutcomeUnknown
	}
}

func classifyCalendarDeltaContinuation(resp *http.Response, maxBytes int64) (CalendarDeltaTransportResponse, error) {
	if resp.StatusCode == http.StatusGone {
		locOpt, err := ParseCalendarResetLocation(resp.Header)
		if err != nil {
			return CalendarDeltaTransportResponse{}, err
		}
		loc, hasLoc := locOpt.Get()
		if !hasLoc {
			return CalendarDeltaTransportResponse{}, ErrTransport
		}
		return CalendarDeltaTransportResponse{
			IsReset:       true,
			ResetLocation: locOpt,
			ResponseBytes: len(loc),
		}, nil
	}

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return CalendarDeltaTransportResponse{}, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return CalendarDeltaTransportResponse{}, ErrAccessDenied
	case isSuccessStatus(resp.StatusCode):
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return CalendarDeltaTransportResponse{}, err
		}
		return CalendarDeltaTransportResponse{Body: body, ResponseBytes: len(body)}, nil
	case isClientErrorStatus(resp.StatusCode):
		locOpt, locErr := ParseCalendarResetLocation(resp.Header)
		body, err := readLimitedBody(resp, min(maxBytes, MaxErrorBodyBytes))
		if err != nil {
			if errors.Is(err, ErrResponseTooLarge) {
				return CalendarDeltaTransportResponse{}, ErrTransport
			}
			return CalendarDeltaTransportResponse{}, err
		}
		if !isSyncStateNotFound(body) {
			if resp.StatusCode == http.StatusRequestTimeout {
				return CalendarDeltaTransportResponse{}, ErrTransport
			}
			return CalendarDeltaTransportResponse{}, ErrDeltaCursorRejected
		}
		if locErr != nil {
			return CalendarDeltaTransportResponse{}, locErr
		}
		locLen := 0
		if loc, ok := locOpt.Get(); ok {
			locLen = len(loc)
		}
		return CalendarDeltaTransportResponse{
			IsReset:       true,
			ResetLocation: locOpt,
			ResponseBytes: len(body) + locLen,
		}, nil
	default:
		return CalendarDeltaTransportResponse{}, ErrTransport
	}
}

// classifyFolderDeltaContinuation reads a folder delta continuation response.
// HTTP 410, and a client error whose Graph error code says the saved sync state
// is gone, reject the cursor. Any other failure is an ordinary read failure.
func classifyFolderDeltaContinuation(resp *http.Response, maxBytes int64) ([]byte, error) {
	if resp.StatusCode == http.StatusGone {
		return nil, ErrDeltaCursorRejected
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
		!isClientErrorStatus(resp.StatusCode) {
		return classifyStandardRead(resp, maxBytes)
	}
	body, err := readLimitedBody(resp, min(maxBytes, MaxErrorBodyBytes))
	if err != nil {
		return nil, ErrTransport
	}
	if code, valid := graphErrorCode(body); valid && isFolderDeltaResetCode(code) {
		return nil, ErrDeltaCursorRejected
	}
	return nil, ErrTransport
}

func isFolderDeltaResetCode(code string) bool {
	return strings.EqualFold(code, "syncStateNotFound") || strings.EqualFold(code, "resyncRequired")
}

func isSyncStateNotFound(body []byte) bool {
	var envelope struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false
	}
	return envelope.Error != nil && envelope.Error.Code == "syncStateNotFound"
}

func isValidGraphErrorResponse(body []byte) bool {
	_, valid := graphErrorCode(body)
	return valid
}

// graphErrorCode returns the error code of a body that is exactly one Graph
// error envelope. For anything else it returns an empty code and false.
func graphErrorCode(body []byte) (string, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil || len(top) != 1 {
		return "", false
	}
	rawErr, ok := top["error"]
	if !ok {
		return "", false
	}
	var errObj map[string]json.RawMessage
	if err := json.Unmarshal(rawErr, &errObj); err != nil {
		return "", false
	}
	var code string
	var message string
	if rawCode, ok := errObj["code"]; !ok || json.Unmarshal(rawCode, &code) != nil || strings.TrimSpace(code) == "" {
		return "", false
	}
	if rawMsg, ok := errObj["message"]; !ok || json.Unmarshal(rawMsg, &message) != nil {
		return "", false
	}
	return code, true
}

func classifyAttachmentValueRead(resp *http.Response, maxBytes int64) ([]byte, error) {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case http.StatusForbidden:
		return nil, ErrAccessDenied
	case http.StatusNotFound:
		return nil, ErrAttachmentNotFound
	case http.StatusOK:
		body, err := readLimitedBody(resp, maxBytes)
		if errors.Is(err, ErrResponseTooLarge) {
			return nil, ErrAttachmentTooLarge
		}
		return body, err
	default:
		return nil, ErrTransport
	}
}

// classifyAttachmentDraftCreate classifies POST /v1.0/me/messages when preparing a
// temporary draft for a message with attachments. Because SendDraft has not been
// dispatched yet, failures never yield ErrSendOutcomeUnknown.
func classifyAttachmentDraftCreate(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case resp.StatusCode == http.StatusForbidden:
		return nil, classifySendDenial(resp, maxBytes, ErrSendRejected)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		return nil, ErrAttachmentTooLarge
	case resp.StatusCode == http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrAttachmentUploadFailed
		}
		return body, nil
	case isClientErrorStatus(resp.StatusCode):
		return nil, classifySendDenial(resp, maxBytes, ErrSendRejected)
	default:
		return nil, ErrAttachmentUploadFailed
	}
}

// classifyAttachmentPreSendWrite classifies POST /attachments and
// POST /attachments/createUploadSession before SendDraft is dispatched.
// Never returns ErrSendOutcomeUnknown.
func classifyAttachmentPreSendWrite(resp *http.Response, maxBytes int64, now time.Time) ([]byte, error) {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, ErrAccessTokenRejected
	case http.StatusForbidden:
		return nil, classifySendDenial(resp, maxBytes, ErrAttachmentUploadFailed)
	case http.StatusTooManyRequests:
		return nil, RateLimitErrorFromHeaders(resp.Header, now)
	case http.StatusRequestEntityTooLarge:
		return nil, ErrAttachmentTooLarge
	case http.StatusNotFound:
		return nil, ErrMessageNotFound
	case http.StatusOK, http.StatusCreated:
		body, err := readLimitedBody(resp, maxBytes)
		if err != nil {
			return nil, ErrAttachmentUploadFailed
		}
		return body, nil
	default:
		return nil, ErrAttachmentUploadFailed
	}
}

func classifyUploadChunkResponse(resp *http.Response, isFinal bool, now time.Time) error {
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusCreated:
		if isFinal {
			return nil
		}
		return ErrAttachmentUploadFailed
	case http.StatusAccepted:
		if !isFinal {
			return nil
		}
		return ErrAttachmentUploadFailed
	case http.StatusRequestEntityTooLarge:
		return ErrAttachmentTooLarge
	case http.StatusTooManyRequests:
		return RateLimitErrorFromHeaders(resp.Header, now)
	default:
		return ErrAttachmentUploadFailed
	}
}

func isSuccessStatus(code int) bool     { return code >= 200 && code <= 299 }
func isRedirectionStatus(code int) bool { return code >= 300 && code <= 399 }
func isClientErrorStatus(code int) bool { return code >= 400 && code <= 499 }
func isServerErrorStatus(code int) bool { return code >= 500 && code <= 599 }
