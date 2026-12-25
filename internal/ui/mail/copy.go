package mail

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/icons"
)

const (
	accountSyncRequiredMessage = "Complete a successful mail sync for this account before changing messages."
	unsupportedItemKindMessage = "Einfach Mail can't change this meeting message on this server yet. Use Outlook or Outlook on the web."
	folderChangeRefreshMsg     = "The folder was changed, but the list is out of date. Sync before changing folders again."
	folderCreateUnknownMsg     = "The folder change may have been applied. Sync mail before trying again."
	folderRenameUnknownMsg     = "The folder name may have changed. Sync mail before trying again."
	folderMoveUnknownMsg       = "The folder may have moved. Sync mail before trying again."
	folderDeleteUnknownMsg     = "The folder may have been deleted. Sync mail before trying again."
	copyNoDestinationReason    = "Copy is unavailable because no other visible folder is available."
	highImportanceLabel        = "High importance"
)

func iconForFolder(kind domainshared.Option[domainmail.FolderKind]) *ui.SVG {
	k, ok := kind.Get()
	if !ok {
		return icons.Folder
	}
	switch k {
	case domainmail.FolderKindInbox:
		return icons.Inbox
	case domainmail.FolderKindDrafts:
		return icons.Drafts
	case domainmail.FolderKindSentItems:
		return icons.Send
	case domainmail.FolderKindArchive:
		return icons.Archive
	case domainmail.FolderKindJunkEmail:
		return icons.ShieldWarning
	case domainmail.FolderKindDeletedItems:
		return icons.Trash
	default:
		return icons.Folder
	}
}

func mailErrorMessage(err error) string {
	var wellKnownErr *appmail.WellKnownFolderError
	if errors.As(err, &wellKnownErr) {
		return wellKnownFolderErrorMessage(wellKnownErr)
	}
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied mail access. Review account permissions and try again."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and connect again."
	case errors.Is(err, appmail.ErrUnsupportedItemKind):
		return unsupportedItemKindMessage
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail server asked Einfach Mail to wait. Try again in a few minutes."
	case errors.Is(err, appmail.ErrMoveOutcomeUnknown):
		return "The message may have moved. Sync mail before trying again."
	case errors.Is(err, appmail.ErrCopyOutcomeUnknown):
		return "The copy may have completed. Sync mail before trying again."
	case errors.Is(err, appmail.ErrReadReceiptRisk):
		return "Exchange might send a read receipt when this unread message moves. Mark the message as read, then try again."
	case errors.Is(err, appmail.ErrMessageChanged):
		return "This message changed or was moved elsewhere. Sync mail and try again."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted mail cache key is missing. Remove the local cache and sync again."
	case errors.Is(err, appmail.ErrSyncStateChanged):
		return "Another sync updated this folder. Choose Sync to continue."
	case errors.Is(err, appshared.ErrCacheUnavailable), errors.Is(err, appshared.ErrCacheInUse):
		return "The encrypted mail cache is unavailable. Unlock your Linux keyring and try again."
	case errors.Is(err, appmail.ErrMessageNotCached):
		return "This message is no longer in the local cache. Sync the folder and try again."
	case errors.Is(err, appshared.ErrAccountMismatch), errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "This folder belongs to another account. Open the matching account and try again."
	case errors.Is(err, appmail.ErrInvalidCopyDestination):
		return "The source or destination folder is unavailable, or both folders are the same. Sync mail and try again."
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "Another mail operation is active. Try again shortly."
	case errors.Is(err, appmail.ErrInvalidMoveDestination), errors.Is(err, appmail.ErrFolderHierarchyChanged):
		return "The destination folder is unavailable. Sync mail and try again."
	case errors.Is(err, appmail.ErrFolderNotFound):
		return "The selected folder is unavailable. Sync mail and try again."
	case errors.Is(err, appmail.ErrUnsupportedFolderType):
		return "This folder type cannot be changed."
	case errors.Is(err, appmail.ErrFolderKindsUnresolved):
		return "Mailbox folder roles could not be verified safely. Sync mail and try again."
	case errors.Is(err, appmail.ErrWellKnownFolder):
		return "Built-in mailbox folders cannot be renamed, moved, or deleted."
	case errors.Is(err, appmail.ErrDeleteFolderInDeletedItems):
		return "Folders inside Deleted Items cannot be deleted here."
	case errors.Is(err, appmail.ErrEmptyFolderScope):
		return "Deleted Items must be emptied with Empty Deleted Items."
	case errors.Is(err, appmail.ErrInvalidFolderDestination):
		return "A folder cannot be moved into itself or one of its subfolders."
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	case errors.Is(err, appmail.ErrFolderSyncRequired):
		return "Sync this folder before changing messages."
	case errors.Is(err, appshared.ErrRepeatedCursor):
		return "Sync stopped because the service repeated a page. Try syncing again."
	case errors.Is(err, appshared.ErrRepeatedDeltaReset),
		errors.Is(err, appshared.ErrPageLimitExceeded),
		errors.Is(err, appshared.ErrResponseLimitExceeded):
		return "Sync paused. Choose Sync to continue."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return "This account does not support that operation."
	default:
		return "Couldn't complete this mail request. Check your connection and try again."
	}
}

func wellKnownFolderErrorMessage(err *appmail.WellKnownFolderError) string {
	if errors.Is(err.Err, appmail.ErrAlreadyInWellKnownFolder) {
		switch err.Kind {
		case domainmail.FolderKindArchive:
			return "This message is already in Archive."
		case domainmail.FolderKindDeletedItems:
			return "This message is already in Deleted Items. Move it to another folder instead."
		default:
			return "This message is already in that folder."
		}
	}
	switch err.Kind {
	case domainmail.FolderKindArchive:
		return "Archive is not available in the visible folder list. Sync mail and try again."
	case domainmail.FolderKindDeletedItems:
		return "Deleted Items is not available in the visible folder list. Sync mail and try again."
	default:
		return "That folder is not available in the visible folder list. Sync mail and try again."
	}
}

func readStateFailureMessage(requested domainmail.ReadState, err error) string {
	word := "read"
	if requested == domainmail.ReadStateUnread {
		word = "unread"
	}
	switch {
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return fmt.Sprintf("Couldn't mark the message %s. Check your connection and try again.", word)
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied the change. Review mail permissions or check your organization's access policies."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail server asked Einfach Mail to wait before retrying. Try again later."
	case errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown):
		return "This message's read state may have changed. Sync mail before trying again."
	case errors.Is(err, appmail.ErrUnsupportedItemKind):
		return unsupportedItemKindMessage
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	default:
		return fmt.Sprintf("Couldn't mark the message %s. Sync mail and try again.", word)
	}
}

func followUpFlagFailureMessage(requested domainmail.FollowUpFlagStatus, err error) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied the flag change. Review mail permissions or check your organization's access policies."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail server asked Einfach Mail to wait before retrying. Try again later."
	case errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown):
		return "This message's flag may have changed. Sync this folder before trying again."
	case errors.Is(err, appmail.ErrUnsupportedItemKind):
		return unsupportedItemKindMessage
	case errors.Is(err, appmail.ErrFolderSyncRequired):
		return "Sync this folder before changing message state again."
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "Couldn't update the follow-up flag. Check your connection and try again."
	default:
		verb := "set"
		switch requested {
		case domainmail.FollowUpNotFlagged:
			verb = "clear"
		case domainmail.FollowUpComplete:
			verb = "complete"
		}
		return fmt.Sprintf("Couldn't %s the follow-up flag. Sync this folder and try again.", verb)
	}
}

func junkStatusFailureMessage(requested domainmail.JunkStatus, err error) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied the change. Review mail permissions or your organization's access policies."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return "This account does not support changing junk status."
	case errors.Is(err, appshared.ErrServiceUnavailable):
		if requested == domainmail.JunkStatusJunk {
			return "Couldn't move the message to Junk Email. Check your connection and try again."
		}
		return "Couldn't move the message to Inbox. Check your connection and try again."
	default:
		if requested == domainmail.JunkStatusJunk {
			return "Couldn't mark the message as junk. Sync mail and try again."
		}
		return "Couldn't mark the message as not junk. Sync mail and try again."
	}
}

func junkStatusExplanation(provider appaccount.ProviderKind, status domainmail.JunkStatus) string {
	switch {
	case provider == appaccount.ProviderMicrosoftGraph && status == domainmail.JunkStatusJunk:
		return "Moves to Junk Email."
	case provider == appaccount.ProviderMicrosoftGraph && status == domainmail.JunkStatusNotJunk:
		return "Moves to Inbox."
	case provider == appaccount.ProviderExchangeEws && status == domainmail.JunkStatusJunk:
		return "Moves to Junk Email and blocks the sender."
	case provider == appaccount.ProviderExchangeEws && status == domainmail.JunkStatusNotJunk:
		return "Moves to Inbox and unblocks the sender."
	default:
		return "Moves to the selected folder."
	}
}

func writeRecoveryMessage(reason writeRecoveryReason) string {
	switch reason {
	case recoveryInitialSyncRequired:
		return accountSyncRequiredMessage
	case recoveryMoveOutcomeUnknown:
		return mailErrorMessage(appmail.ErrMoveOutcomeUnknown)
	case recoveryCopyOutcomeUnknown:
		return mailErrorMessage(appmail.ErrCopyOutcomeUnknown)
	case recoveryPermanentDeleteOutcomeUnknown:
		return permanentDeleteUnknown
	case recoveryPermanentDeleteCacheNeedsSync:
		return "The message was deleted permanently, but the local cache needs synchronization."
	case recoveryMoveCacheNeedsSync:
		return "The message move was confirmed, but the local cache needs synchronization."
	case recoveryCopyCacheNeedsSync:
		return "The copy was confirmed, but the local cache needs synchronization."
	case recoveryFolderCreateNeedsSync, recoveryFolderRenameNeedsSync, recoveryFolderMoveNeedsSync, recoveryFolderDeleteNeedsSync:
		return folderChangeRefreshMsg
	case recoveryFolderCreateOutcomeUnknown:
		return folderCreateUnknownMsg
	case recoveryFolderRenameOutcomeUnknown:
		return folderRenameUnknownMsg
	case recoveryFolderMoveOutcomeUnknown:
		return folderMoveUnknownMsg
	case recoveryFolderDeleteOutcomeUnknown:
		return folderDeleteUnknownMsg
	default:
		return ""
	}
}

func folderReadOutcomeFeedback(
	provider appaccount.ProviderKind,
	folderName string,
	outcome appmail.MarkFolderReadOutcome,
) (string, bool) {
	switch outcome.Report.Kind() {
	case appmail.MarkFolderReadNoUnread:
		return "This folder has no unread messages.", false
	case appmail.MarkFolderReadFolderLevel:
		return folderLevelReadFeedback(provider, folderName, outcome.Report.Status())
	case appmail.MarkFolderReadItems:
		return folderReadCountsFeedback(folderName, outcome.Report.Counts())
	default:
		return fmt.Sprintf("Sync %s before trying this action again.", folderName), true
	}
}

func folderLevelReadFeedback(
	provider appaccount.ProviderKind,
	folderName string,
	status appmail.MarkFolderReadStatus,
) (string, bool) {
	switch status {
	case appmail.MarkFolderReadConfirmed:
		return fmt.Sprintf("The server confirmed the request for %s. Sync this folder to update its count.", folderName), false
	case appmail.MarkFolderReadFailed:
		if provider == appaccount.ProviderExchangeEws {
			return fmt.Sprintf("The server reported a failure for %s. Some messages may have changed. Sync this folder before trying again.", folderName), true
		}
		return fmt.Sprintf("The server reported a failure for %s.", folderName), true
	case appmail.MarkFolderReadUncertain:
		return fmt.Sprintf("Some messages in %s may have changed. Sync this folder before trying again.", folderName), true
	default:
		return fmt.Sprintf("Sync %s before trying this action again.", folderName), true
	}
}

func folderReadCountsFeedback(folderName string, counts appmail.MarkFolderReadCounts) (string, bool) {
	b := counts.Breakdown()
	if b.Confirmed == counts.Total() {
		return fmt.Sprintf("The server confirmed the request for %s. Sync this folder to update its count.", folderName), false
	}
	var summary, recovery string
	switch {
	case b.Failed == counts.Total() && b.Confirmed == 0 && b.Uncertain == 0 && b.NotAttempted == 0:
		summary = "Each attempted request failed and no message was confirmed."
	case b.Confirmed == 0 && b.Uncertain == 0:
		summary = "No message was confirmed. Some messages were not attempted."
		recovery = " Sync this folder before trying again."
	default:
		summary = fmt.Sprintf("Some messages in %s may have changed.", folderName)
		recovery = " Sync this folder before trying again."
	}
	countsText := fmt.Sprintf("Total: %d, confirmed: %d, failed: %d, uncertain: %d, not attempted: %d.",
		counts.Total(), b.Confirmed, b.Failed, b.Uncertain, b.NotAttempted)
	return fmt.Sprintf("%s %s%s", summary, countsText, recovery), true
}

func folderReadErrorFeedback(provider appaccount.ProviderKind, folderName string, err error) string {
	if errors.Is(err, appmail.ErrReadReceiptRisk) {
		return "Nothing changed, because an unread message may send a read receipt."
	}
	if provider == appaccount.ProviderMicrosoftGraph &&
		(errors.Is(err, appshared.ErrServiceUnavailable) ||
			errors.Is(err, appshared.ErrRateLimited) ||
			errors.Is(err, appshared.ErrAccessDenied) ||
			errors.Is(err, appshared.ErrSignInRequired)) {
		return fmt.Sprintf("The unread messages in %s could not be loaded. Nothing changed. Try again.", folderName)
	}
	return mailErrorMessage(err)
}

func sendErrorMessage(provider appaccount.ProviderKind, err error) string {
	switch {
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "The active account changed. Open Accounts in Settings before sending."
	// A busy folder is checked before the quote, which wraps it.
	case errors.Is(err, appshared.ErrOperationInProgress):
		return "Another mail operation is active. Nothing was sent. Try again shortly."
	case errors.Is(err, appmail.ErrReplyQuoteUnavailable):
		return "The original could not be read. Nothing was sent."
	case errors.Is(err, domainmail.ErrOutgoingBodyTooLarge):
		return "The message is too long. Nothing was sent."
	case errors.Is(err, appmail.ErrSendBlocked):
		return sendBlockedMessage(provider)
	case errors.Is(err, appmail.ErrSendRefused):
		return sendRefusedMessage(provider)
	case errors.Is(err, appmail.ErrMailboxFull):
		return mailboxFullSendMessage
	case errors.Is(err, appmail.ErrSendPermissionRequired), errors.Is(err, appshared.ErrAccessDenied):
		return "The mail service denied send permission."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return "This account is read-only and cannot send mail."
	case errors.Is(err, appmail.ErrSenderRejected):
		return "The mail service rejected sending from that address. Nothing was sent. Choose another From address or send from your primary address."
	case errors.Is(err, appmail.ErrSenderNotAllowed):
		return "This account is not allowed to send from that address. Nothing was sent. Choose another From address."
	// A size rejection is also a send rejection, so it is checked first.
	case errors.Is(err, appmail.ErrAttachmentTooLarge):
		return "One or more attachments exceed the mail service size limit. Nothing was sent."
	case errors.Is(err, appmail.ErrSendRejected):
		return "The mail service explicitly rejected this message. Check the recipient and subject before trying again."
	case errors.Is(err, appmail.ErrAttachmentUploadCanceled):
		return "Attachment upload was canceled before sending. Nothing was sent."
	case errors.Is(err, appmail.ErrAttachmentUploadFailed):
		return "Uploading an attachment failed before sending. Nothing was sent."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail service rejected this send because the account is being throttled. Wait before trying again."
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "The mail service is unavailable. Your message remains in this composer."
	case errors.Is(err, appmail.ErrSendOutcomeUnknown):
		return "This message may have been sent. Check Sent Items before sending it again."
	default:
		return "The mail send failed. Your message remains in this composer."
	}
}

// nothingSentSentence ends many send errors. A text that wraps one of them must
// not say it a second time.
const nothingSentSentence = "Nothing was sent."

const (
	mailboxFullSendMessage  = "The mailbox is full. Nothing was sent. Make room, then send again."
	mailboxFullDraftMessage = "The mailbox is full. Your edits remain in this composer."
)

// sendBlockedMessage says where to look only where the place exists. An Exchange server has
// no web page of the service, so its owner is the one to ask.
func sendBlockedMessage(provider appaccount.ProviderKind) string {
	if provider == appaccount.ProviderMicrosoftGraph {
		return "Microsoft is not letting this account send right now. Nothing was sent. Sign in to Outlook on the web to check."
	}
	return "The mail server is not letting this account send right now. Nothing was sent. Ask whoever runs your mail."
}

// sendRefusedMessage claims no reason, because the code the server gave is not one the app knows.
func sendRefusedMessage(provider appaccount.ProviderKind) string {
	if provider == appaccount.ProviderMicrosoftGraph {
		return "Microsoft refused to send this message for a reason Einfach Mail does not know. Nothing was sent."
	}
	return "The mail server refused to send this message for a reason Einfach Mail does not know. Nothing was sent."
}

func sendCacheErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrCacheAccountMismatch):
		return "The pending send belongs to another account."
	case errors.Is(err, appmail.ErrSendAlreadyPending):
		return "A previous send needs review before another message can be submitted."
	case errors.Is(err, appmail.ErrPendingSendMismatch), errors.Is(err, appmail.ErrPendingSendNotFound):
		return "The pending send changed. Reload mail before continuing."
	case errors.Is(err, appshared.ErrCacheMissingEncryptionKey):
		return "The encrypted mail cache key is unavailable. Restore cache access before sending."
	case errors.Is(err, appshared.ErrCacheInUse), errors.Is(err, appshared.ErrOperationInProgress):
		return "The account cache is being used by another operation. Wait for it to finish before sending."
	case errors.Is(err, appshared.ErrCacheUnavailable):
		return "The encrypted mail cache is unavailable. Restore cache access before sending."
	case errors.Is(err, appmail.ErrSyncStateChanged):
		return "The folder changed during this send. Reload mail before continuing."
	case errors.Is(err, appshared.ErrCacheInvalidData), errors.Is(err, appmail.ErrMessageNotCached):
		return "The local send status is invalid. Reload mail before sending."
	default:
		return "The send status could not be checked. Unlock your keyring before sending again."
	}
}

// syncGatedActions returns a phrase to end a "before ..." clause, naming the
// changes caps allow that wait for a successful sync. It is empty for a
// read-only account.
func syncGatedActions(caps domainaccount.MailCapabilities) string {
	gated := []struct {
		action domainaccount.MailAction
		phrase string
	}{
		{domainaccount.MailActionSetReadState, "changing read state"},
		{domainaccount.MailActionSetFollowUpFlagStatus, "changing follow-up flags"},
		{domainaccount.MailActionCopy, "copying"},
		{domainaccount.MailActionMove, "moving"},
		{domainaccount.MailActionMove, "archiving"},
		{domainaccount.MailActionDelete, "deleting"},
	}
	var phrases []string
	for _, g := range gated {
		if caps.Supports(g.action) {
			phrases = append(phrases, g.phrase)
		}
	}
	switch len(phrases) {
	case 0:
		return ""
	case 1:
		return phrases[0] + " messages"
	case 2:
		return phrases[0] + " or " + phrases[1] + " messages"
	default:
		last := len(phrases) - 1
		return strings.Join(phrases[:last], ", ") + ", or " + phrases[last] + " messages"
	}
}

const (
	recipientsToLabel        = "To"
	recipientsCcLabel        = "Cc"
	recipientsBccLabel       = "Bcc"
	recipientsShowLessLabel  = "Show less"
	recipientNoAddressTip    = "No email address"
	recipientNewMailLabel    = "New mail"
	recipientCopyLabel       = "Copy email address"
	recipientCopiedToast     = "Email address copied"
	recipientCopyFailedToast = "Couldn't copy the email address"
)
