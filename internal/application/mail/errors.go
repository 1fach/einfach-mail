package mail

import (
	"errors"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// Shared provider categories live in the application shared package.
var (
	ErrMessageUpdateOutcomeUnknown = errors.New("the message update outcome is unknown")
	ErrFolderWriteOutcomeUnknown   = errors.New("the folder change outcome is unknown")
	ErrUnsupportedItemKind         = errors.New("the mail provider cannot change this kind of item")
	ErrMoveOutcomeUnknown          = errors.New("the message move outcome is unknown")
	// ErrPermanentDeleteOutcomeUnknown leaves the message cached until the next sync
	// decides.
	ErrPermanentDeleteOutcomeUnknown = errors.New("the permanent delete outcome is unknown")
	// ErrEmptyFolderOutcomeUnknown covers emptying Deleted Items, or another folder
	// into it. The messages stay cached until the next sync decides.
	ErrEmptyFolderOutcomeUnknown = errors.New("the empty Deleted Items outcome is unknown")
	// ErrEmptyFolderTooLarge reports a folder over the provider's per-run limit.
	// Nothing was deleted.
	ErrEmptyFolderTooLarge = errors.New("the folder has too many messages to empty at once")
	// ErrSenderClassificationOutcomeUnknown is never retried automatically.
	ErrSenderClassificationOutcomeUnknown = errors.New("the sender classification update outcome is unknown")
	ErrCopyOutcomeUnknown                 = errors.New("the message copy outcome is unknown")
	// ErrReadReceiptRisk reports that a provider refused, before any write, a
	// folder-wide mark-read, or a Graph empty of a folder into Deleted Items, whose
	// read-receipt behavior it cannot make safe. Providers must not return it for
	// single message moves, deletes, or junk changes.
	ErrReadReceiptRisk = errors.New("this change could send a read receipt")
	ErrMessageChanged  = errors.New("the message changed or is no longer in this folder")
)

var (
	ErrSendPermissionRequired = errors.New("the mail service denied permission to send mail")
	// ErrSendRejected is a definitive rejection.
	ErrSendRejected = errors.New("the mail service rejected the message")
	// ErrSendBlocked is a definitive refusal because the service blocks this account from
	// sending, for example a suspended account or an exhausted sending quota. Nothing was
	// sent. It is not ErrSendPermissionRequired: reviewing the permission does not help.
	ErrSendBlocked = errors.New("the mail service blocked this account from sending")
	// ErrMailboxFull is a definitive refusal because the mailbox has no room left, for a send
	// or a draft save. Nothing was sent or written. The user can fix it by making room.
	ErrMailboxFull = errors.New("the mailbox is full")
	// ErrSendRefused is a definitive refusal for a reason the app does not know. Nothing
	// was sent. It claims neither a missing permission nor a bad message.
	ErrSendRefused = errors.New("the mail service refused to send the message")
	// ErrSenderNotAllowed reports a From address that is not a verified sender.
	// Nothing was staged or sent.
	ErrSenderNotAllowed = errors.New("sending from that address is not allowed for this account")
	// ErrSenderRejected is a definitive refusal of the chosen From address, and
	// nothing was sent. It is not ErrSendPermissionRequired because the account may
	// send as itself.
	ErrSenderRejected = errors.New("the mail service rejected sending from that address")
	// ErrSendOutcomeUnknown is never retried automatically.
	ErrSendOutcomeUnknown = errors.New("the send outcome is unknown")
	ErrAttachmentNotFound = errors.New("the attachment could not be found")
	// ErrAttachmentNotDownloadable reports an item, reference, or other non-file
	// attachment.
	ErrAttachmentNotDownloadable = errors.New("this attachment type cannot be downloaded")
	ErrAttachmentTooLarge        = errors.New("the attachment exceeds the maximum supported size")
	// ErrAttachmentNotPreviewable reports an attachment the app only saves, which
	// is never fetched for the viewer.
	ErrAttachmentNotPreviewable = errors.New("this attachment type is not previewed in the app")
	// ErrAttachmentUploadFailed reports an upload failure before dispatch.
	ErrAttachmentUploadFailed   = errors.New("uploading the attachment failed before sending")
	ErrAttachmentUploadCanceled = errors.New("attachment upload was canceled before sending")
)

var (
	ErrMessageNotCached    = errors.New("the message is not in the local mail cache")
	ErrSyncStateChanged    = errors.New("the folder synchronization checkpoint changed")
	ErrSendAlreadyPending  = errors.New("a previous mail send needs to be resolved")
	ErrPendingSendMismatch = errors.New("the pending mail send does not match the requested operation")
	ErrPendingSendNotFound = errors.New("the pending mail send no longer exists")
)

var (
	ErrInvalidMoveDestination = errors.New("the selected destination folder is unavailable")
	ErrFolderHierarchyChanged = errors.New("the folder hierarchy changed")
	ErrFolderNotFound         = errors.New("the selected folder is unavailable")
	ErrUnsupportedFolderType  = errors.New("the selected folder type is not supported")
	ErrFolderKindsUnresolved  = errors.New("the mailbox folder identities could not be resolved safely")
	ErrWellKnownFolder        = errors.New("the selected well-known folder cannot be changed")
	// ErrInvalidFolderDestination reports a folder moved into itself or a
	// descendant.
	ErrInvalidFolderDestination = errors.New("the selected folder destination is invalid")
	ErrInvalidCopyDestination   = errors.New(
		"the source or destination folder is unavailable, or both folders are identical",
	)
	ErrAccountSyncRequired = errors.New("mail must sync successfully before changing messages for this account")
	// ErrFolderSyncRequired reports a folder blocked by an unresolved write marker.
	ErrFolderSyncRequired           = errors.New("the folder must sync before another message update")
	ErrPermanentDeleteScope         = errors.New("only a message in Deleted Items can be deleted permanently")
	ErrInferenceClassificationScope = errors.New("only messages in Inbox can change Focused or Other classification")
	ErrSenderNotReclassifiable      = errors.New("this message has no valid sender email address to reclassify")
	// ErrEmptyFolderScope reports an empty outside its scope: EmptyDeletedItems of a
	// folder other than Deleted Items, or EmptyFolder of Deleted Items.
	ErrEmptyFolderScope = errors.New("only Deleted Items can be emptied")
	// ErrDeleteFolderInDeletedItems refuses a folder already in Deleted Items, where
	// deleting would not be a recoverable move.
	ErrDeleteFolderInDeletedItems = errors.New("folders inside Deleted Items cannot be deleted here")
	// ErrAlreadyInWellKnownFolder is returned inside a *WellKnownFolderError.
	ErrAlreadyInWellKnownFolder = errors.New("the message is already in the requested folder")
	// ErrWellKnownFolderUnavailable is returned inside a *WellKnownFolderError.
	ErrWellKnownFolderUnavailable = errors.New("the requested well-known folder is unavailable")
	ErrReplySourceNotCached       = errors.New("the reply source is no longer available in the local mail cache")
	// ErrReplyQuoteUnavailable means the original could not be read to quote it. It
	// wraps the cause and is returned before any reservation, marker or write.
	ErrReplyQuoteUnavailable = errors.New("the original message could not be read to quote it")
)

// WellKnownFolderError unwraps to ErrAlreadyInWellKnownFolder or
// ErrWellKnownFolderUnavailable.
type WellKnownFolderError struct {
	Kind domainmail.FolderKind
	Err  error
}

func (e *WellKnownFolderError) Error() string { return e.Err.Error() }

func (e *WellKnownFolderError) Unwrap() error { return e.Err }

type PendingResolutionRequiredError struct {
	Pending domainmail.PendingSend
}

func (e *PendingResolutionRequiredError) Error() string {
	return "a previous send operation must be resolved first"
}

func (e *PendingResolutionRequiredError) Is(target error) bool {
	return target == ErrSendAlreadyPending
}

// RejectedNeedsResolutionError reports a provider rejection whose local send
// marker could not be cleared or rolled back. The marker stays until the user
// resolves it.
type RejectedNeedsResolutionError struct {
	Pending  domainmail.PendingSend
	Provider error
	Cache    error
}

func (e *RejectedNeedsResolutionError) Error() string {
	return "the provider rejected the operation but the local send marker remains"
}

func (e *RejectedNeedsResolutionError) Unwrap() []error { return []error{e.Provider, e.Cache} }

// EmptyFolderTooLargeError carries the limit so the user can be told it.
type EmptyFolderTooLargeError struct {
	// Limit is the most messages one run empties.
	Limit int
}

func (e *EmptyFolderTooLargeError) Error() string {
	return fmt.Sprintf("%s: the limit is %d messages", ErrEmptyFolderTooLarge, e.Limit)
}

func (e *EmptyFolderTooLargeError) Unwrap() error { return ErrEmptyFolderTooLarge }

var (
	// ErrDraftChanged means nothing was written.
	ErrDraftChanged = errors.New("the draft changed or is no longer on the server")
	// ErrDraftNotEditable reports a draft the app cannot save without losing
	// content: it is not known to be a draft, it has attachments or an HTML body, or
	// an address does not parse.
	ErrDraftNotEditable = errors.New("the draft cannot be edited here without losing content")
	// ErrDraftSaveRejected is a definitive refusal, and nothing was written.
	ErrDraftSaveRejected = errors.New("the mail service rejected the draft")
	// ErrDraftSaveOutcomeUnknown is never retried.
	ErrDraftSaveOutcomeUnknown = errors.New("the draft save outcome is unknown")
	// ErrDraftDiscardRejected is a definitive refusal, and nothing was deleted.
	ErrDraftDiscardRejected = errors.New("the mail service rejected discarding the draft")
	// ErrDraftDiscardOutcomeUnknown is never retried.
	ErrDraftDiscardOutcomeUnknown = errors.New("the draft discard outcome is unknown")
	// ErrDraftCreationNotFound reports a complete lookup that found no draft tagged
	// with the creation's operation ID.
	ErrDraftCreationNotFound = errors.New("no draft was created for the operation")
)

var (
	ErrDraftSaveAlreadyPending  = errors.New("a previous draft save needs to be resolved")
	ErrPendingDraftSaveNotFound = errors.New("the pending draft save no longer exists")
	ErrPendingDraftSaveMismatch = errors.New("the pending draft save does not match the requested operation")
)

type PendingDraftResolutionRequiredError struct {
	Pending domainmail.PendingDraftSave
}

func (e *PendingDraftResolutionRequiredError) Error() string {
	return "a previous draft save must be resolved first"
}

func (e *PendingDraftResolutionRequiredError) Is(target error) bool {
	return target == ErrDraftSaveAlreadyPending
}

// ErrDraftSaveIncomplete reports a save that wrote part of the draft and then
// stopped. The draft on the server holds the confirmed part only.
var ErrDraftSaveIncomplete = errors.New("the draft was saved only in part")

// PartialDraftSaveError reports a multi-write save that stopped after it had
// dispatched at least one write. DraftID names the draft that holds the written
// part. Uncertain is true when the failing write may have reached the server. A
// provider returns it only after the draft exists and never retries the write.
type PartialDraftSaveError struct {
	DraftID   domainshared.MessageID
	Uncertain bool
	Cause     error
}

func (e *PartialDraftSaveError) Error() string {
	if e.Uncertain {
		return "the draft save stopped and its last write may have reached the server"
	}
	return "the draft save stopped after part of it was written"
}

// Is makes an uncertain stop match ErrDraftSaveOutcomeUnknown, so callers that
// keep markers for unknown outcomes keep them.
func (e *PartialDraftSaveError) Is(target error) bool {
	return target == ErrDraftSaveIncomplete || (e.Uncertain && target == ErrDraftSaveOutcomeUnknown)
}

func (e *PartialDraftSaveError) Unwrap() error { return e.Cause }

// RejectedDraftNeedsResolutionError reports a rejected draft creation whose
// local marker could not be cleared. The marker stays until the user resolves
// it.
type RejectedDraftNeedsResolutionError struct {
	Pending  domainmail.PendingDraftSave
	Provider error
	Cache    error
}

func (e *RejectedDraftNeedsResolutionError) Error() string {
	return "the provider rejected the draft but the local draft marker remains"
}

func (e *RejectedDraftNeedsResolutionError) Unwrap() []error { return []error{e.Provider, e.Cache} }
