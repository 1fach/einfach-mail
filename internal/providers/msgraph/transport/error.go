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
	ErrTransport           = errors.New("microsoft graph transport error")
	ErrInvalidToken        = errors.New("invalid microsoft graph access token")
	ErrAccessTokenRejected = errors.New("microsoft graph access token rejected")
	ErrAccessDenied        = errors.New("microsoft graph access denied")
	ErrRateLimited         = errors.New("microsoft graph rate limited")
	// ErrSearchRejected reports HTTP 400 for a message search: the server refused the
	// $search request. The response body is never read, because it may echo the query.
	ErrSearchRejected = errors.New("microsoft graph rejected the message search")
	// ErrDeltaCursorRejected reports a calendar or folder delta continuation that Graph
	// refused, so the saved cursor cannot be reused: a calendar client error other than a
	// documented reset, or a folder delta 410 or sync-state error.
	ErrDeltaCursorRejected = errors.New("microsoft graph rejected the delta cursor")

	// An OutcomeUnknown error means the write may have been applied. The
	// InvalidateAccessToken variants also require the caller to drop the cached
	// access token.
	ErrMessageUpdateOutcomeUnknown                        = errors.New("message update outcome unknown")
	ErrFolderReadBatchOutcomeUnknown                      = errors.New("folder read batch outcome unknown")
	ErrFolderReadBatchOutcomeUnknownInvalidateAccessToken = errors.New("folder read batch outcome unknown; invalidate access token")
	ErrFolderWriteOutcomeUnknown                          = errors.New("folder write outcome unknown")
	ErrFolderCreateOutcomeUnknownInvalidateAccessToken    = errors.New("folder create outcome unknown; invalidate access token")
	// ErrReadReceiptRisk reports a message that requested, or may request, a read receipt
	// that a mark-read or an empty-folder move could send.
	ErrReadReceiptRisk = errors.New("message may trigger read receipt")

	// ErrSendRejected reports an explicit client-side rejection of a send or draft-create request.
	ErrSendRejected = errors.New("mail send rejected")
	// ErrSenderRejected reports that Graph definitively refused the message's
	// From address. Nothing was sent. It is not ErrAccessDenied: the account may
	// still send as itself.
	ErrSenderRejected = errors.New("graph sender address rejected")
	// ErrSendBlocked reports that Graph definitively refused the send because it blocks the
	// account from sending, by a code from a fixed list. Nothing was sent.
	ErrSendBlocked = errors.New("graph blocked this account from sending")
	// ErrMailboxFull reports that Graph definitively refused a send or a draft save because
	// the mailbox is full. Nothing was sent or written.
	ErrMailboxFull = errors.New("graph mailbox full")
	// ErrSendRefused reports a 403 for a send whose error code is not on any fixed list.
	// Nothing was sent. The reason is not known, so it is not ErrAccessDenied.
	ErrSendRefused                                                    = errors.New("graph refused the send for an unknown reason")
	ErrSendOutcomeUnknown                                             = errors.New("mail send outcome unknown")
	ErrMessageMoveOutcomeUnknown                                      = errors.New("message move outcome unknown")
	ErrMessageCopyOutcomeUnknown                                      = errors.New("message copy outcome unknown")
	ErrMessageMoveBatchOutcomeUnknown                                 = errors.New("message move batch outcome unknown")
	ErrMessageMoveBatchOutcomeUnknownInvalidateAccessToken            = errors.New("message move batch outcome unknown; invalidate access token")
	ErrMessagePermanentDeleteBatchOutcomeUnknown                      = errors.New("message permanent delete batch outcome unknown")
	ErrMessagePermanentDeleteBatchOutcomeUnknownInvalidateAccessToken = errors.New("message permanent delete batch outcome unknown; invalidate access token")
	ErrMessagePermanentDeleteOutcomeUnknown                           = errors.New("message permanent delete outcome unknown")
	ErrSenderClassificationOutcomeUnknown                             = errors.New("sender classification override outcome unknown")
	// ErrFolderNotFound is a 404 on a folder read.
	ErrFolderNotFound = errors.New("folder not found")
	// ErrCalendarNotFound is a 404 on the calendar's first delta request.
	ErrCalendarNotFound = errors.New("calendar not found")
	// ErrMessageNotFound reports that Graph has no such message, so a write did nothing.
	ErrMessageNotFound    = errors.New("message not found")
	ErrAttachmentNotFound = errors.New("attachment not found")
	// ErrAttachmentTooLarge reports an attachment exceeding the allowed size limit (HTTP 413 or byte cap).
	ErrAttachmentTooLarge = errors.New("attachment too large")
	// ErrAttachmentUploadFailed reports a pre-send attachment draft/upload failure before dispatch.
	ErrAttachmentUploadFailed = errors.New("attachment upload failed")
	// ErrAttachmentUploadCanceled reports that a pre-send attachment upload was canceled before dispatch.
	ErrAttachmentUploadCanceled = errors.New("attachment upload canceled")

	// A Rejected error is a definite refusal. An OutcomeUnknown error means the
	// write may have been applied.
	ErrCalendarEventCreationRejected       = errors.New("calendar event creation rejected")
	ErrCalendarEventCreationOutcomeUnknown = errors.New("calendar event creation outcome unknown")
	ErrCalendarEventUpdateRejected         = errors.New("calendar event update rejected")
	ErrCalendarEventUpdateOutcomeUnknown   = errors.New("calendar event update outcome unknown")
	ErrCalendarEventDeletionRejected       = errors.New("calendar event deletion rejected")
	ErrCalendarEventDeletionOutcomeUnknown = errors.New("calendar event deletion outcome unknown")
	// ErrCalendarEventNotRespondable reports a calendar event that is not an invitation the
	// user can answer: organized by the user, cancelled, or of another shape.
	ErrCalendarEventNotRespondable         = errors.New("calendar event is not respondable")
	ErrCalendarEventResponseRejected       = errors.New("calendar event response rejected")
	ErrCalendarEventResponseOutcomeUnknown = errors.New("calendar event response outcome unknown")
	ErrCalendarEventNotEditable            = errors.New("calendar event is not editable")
	// ErrCalendarEventChanged reports a calendar event deleted or modified concurrently (404/412/version drift).
	ErrCalendarEventChanged = errors.New("calendar event changed on server")

	ErrDraftSaveRejected          = errors.New("draft save rejected")
	ErrDraftSaveOutcomeUnknown    = errors.New("draft save outcome unknown")
	ErrDraftDiscardRejected       = errors.New("draft discard rejected")
	ErrDraftDiscardOutcomeUnknown = errors.New("draft discard outcome unknown")
	// ErrDraftChanged reports a draft that is gone or no longer at the version the caller
	// holds (404, 412 or a change key that moved).
	ErrDraftChanged = errors.New("draft changed on server")
	// ErrDraftNotEditable reports a draft whose server copy holds more than the composer can
	// show, so saving it would drop content.
	ErrDraftNotEditable = errors.New("draft is not editable")
	ErrDraftNotFound    = errors.New("draft not found")

	ErrInvalidResponse = errors.New("invalid microsoft graph response")
	// ErrUnsafeLink reports a non-HTTPS, cross-origin, path-escaping, or malformed Graph link.
	ErrUnsafeLink    = errors.New("unsafe microsoft graph link")
	ErrInvalidRecord = errors.New("invalid microsoft graph record")
	// ErrResponseTooLarge reports a response body or reset Location exceeding configured limits.
	ErrResponseTooLarge        = errors.New("microsoft graph response too large")
	ErrPaginationLimitExceeded = errors.New("microsoft graph pagination limit exceeded")
)

type RateLimitError struct {
	RetryAfter shared.Option[time.Duration]
}

// Error is static so that it carries no PII.
func (*RateLimitError) Error() string {
	return ErrRateLimited.Error()
}

func (*RateLimitError) Unwrap() error {
	return ErrRateLimited
}

func NewRateLimitError(retryAfter shared.Option[time.Duration]) error {
	return &RateLimitError{RetryAfter: retryAfter}
}
