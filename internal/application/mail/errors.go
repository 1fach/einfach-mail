package mail

import (
	"errors"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
)

// Provider errors specific to mail. Shared categories such as
// appshared.ErrSignInRequired and appshared.ErrUnsupportedOperation live in
// the application shared package.
var (
	// ErrMessageUpdateOutcomeUnknown reports a message change that may have
	// reached the provider without exact confirmation.
	ErrMessageUpdateOutcomeUnknown = errors.New("the message update outcome is unknown")
	// ErrFolderWriteOutcomeUnknown reports a folder change that may have reached
	// the provider without exact confirmation.
	ErrFolderWriteOutcomeUnknown = errors.New("the folder change outcome is unknown")
	// ErrUnsupportedItemKind reports a mail item the provider cannot change.
	ErrUnsupportedItemKind = errors.New("the mail provider cannot change this kind of item")
	// ErrMoveOutcomeUnknown reports a move that may have happened without exact confirmation.
	ErrMoveOutcomeUnknown = errors.New("the message move outcome is unknown")
	// ErrPermanentDeleteOutcomeUnknown reports a permanent delete that may have
	// happened. The message stays cached until the next sync decides.
	ErrPermanentDeleteOutcomeUnknown = errors.New("the permanent delete outcome is unknown")
	// ErrEmptyFolderOutcomeUnknown reports an empty of Deleted Items, or of
	// another folder into Deleted Items, that may have run. The messages stay
	// cached until the next sync decides.
	ErrEmptyFolderOutcomeUnknown = errors.New("the empty Deleted Items outcome is unknown")
	// ErrEmptyFolderTooLarge reports a folder the provider refused to empty
	// because it holds more messages than one run takes. Nothing was deleted.
	ErrEmptyFolderTooLarge = errors.New("the folder has too many messages to empty at once")
	// ErrSenderClassificationOutcomeUnknown reports a sender classification rule
	// that may have reached the provider without exact confirmation. It is never
	// retried automatically.
	ErrSenderClassificationOutcomeUnknown = errors.New("the sender classification update outcome is unknown")
	// ErrCopyOutcomeUnknown reports a copy that may have happened without exact confirmation.
	ErrCopyOutcomeUnknown = errors.New("the message copy outcome is unknown")
	// ErrReadReceiptRisk reports that a provider refused, before any write,
	// a folder-wide mark-read, or a Graph empty of a folder into Deleted Items,
	// whose read-receipt behavior it cannot make safe. Providers must not
	// return it for single message moves, deletes, or junk changes.
	ErrReadReceiptRisk = errors.New("this change could send a read receipt")
	// ErrMessageChanged reports a message that changed or left the folder after
	// the application last read it.
	ErrMessageChanged = errors.New("the message changed or is no longer in this folder")
)

// Send provider errors specific to mail. Send ports also return the shared
// sign-in, account-mismatch, unsupported-operation, service, and rate-limit
// categories.
var (
	// ErrSendPermissionRequired reports that the provider denied permission to send mail.
	ErrSendPermissionRequired = errors.New("the mail service denied permission to send mail")
	// ErrSendRejected reports that the provider definitively rejected the message.
	ErrSendRejected = errors.New("the mail service rejected the message")
	// ErrSenderNotAllowed reports a From address that is not one of the
	// account's verified senders. Nothing was staged or sent.
	ErrSenderNotAllowed = errors.New("sending from that address is not allowed for this account")
	// ErrSenderRejected reports that the provider definitively refused the
	// chosen From address. Nothing was sent, and it is not
	// ErrSendPermissionRequired because the account may send as itself.
	ErrSenderRejected = errors.New("the mail service rejected sending from that address")
	// ErrSendOutcomeUnknown reports a send request that may have reached the
	// provider without confirmation. It is never retried automatically.
	ErrSendOutcomeUnknown = errors.New("the send outcome is unknown")
	// ErrAttachmentNotFound reports an attachment that no longer exists on the server.
	ErrAttachmentNotFound = errors.New("the attachment could not be found")
	// ErrAttachmentNotDownloadable reports an item, reference, or other non-file attachment.
	ErrAttachmentNotDownloadable = errors.New("this attachment type cannot be downloaded")
	// ErrAttachmentTooLarge reports an attachment exceeding the allowed size limit.
	ErrAttachmentTooLarge = errors.New("the attachment exceeds the maximum supported size")
	// ErrAttachmentUploadFailed reports a pre-send attachment upload failure before dispatch.
	ErrAttachmentUploadFailed = errors.New("uploading the attachment failed before sending")
	// ErrAttachmentUploadCanceled reports that attachment upload was canceled before sending.
	ErrAttachmentUploadCanceled = errors.New("attachment upload was canceled before sending")
)

// Cache errors specific to mail. Mail caches also return the shared
// appshared.ErrCache* categories.
var (
	// ErrMessageNotCached reports a message that is not in the cached folder.
	ErrMessageNotCached = errors.New("the message is not in the local mail cache")
	// ErrSyncStateChanged reports a folder checkpoint another sync advanced.
	ErrSyncStateChanged = errors.New("the folder synchronization checkpoint changed")
	// ErrSendAlreadyPending reports an unresolved send marker for the account.
	ErrSendAlreadyPending = errors.New("a previous mail send needs to be resolved")
	// ErrPendingSendMismatch reports a stored marker that differs from the expected one.
	ErrPendingSendMismatch = errors.New("the pending mail send does not match the requested operation")
	// ErrPendingSendNotFound reports that the account has no pending send marker.
	ErrPendingSendNotFound = errors.New("the pending mail send no longer exists")
)

// Workflow errors returned by MailWorkflow.
var (
	// ErrInvalidMoveDestination reports a missing source or destination, or equal folders.
	ErrInvalidMoveDestination = errors.New("the selected destination folder is unavailable")
	// ErrFolderHierarchyChanged reports a provider hierarchy that differs from the cache.
	ErrFolderHierarchyChanged = errors.New("the folder hierarchy changed")
	// ErrFolderNotFound reports a folder missing from, or hidden in, the provider hierarchy.
	ErrFolderNotFound = errors.New("the selected folder is unavailable")
	// ErrUnsupportedFolderType reports a search or unsupported folder.
	ErrUnsupportedFolderType = errors.New("the selected folder type is not supported")
	// ErrFolderKindsUnresolved reports mailbox folder roles that could not be resolved safely.
	ErrFolderKindsUnresolved = errors.New("the mailbox folder identities could not be resolved safely")
	// ErrWellKnownFolder reports a change to a folder the mailbox gives a role.
	ErrWellKnownFolder = errors.New("the selected well-known folder cannot be changed")
	// ErrInvalidFolderDestination reports a folder moved into itself or a descendant.
	ErrInvalidFolderDestination = errors.New("the selected folder destination is invalid")
	// ErrInvalidCopyDestination reports a missing folder or identical copy folders.
	ErrInvalidCopyDestination = errors.New(
		"the source or destination folder is unavailable, or both folders are identical",
	)
	// ErrAccountSyncRequired reports message writes blocked until the account syncs.
	ErrAccountSyncRequired = errors.New("mail must sync successfully before changing messages for this account")
	// ErrFolderSyncRequired reports a folder blocked by an unresolved write marker.
	ErrFolderSyncRequired = errors.New("the folder must sync before another message update")
	// ErrPermanentDeleteScope reports a permanent delete outside Deleted Items.
	ErrPermanentDeleteScope = errors.New("only a message in Deleted Items can be deleted permanently")
	// ErrInferenceClassificationScope reports a Focused or Other change outside the Inbox.
	ErrInferenceClassificationScope = errors.New("only messages in Inbox can change Focused or Other classification")
	// ErrSenderNotReclassifiable reports a message with no sender address a
	// classification rule can name.
	ErrSenderNotReclassifiable = errors.New("this message has no valid sender email address to reclassify")
	// ErrEmptyFolderScope reports an empty outside its scope: EmptyDeletedItems
	// of a folder other than Deleted Items, or EmptyFolder of Deleted Items.
	ErrEmptyFolderScope = errors.New("only Deleted Items can be emptied")
	// ErrDeleteFolderInDeletedItems reports a folder already inside Deleted
	// Items. Deleting it would not be a recoverable move to Deleted Items.
	ErrDeleteFolderInDeletedItems = errors.New("folders inside Deleted Items cannot be deleted here")
	// ErrAlreadyInWellKnownFolder reports a message already in the requested
	// folder. It is returned inside a *WellKnownFolderError.
	ErrAlreadyInWellKnownFolder = errors.New("the message is already in the requested folder")
	// ErrWellKnownFolderUnavailable reports a requested role folder that is
	// absent or unusable. It is returned inside a *WellKnownFolderError.
	ErrWellKnownFolderUnavailable = errors.New("the requested well-known folder is unavailable")
	// ErrReplySourceNotCached reports a reply or forward source no longer in the cache.
	ErrReplySourceNotCached = errors.New("the reply source is no longer available in the local mail cache")
)

// WellKnownFolderError names the folder role that a move into a well-known
// folder could not use. It unwraps to ErrAlreadyInWellKnownFolder or
// ErrWellKnownFolderUnavailable.
type WellKnownFolderError struct {
	Kind domainmail.FolderKind
	Err  error
}

func (e *WellKnownFolderError) Error() string { return e.Err.Error() }

func (e *WellKnownFolderError) Unwrap() error { return e.Err }

// PendingResolutionRequiredError reports an unresolved send that must be
// resolved before another send. It matches ErrSendAlreadyPending.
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
// marker could not be cleared or rolled back. The marker stays until the
// user resolves it. It unwraps to both the provider and the cache error.
type RejectedNeedsResolutionError struct {
	Pending  domainmail.PendingSend
	Provider error
	Cache    error
}

func (e *RejectedNeedsResolutionError) Error() string {
	return "the provider rejected the operation but the local send marker remains"
}

func (e *RejectedNeedsResolutionError) Unwrap() []error { return []error{e.Provider, e.Cache} }

// EmptyFolderTooLargeError is the refusal of a folder over the provider's
// per-run limit. It matches ErrEmptyFolderTooLarge and carries the limit so the
// user can be told it.
type EmptyFolderTooLargeError struct {
	// Limit is the most messages one run empties.
	Limit int
}

func (e *EmptyFolderTooLargeError) Error() string {
	return fmt.Sprintf("%s: the limit is %d messages", ErrEmptyFolderTooLarge, e.Limit)
}

func (e *EmptyFolderTooLargeError) Unwrap() error { return ErrEmptyFolderTooLarge }

// Server draft errors. Draft ports also return the shared sign-in,
// account-mismatch, unsupported-operation, service, and rate-limit categories.
var (
	// ErrDraftChanged reports a draft that changed or disappeared on the server
	// after the application last read it. Nothing was written.
	ErrDraftChanged = errors.New("the draft changed or is no longer on the server")
	// ErrDraftNotEditable reports a draft the app cannot save without losing
	// content: it is not known to be a draft, it has attachments or an HTML body,
	// or an address does not parse.
	ErrDraftNotEditable = errors.New("the draft cannot be edited here without losing content")
	// ErrDraftSaveRejected reports that the provider definitively refused to
	// create or update a draft. Nothing was written.
	ErrDraftSaveRejected = errors.New("the mail service rejected the draft")
	// ErrDraftSaveOutcomeUnknown reports a draft create or update that may have
	// reached the provider without exact confirmation. It is never retried.
	ErrDraftSaveOutcomeUnknown = errors.New("the draft save outcome is unknown")
	// ErrDraftDiscardRejected reports that the provider definitively refused to
	// discard a draft. Nothing was deleted.
	ErrDraftDiscardRejected = errors.New("the mail service rejected discarding the draft")
	// ErrDraftDiscardOutcomeUnknown reports a discard that may have reached the
	// provider without exact confirmation. It is never retried.
	ErrDraftDiscardOutcomeUnknown = errors.New("the draft discard outcome is unknown")
	// ErrDraftCreationNotFound reports a complete lookup that found no draft
	// tagged with the creation's operation ID.
	ErrDraftCreationNotFound = errors.New("no draft was created for the operation")
)

// Server draft cache and workflow errors.
var (
	// ErrDraftCreationAlreadyPending reports an unresolved draft creation marker
	// for the account.
	ErrDraftCreationAlreadyPending = errors.New("a previous draft save needs to be resolved")
	// ErrPendingDraftCreationNotFound reports that the account has no draft creation marker.
	ErrPendingDraftCreationNotFound = errors.New("the pending draft save no longer exists")
	// ErrPendingDraftCreationMismatch reports a stored draft creation marker that
	// differs from the expected one.
	ErrPendingDraftCreationMismatch = errors.New("the pending draft save does not match the requested operation")
)

// PendingDraftResolutionRequiredError reports an unresolved draft creation that
// must be resolved before another create. It matches ErrDraftCreationAlreadyPending.
type PendingDraftResolutionRequiredError struct {
	Pending domainmail.PendingDraftCreation
}

func (e *PendingDraftResolutionRequiredError) Error() string {
	return "a previous draft save must be resolved first"
}

func (e *PendingDraftResolutionRequiredError) Is(target error) bool {
	return target == ErrDraftCreationAlreadyPending
}

// RejectedDraftNeedsResolutionError reports a provider rejection of a draft
// creation whose local marker could not be cleared. The marker stays until the
// user resolves it. It unwraps to both the provider and the cache error.
type RejectedDraftNeedsResolutionError struct {
	Pending  domainmail.PendingDraftCreation
	Provider error
	Cache    error
}

func (e *RejectedDraftNeedsResolutionError) Error() string {
	return "the provider rejected the draft but the local draft marker remains"
}

func (e *RejectedDraftNeedsResolutionError) Unwrap() []error { return []error{e.Provider, e.Cache} }
