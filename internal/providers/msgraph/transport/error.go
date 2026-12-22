// Package transport provides a hardened HTTPS Microsoft Graph v1.0 HTTP client,
// authority and opaque-link validation (ADRs 0006, 0032, 0036), bounded Retry-After
// retries strictly limited to safe reads, zero automatic retry on writes, and
// bounded response reading.
package transport

import (
	"errors"
	"time"

	"einfach-mail/internal/domain/shared"
)

var (
	// ErrTransport reports a network, TLS, redirect, or unexpected HTTP status failure.
	ErrTransport = errors.New("microsoft graph transport error")
	// ErrInvalidToken reports an empty or malformed bearer access token.
	ErrInvalidToken = errors.New("invalid microsoft graph access token")
	// ErrAccessTokenRejected reports HTTP 401 Unauthorized from Microsoft Graph.
	ErrAccessTokenRejected = errors.New("microsoft graph access token rejected")
	// ErrAccessDenied reports HTTP 403 Forbidden from Microsoft Graph.
	ErrAccessDenied = errors.New("microsoft graph access denied")
	// ErrRateLimited reports HTTP 429 Too Many Requests from Microsoft Graph.
	ErrRateLimited = errors.New("microsoft graph rate limited")
	// ErrSearchRejected reports HTTP 400 for a message search: the server refused the
	// $search request. The response body is never read, because it may echo the query.
	ErrSearchRejected = errors.New("microsoft graph rejected the message search")
	// ErrDeltaCursorRejected reports a calendar or folder delta continuation that Graph
	// refused, so the saved cursor cannot be reused: a calendar client error other than a
	// documented reset, or a folder delta 410 or sync-state error.
	ErrDeltaCursorRejected = errors.New("microsoft graph rejected the delta cursor")

	// ErrMessageUpdateOutcomeUnknown reports an uncertain message PATCH outcome.
	ErrMessageUpdateOutcomeUnknown = errors.New("message update outcome unknown")
	// ErrFolderReadBatchOutcomeUnknown reports an uncertain mark-folder-read batch outcome.
	ErrFolderReadBatchOutcomeUnknown = errors.New("folder read batch outcome unknown")
	// ErrFolderReadBatchOutcomeUnknownInvalidateAccessToken reports an uncertain batch outcome
	// on 401/403 where the caller must also invalidate the cached access token.
	ErrFolderReadBatchOutcomeUnknownInvalidateAccessToken = errors.New("folder read batch outcome unknown; invalidate access token")
	// ErrFolderWriteOutcomeUnknown reports an uncertain folder create, rename, move, or delete outcome.
	ErrFolderWriteOutcomeUnknown = errors.New("folder write outcome unknown")
	// ErrFolderCreateOutcomeUnknownInvalidateAccessToken reports an uncertain folder creation
	// on 401/403 where the caller must also invalidate the cached access token.
	ErrFolderCreateOutcomeUnknownInvalidateAccessToken = errors.New("folder create outcome unknown; invalidate access token")
	// ErrReadReceiptRisk reports a message that requested, or may request, a read receipt
	// that a mark-read or an empty-folder move could send.
	ErrReadReceiptRisk = errors.New("message may trigger read receipt")

	// ErrSendRejected reports an explicit client-side rejection of a send or draft-create request.
	ErrSendRejected = errors.New("mail send rejected")
	// ErrSenderRejected reports that Graph definitively refused the message's
	// From address. Nothing was sent. It is not ErrAccessDenied: the account may
	// still send as itself.
	ErrSenderRejected = errors.New("graph sender address rejected")
	// ErrSendOutcomeUnknown reports an uncertain send, reply, or draft-create outcome.
	ErrSendOutcomeUnknown = errors.New("mail send outcome unknown")
	// ErrMessageMoveOutcomeUnknown reports an uncertain message move outcome.
	ErrMessageMoveOutcomeUnknown = errors.New("message move outcome unknown")
	// ErrMessageCopyOutcomeUnknown reports an uncertain message copy outcome.
	ErrMessageCopyOutcomeUnknown = errors.New("message copy outcome unknown")
	// ErrMessageMoveBatchOutcomeUnknown reports a message move $batch whose
	// sub-requests may have run.
	ErrMessageMoveBatchOutcomeUnknown = errors.New("message move batch outcome unknown")
	// ErrMessageMoveBatchOutcomeUnknownInvalidateAccessToken is the same
	// outcome after a rejected token, which the caller must drop.
	ErrMessageMoveBatchOutcomeUnknownInvalidateAccessToken = errors.New("message move batch outcome unknown; invalidate access token")
	// ErrMessagePermanentDeleteBatchOutcomeUnknown reports a permanentDelete $batch whose
	// sub-requests may have run.
	ErrMessagePermanentDeleteBatchOutcomeUnknown = errors.New("message permanent delete batch outcome unknown")
	// ErrMessagePermanentDeleteBatchOutcomeUnknownInvalidateAccessToken is the same
	// outcome after a rejected token, which the caller must drop.
	ErrMessagePermanentDeleteBatchOutcomeUnknownInvalidateAccessToken = errors.New("message permanent delete batch outcome unknown; invalidate access token")
	// ErrMessagePermanentDeleteOutcomeUnknown reports an uncertain permanent delete outcome.
	ErrMessagePermanentDeleteOutcomeUnknown = errors.New("message permanent delete outcome unknown")
	// ErrSenderClassificationOutcomeUnknown reports an uncertain sender
	// classification override POST outcome.
	ErrSenderClassificationOutcomeUnknown = errors.New("sender classification override outcome unknown")
	// ErrFolderNotFound reports that Graph has no such folder (HTTP 404 on a folder read).
	ErrFolderNotFound = errors.New("folder not found")
	// ErrCalendarNotFound reports that Graph has no such calendar (HTTP 404 on its first delta request).
	ErrCalendarNotFound = errors.New("calendar not found")
	// ErrMessageNotFound reports that Graph has no such message, so a write did nothing.
	ErrMessageNotFound = errors.New("message not found")
	// ErrAttachmentNotFound reports that Graph has no such attachment (HTTP 404).
	ErrAttachmentNotFound = errors.New("attachment not found")
	// ErrAttachmentTooLarge reports an attachment exceeding the allowed size limit (HTTP 413 or byte cap).
	ErrAttachmentTooLarge = errors.New("attachment too large")
	// ErrAttachmentUploadFailed reports a pre-send attachment draft/upload failure before dispatch.
	ErrAttachmentUploadFailed = errors.New("attachment upload failed")
	// ErrAttachmentUploadCanceled reports that a pre-send attachment upload was canceled before dispatch.
	ErrAttachmentUploadCanceled = errors.New("attachment upload canceled")

	// ErrCalendarEventCreationRejected reports an explicit client-side rejection of event creation.
	ErrCalendarEventCreationRejected = errors.New("calendar event creation rejected")
	// ErrCalendarEventCreationOutcomeUnknown reports an uncertain calendar event creation outcome.
	ErrCalendarEventCreationOutcomeUnknown = errors.New("calendar event creation outcome unknown")
	// ErrCalendarEventUpdateRejected reports an explicit client-side rejection of an event update.
	ErrCalendarEventUpdateRejected = errors.New("calendar event update rejected")
	// ErrCalendarEventUpdateOutcomeUnknown reports an uncertain calendar event update outcome.
	ErrCalendarEventUpdateOutcomeUnknown = errors.New("calendar event update outcome unknown")
	// ErrCalendarEventDeletionRejected reports an explicit client-side rejection of event deletion.
	ErrCalendarEventDeletionRejected = errors.New("calendar event deletion rejected")
	// ErrCalendarEventDeletionOutcomeUnknown reports an uncertain calendar event deletion outcome.
	ErrCalendarEventDeletionOutcomeUnknown = errors.New("calendar event deletion outcome unknown")
	// ErrCalendarEventNotRespondable reports a calendar event that is not an invitation the
	// user can answer: organized by the user, cancelled, or of another shape.
	ErrCalendarEventNotRespondable = errors.New("calendar event is not respondable")
	// ErrCalendarEventResponseRejected reports an explicit client-side rejection of a meeting response.
	ErrCalendarEventResponseRejected = errors.New("calendar event response rejected")
	// ErrCalendarEventResponseOutcomeUnknown reports an uncertain meeting response outcome.
	ErrCalendarEventResponseOutcomeUnknown = errors.New("calendar event response outcome unknown")
	// ErrCalendarEventNotEditable reports a calendar event outside the editable write shape.
	ErrCalendarEventNotEditable = errors.New("calendar event is not editable")
	// ErrCalendarEventChanged reports a calendar event deleted or modified concurrently (404/412/version drift).
	ErrCalendarEventChanged = errors.New("calendar event changed on server")

	// ErrDraftSaveRejected reports a definite refusal of a draft create or update.
	ErrDraftSaveRejected = errors.New("draft save rejected")
	// ErrDraftSaveOutcomeUnknown reports a draft create or update that may have been applied.
	ErrDraftSaveOutcomeUnknown = errors.New("draft save outcome unknown")
	// ErrDraftDiscardRejected reports a definite refusal of a draft delete.
	ErrDraftDiscardRejected = errors.New("draft discard rejected")
	// ErrDraftDiscardOutcomeUnknown reports a draft delete that may have been applied.
	ErrDraftDiscardOutcomeUnknown = errors.New("draft discard outcome unknown")
	// ErrDraftChanged reports a draft that is gone or no longer at the version the caller
	// holds (404, 412 or a change key that moved).
	ErrDraftChanged = errors.New("draft changed on server")
	// ErrDraftNotEditable reports a draft whose server copy holds more than the composer can
	// show, so saving it would drop content.
	ErrDraftNotEditable = errors.New("draft is not editable")
	// ErrDraftNotFound reports that no draft carries the requested operation tag.
	ErrDraftNotFound = errors.New("draft not found")

	// ErrInvalidResponse reports a malformed or contract-violating Graph HTTP/JSON response.
	ErrInvalidResponse = errors.New("invalid microsoft graph response")
	// ErrUnsafeLink reports a non-HTTPS, cross-origin, path-escaping, or malformed Graph link.
	ErrUnsafeLink = errors.New("unsafe microsoft graph link")
	// ErrInvalidRecord reports a Graph JSON record that violates domain invariants.
	ErrInvalidRecord = errors.New("invalid microsoft graph record")
	// ErrResponseTooLarge reports a response body or reset Location exceeding configured limits.
	ErrResponseTooLarge = errors.New("microsoft graph response too large")
	// ErrPaginationLimitExceeded reports a pagination traversal exceeding page or byte budgets.
	ErrPaginationLimitExceeded = errors.New("microsoft graph pagination limit exceeded")
)

// RateLimitError carries an optional server-specified Retry-After delay alongside ErrRateLimited.
type RateLimitError struct {
	RetryAfter shared.Option[time.Duration]
}

// Error returns a static, PII-free error description.
func (*RateLimitError) Error() string {
	return ErrRateLimited.Error()
}

// Unwrap allows errors.Is(err, ErrRateLimited) matching.
func (*RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// NewRateLimitError constructs a RateLimitError with an optional retry-after duration.
func NewRateLimitError(retryAfter shared.Option[time.Duration]) error {
	return &RateLimitError{RetryAfter: retryAfter}
}
