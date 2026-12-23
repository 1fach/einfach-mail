package mail

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	emptyFolderMenuLabel    = "Empty folder…"
	emptyFolderTitle        = "Empty folder?"
	emptyFolderConfirmLabel = "Empty folder"
	emptyFolderProgress     = "Emptying folder…"
	emptyFolderUnknown      = "Some messages may or may not have moved to Deleted Items. Sync mail before trying again."
	emptyFolderCacheErr     = "The folder was emptied, but the local cache needs synchronization."
	emptyFolderDone         = "Folder emptied. Its messages are in Deleted Items, where you can recover them."
	emptyFolderSyncNote     = " Sync mail to see them in Deleted Items."
)

func (v *View) openEmptyFolderDialog(folder domainmail.Folder) {
	if !v.emptyFolderAllowed(folder.Reference()) {
		return
	}
	v.emptyFolder.confirmOpen = true
	v.emptyFolder.folder = folder.Reference()
	v.emptyFolder.name = folder.DisplayName()
}

func emptyFolderText(name string) string {
	return "Every message in “" + name + "” moves to Deleted Items, including older ones this device has not downloaded. " +
		"You can recover them from there until Deleted Items is emptied. Subfolders stay where they are."
}

// buildEmptyFolderDialog asks for confirmation. MyGo focuses the last button
// that is not destructive, so Enter and Escape both keep the messages.
func (v *View) buildEmptyFolderDialog() {
	if !v.emptyFolder.confirmOpen {
		return
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep v.emptyFolder.confirmOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&v.emptyFolder.confirmOpen, emptyFolderTitle, emptyFolderText(v.emptyFolder.name),
		ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: emptyFolderConfirmLabel, Destructive: true}) {
	case 1:
		v.startEmptyFolder(v.emptyFolder.folder, v.emptyFolder.name)
	}
}

func (v *View) startEmptyFolder(folder domainmail.FolderReference, name string) {
	if v.workflow == nil || v.messageUpdateActive || !v.emptyFolderAllowed(folder) {
		return
	}
	v.messageUpdateActive = true
	v.emptyFolder.notice = emptyDeletedNotice{kind: writePending, folder: folder, message: emptyFolderProgress, tone: theme.ToneInfo}
	workflow := v.workflow
	ctx := v.rootCtx
	selected := v.currentSelectedFolder()
	go func() {
		outcome, err := workflow.EmptyFolder(ctx, folder)
		var writeReq bool
		if selected != nil {
			var reqErr error
			writeReq, reqErr = workflow.FolderWriteSyncRequired(ctx, *selected)
			if reqErr != nil {
				writeReq = true
			}
		}
		v.postUI(func() {
			v.messageUpdateActive = false
			if v.selectedFolder != nil && selected != nil && *v.selectedFolder == *selected {
				v.folderWriteSyncReq = writeReq
			}
			v.finishEmptyFolder(folder, name, outcome, err)
		})
	}()
}

func (v *View) finishEmptyFolder(folder domainmail.FolderReference, name string, outcome appmail.EmptyFolderOutcome, err error) {
	notice := emptyDeletedNotice{folder: folder, syncGen: v.syncGen}
	switch {
	case errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown):
		notice.kind, notice.message, notice.tone, notice.alert = writeConfirmedNeedsSync, emptyFolderUnknown, theme.ToneWarning, true
	case err != nil:
		notice.kind, notice.message, notice.tone, notice.alert = writeFailed, emptyFolderFailureMessage(name, err), theme.ToneError, true
	default:
		notice.kind = writeConfirmed
		notice.message, notice.tone = emptyFolderOutcomeMessage(outcome)
		if outcome.CacheCleared && v.selectedFolder != nil && *v.selectedFolder == folder {
			v.removeAllMessagesFromList()
			v.resetDetail(messageDetailState{kind: detailEmpty})
		}
		if outcome.SyncRequired || outcome.DestinationSyncRequired || outcome.CacheErr != nil {
			notice.kind = writeConfirmedNeedsSync
			notice.alert = true
		}
	}
	v.emptyFolder.notice = notice
	v.emptyFolder.notice.canReview = errors.Is(err, appshared.ErrAccessDenied) && v.canReviewMailWritePermission()
}

func emptyFolderOutcomeMessage(outcome appmail.EmptyFolderOutcome) (string, theme.Tone) {
	if outcome.CacheErr != nil {
		return emptyFolderCacheErr, theme.ToneWarning
	}
	report := outcome.Report
	switch report.Kind() {
	case appmail.EmptyFolderNothing:
		return "The folder is empty.", theme.ToneSuccess
	case appmail.EmptyFolderAll:
		msg := emptyFolderDone
		if outcome.DestinationSyncRequired {
			msg += emptyFolderSyncNote
		}
		return msg, theme.ToneSuccess
	case appmail.EmptyFolderItems:
		return emptyFolderCountsMessage(report.Counts())
	default:
		return "Sync mail before trying again.", theme.ToneWarning
	}
}

func emptyFolderCountsMessage(c appmail.EmptyFolderCounts) (string, theme.Tone) {
	switch {
	case c.Deleted() == c.Total():
		return "Folder emptied. " + messageCount(c.Total()) + " moved to Deleted Items." + emptyFolderSyncNote, theme.ToneSuccess
	case c.Deleted() == 0 && c.Uncertain() == 0:
		return "Nothing moved. The server refused the request. Try again later.", theme.ToneError
	}
	return fmt.Sprintf("Moved %d of %s to Deleted Items. %d could not move, %d may or may not have moved, %d were not tried. Sync mail to see what is left.",
		c.Deleted(), messageCount(c.Total()), c.Failed(), c.Uncertain(), c.NotAttempted()), theme.ToneWarning
}

func emptyFolderFailureMessage(name string, err error) string {
	var tooLarge *appmail.EmptyFolderTooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return fmt.Sprintf("“%s” has more than %d messages, which is too many to empty at once. Nothing moved.", name, tooLarge.Limit)
	case errors.Is(err, appmail.ErrReadReceiptRisk):
		return "Nothing moved. At least one unread message asks for a read receipt, or its receipt setting could not be verified. Mark the messages as read first."
	}
	return deleteFailureMessage("Couldn't empty the folder.", err)
}

func (v *View) emptyFolderNoticeVisible() bool {
	return v.emptyFolder.notice.kind != writeIdle && !v.emptyFolder.notice.announced
}

func (v *View) buildEmptyFolderNotice() {
	if !v.emptyFolderNoticeVisible() {
		return
	}
	n := v.emptyFolder.notice
	spec := components.InfoBarSpec{
		ID:              "mail-empty-folder-feedback",
		Tone:            n.tone,
		Message:         n.message,
		Alert:           n.alert,
		AccessibleLabel: n.message,
	}
	if n.canReview {
		spec.ActionLabel = "Review permissions…"
		spec.OnAction = v.requestMailWritePermission
	}
	components.InfoBar(spec)
}

// retireEmptyFolderNotice runs after a sync that completed every folder
// round. That round decides an empty that did not settle, so the notice about
// it is stale; a failure notice stays until the user acts again.
func (v *View) retireEmptyFolderNotice(gen uint64) {
	n := v.emptyFolder.notice
	if (n.kind == writeConfirmed || n.kind == writeConfirmedNeedsSync) && gen > n.syncGen {
		v.emptyFolder.notice = emptyDeletedNotice{}
	}
}
