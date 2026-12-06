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
)

const (
	accountSyncRequiredMessage = "Complete a successful mail sync for this account before changing messages."
	unsupportedItemKindMessage = "Einfach Mail can't change this meeting message on this server yet. Use Outlook or Outlook on the web."
	folderChangeRefreshMsg     = "The folder change was accepted, but the folder list could not be refreshed. Sync before changing folders again."
	folderCreateUnknownMsg     = "The folder change may have been applied. Sync mail before trying again."
	folderRenameUnknownMsg     = "The folder name may have changed. Sync mail before trying again."
	folderMoveUnknownMsg       = "The folder may have moved. Sync mail before trying again."
	copyNoDestinationReason    = "Copy is unavailable because no other visible folder is available."
	// highImportanceLabel names the importance indicator in the reader header
	// and in a message row's accessible description.
	highImportanceLabel = "High importance"
)

var (
	newMailIcon    = svgIcon(`<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>`)
	syncIcon       = svgIcon(`<path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/>`)
	backIcon       = svgIcon(`<path d="m15 18-6-6 6-6"/>`)
	moreIcon       = svgIcon(`<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`)
	inboxIcon      = svgIcon(`<polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/>`)
	draftsIcon     = svgIcon(`<path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/>`)
	sentIcon       = svgIcon(`<path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/>`)
	archiveIcon    = svgIcon(`<rect width="20" height="5" x="2" y="3" rx="1"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8"/><path d="M10 12h4"/>`)
	junkIcon       = svgIcon(`<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10"/><path d="M12 8v4"/><path d="M12 16h.01"/>`)
	trashIcon      = svgIcon(`<path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/>`)
	folderIcon     = svgIcon(`<path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/>`)
	replyIcon      = svgIcon(`<polyline points="9 17 4 12 9 7"/><path d="M20 18v-2a4 4 0 0 0-4-4H4"/>`)
	replyAllIco    = svgIcon(`<polyline points="7 17 2 12 7 7"/><polyline points="12 17 7 12 12 7"/><path d="M22 18v-2a4 4 0 0 0-4-4H7"/>`)
	forwardIcon    = svgIcon(`<polyline points="15 17 20 12 15 7"/><path d="M4 18v-2a4 4 0 0 1 4-4h12"/>`)
	moveIcon       = svgIcon(`<path d="M18 8L22 12L18 16"/><path d="M2 12H22"/>`)
	copyIcon       = svgIcon(`<rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/>`)
	markReadIco    = svgIcon(`<path d="M22 13V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v12c0 1.1.9 2 2 2h8"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/><path d="m16 19 2 2 4-4"/>`)
	markUnrIco     = svgIcon(`<rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>`)
	flagIcon       = svgIcon(`<path d="M4 15s1-1 4-1 5 2 8 2 4-1 4-1V3s-1 1-4 1-5-2-8-2-4 1-4 1z"/><line x1="4" x2="4" y1="22" y2="15"/>`)
	paperclipIcon  = svgIcon(`<path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/>`)
	importanceIcon = svgIcon(`<path d="M12 4v11"/><path d="M12 20h.01"/>`)
)

func svgIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			shapes + `</svg>`,
	))
}

func iconForFolder(kind domainshared.Option[domainmail.FolderKind]) *ui.SVG {
	k, ok := kind.Get()
	if !ok {
		return folderIcon
	}
	switch k {
	case domainmail.FolderKindInbox:
		return inboxIcon
	case domainmail.FolderKindDrafts:
		return draftsIcon
	case domainmail.FolderKindSentItems:
		return sentIcon
	case domainmail.FolderKindArchive:
		return archiveIcon
	case domainmail.FolderKindJunkEmail:
		return junkIcon
	case domainmail.FolderKindDeletedItems:
		return trashIcon
	default:
		return folderIcon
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
		return "Built-in mailbox folders cannot be renamed or moved."
	case errors.Is(err, appmail.ErrInvalidFolderDestination):
		return "A folder cannot be moved into itself or one of its subfolders."
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	case errors.Is(err, appmail.ErrFolderSyncRequired):
		return "Sync this folder before changing messages."
	case errors.Is(err, appshared.ErrRepeatedCursor):
		return "Sync stopped because the service repeated a page. Try syncing again."
	case errors.Is(err, appshared.ErrRepeatedDeltaReset):
		return "The mail service reset the rebuild again. Choose Sync to resume from its saved checkpoint."
	case errors.Is(err, appshared.ErrPageLimitExceeded):
		return "Sync paused after many pages. Choose Sync to continue from its saved checkpoint."
	case errors.Is(err, appshared.ErrResponseLimitExceeded):
		return "Sync paused after receiving a large amount of mail data. Choose Sync to continue from its saved checkpoint."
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
		return "The mail server may have changed this message's read state, but Einfach Mail could not confirm it. Sync mail before trying again."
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
		return "The mail server may have changed this message's follow-up flag, but Einfach Mail could not confirm it. Sync this folder before trying again."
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
		return "Moves this message to Junk Email. Einfach Mail sends no sender report or explicit filter-training signal; passive server-side learning from folder placement is unverified."
	case provider == appaccount.ProviderMicrosoftGraph && status == domainmail.JunkStatusNotJunk:
		return "Moves this message to Inbox. Einfach Mail sends no sender report or explicit filter-training signal; passive server-side learning from folder placement is unverified."
	case provider == appaccount.ProviderExchangeEws && status == domainmail.JunkStatusJunk:
		return "Moves this message to Junk Email and adds its sender to Exchange's Blocked Senders List."
	case provider == appaccount.ProviderExchangeEws && status == domainmail.JunkStatusNotJunk:
		return "Moves this message to Inbox and removes its sender from Exchange's Blocked Senders List."
	default:
		return "Moves this message to the selected folder."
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
	case recoveryFolderCreateNeedsSync, recoveryFolderRenameNeedsSync, recoveryFolderMoveNeedsSync:
		return folderChangeRefreshMsg
	case recoveryFolderCreateOutcomeUnknown:
		return folderCreateUnknownMsg
	case recoveryFolderRenameOutcomeUnknown:
		return folderRenameUnknownMsg
	case recoveryFolderMoveOutcomeUnknown:
		return folderMoveUnknownMsg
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
		return fmt.Sprintf("The server confirmed the request for %s. Sync this folder to update cached unread counts.", folderName), false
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
		return fmt.Sprintf("The server confirmed the request for %s. Sync this folder to update cached unread counts.", folderName), false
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
	countsText := fmt.Sprintf("Total: %d; confirmed: %d; failed: %d; uncertain: %d; not attempted: %d.",
		counts.Total(), b.Confirmed, b.Failed, b.Uncertain, b.NotAttempted)
	return fmt.Sprintf("%s %s%s", summary, countsText, recovery), true
}

func folderReadErrorFeedback(provider appaccount.ProviderKind, folderName string, err error) string {
	if errors.Is(err, appmail.ErrReadReceiptRisk) {
		return "Nothing changed. At least one unread message requested a read receipt or its receipt setting could not be verified."
	}
	if provider == appaccount.ProviderMicrosoftGraph &&
		(errors.Is(err, appshared.ErrServiceUnavailable) ||
			errors.Is(err, appshared.ErrRateLimited) ||
			errors.Is(err, appshared.ErrAccessDenied) ||
			errors.Is(err, appshared.ErrSignInRequired)) {
		return fmt.Sprintf("The unread messages in %s could not be read. Nothing changed through this action, and you can retry without syncing.", folderName)
	}
	return mailErrorMessage(err)
}

func sendErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrAccountMismatch):
		return "The active account changed. Open Accounts in Settings before sending."
	case errors.Is(err, appmail.ErrSendPermissionRequired), errors.Is(err, appshared.ErrAccessDenied):
		return "The mail service denied send permission."
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return "This account is read-only and cannot send mail."
	case errors.Is(err, appmail.ErrSendRejected):
		return "The mail service explicitly rejected this message. Check the recipient and subject before trying again."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail service rejected this send because the account is being throttled. Wait before trying again."
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "The mail service is unavailable. Your message remains in this composer."
	case errors.Is(err, appmail.ErrSendOutcomeUnknown):
		return "The send outcome is unknown. Check Sent Items before deciding whether to send another copy."
	default:
		return "The mail send failed. Your message remains in this composer."
	}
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
		return "The encrypted mail cache could not confirm send status. Resolve cache access before another send."
	}
}

// syncGatedActions lists, as a phrase that ends a "before ..." clause, the
// message changes that wait for a successful sync and that caps allow. It is
// empty for a read-only account, which has nothing to wait for.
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
