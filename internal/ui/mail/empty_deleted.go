package mail

import (
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	emptyDeletedLabel        = "Empty Deleted Items"
	emptyDeletedConfirmLabel = "Empty permanently"
	emptyDeletedTitle        = "Empty Deleted Items permanently?"
	emptyDeletedWarning      = "Every message in Deleted Items is deleted permanently, including older ones this device has not downloaded. " +
		"This cannot be undone. Subfolders and their messages are not deleted."
	emptyDeletedProgress = "Emptying Deleted Items…"
	emptyDeletedUnknown  = "Deleted Items may or may not have been emptied. The list stays as it is until the next sync confirms."
	emptyDeletedCacheErr = "Deleted Items was emptied, but the local cache needs synchronization."
)

// emptyDeletedState holds the confirmation dialog and the notice about the last
// empty. The folder write marker blocks every other write in Deleted Items
// until a sync decides an empty that did not settle.
type emptyDeletedState struct {
	confirmOpen bool
	notice      emptyDeletedNotice
}

type emptyDeletedNotice struct {
	kind    writeFeedbackKind
	folder  domainmail.FolderReference
	message string
	tone    theme.Tone
	alert   bool
	// syncGen is the latest sync generation when the outcome arrived. Only a
	// later complete sync can decide an unsettled empty and retire its notice.
	syncGen uint64
	// canReview offers the permission review after an access denial.
	canReview bool
}

// emptyDeletedAvailable reports whether the command exists: the account can
// empty Deleted Items and the folder on screen is Deleted Items.
func (v *View) emptyDeletedAvailable() bool {
	return v.selectedFolder != nil &&
		v.mailCaps().Supports(domainaccount.MailActionEmptyDeletedItems) &&
		v.selectedFolderIsDeletedItems()
}

// emptyDeletedAllowed reports whether the command may run now.
func (v *View) emptyDeletedAllowed() bool {
	return v.emptyDeletedAvailable() && v.mailWriteAllowed(domainaccount.MailActionEmptyDeletedItems)
}

func (v *View) buildEmptyDeletedButton(c *ui.Context) {
	if !v.emptyDeletedAvailable() {
		return
	}
	pending := v.emptyDeleted.notice.kind == writePending
	label := emptyDeletedLabel
	if pending {
		label = "Emptying…"
	}
	allowed := v.emptyDeletedAllowed()
	btn := ui.Button(c.Key("mail-empty-deleted"), label).
		Disabled(pending || !allowed).
		OnClick(func() {
			if v.emptyDeletedAllowed() {
				v.emptyDeleted.confirmOpen = true
			}
		})
	if !pending && !allowed {
		btn.Tooltip(v.emptyDeletedUnavailableReason())
	}
}

func (v *View) emptyDeletedUnavailableReason() string {
	if v.folderWriteSyncReq {
		return "Sync this folder before emptying it."
	}
	if v.messageUpdateInProgress() {
		return "Wait for the current mail change to finish."
	}
	return "Complete a successful mail sync before emptying Deleted Items."
}

// emptyDeletedConfirmText states the stakes and, when the cache can say, how many
// messages this device lists. That count is the cache's, not the server's.
func (v *View) emptyDeletedConfirmText() string {
	text := emptyDeletedWarning
	if v.listState == listReady && len(v.messages) > 0 {
		text += fmt.Sprintf(" This device lists %s as of the last sync; the server may hold more.", messageCount(len(v.messages)))
	}
	return text
}

func messageCount(n int) string {
	if n == 1 {
		return "1 message"
	}
	return fmt.Sprintf("%d messages", n)
}

// buildEmptyDeletedDialog asks for confirmation. MyGo focuses the last button
// that is not destructive, so Enter and Escape both keep the messages.
func (v *View) buildEmptyDeletedDialog(c *ui.Context) {
	if !v.emptyDeleted.confirmOpen {
		return
	}
	switch ui.AlertDialogWith(c, &v.emptyDeleted.confirmOpen, emptyDeletedTitle, v.emptyDeletedConfirmText(),
		ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: emptyDeletedConfirmLabel, Destructive: true}) {
	case 1:
		if v.selectedFolder != nil {
			v.startEmptyDeleted(*v.selectedFolder)
		}
	}
}

func (v *View) startEmptyDeleted(folder domainmail.FolderReference) {
	if v.workflow == nil || v.messageUpdateActive || !v.emptyDeletedAllowed() {
		return
	}
	v.messageUpdateActive = true
	v.emptyDeleted.notice = emptyDeletedNotice{kind: writePending, folder: folder, message: emptyDeletedProgress, tone: theme.ToneInfo}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.EmptyDeletedItems(ctx, folder)
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		v.postUI(func() {
			v.messageUpdateActive = false
			if v.selectedFolder != nil && *v.selectedFolder == folder {
				v.folderWriteSyncReq = writeReq
			}
			v.finishEmptyDeleted(folder, outcome, err)
		})
	}()
}

func (v *View) finishEmptyDeleted(folder domainmail.FolderReference, outcome appmail.EmptyFolderOutcome, err error) {
	notice := emptyDeletedNotice{folder: folder, syncGen: v.syncGen}
	switch {
	case errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown):
		notice.kind, notice.message, notice.tone = writeConfirmedNeedsSync, emptyDeletedUnknown, theme.ToneWarning
	case err != nil:
		notice.kind, notice.message, notice.tone, notice.alert = writeFailed, emptyDeletedFailureMessage(err), theme.ToneError, true
	default:
		notice.kind = writeConfirmed
		notice.message, notice.tone = emptyDeletedOutcomeMessage(outcome)
		if outcome.CacheCleared {
			v.removeAllMessagesFromList()
			v.resetDetail(messageDetailState{kind: detailEmpty})
		}
		if outcome.SyncRequired || outcome.CacheErr != nil {
			notice.kind = writeConfirmedNeedsSync
			notice.alert = true
		}
	}
	v.emptyDeleted.notice = notice
}

// removeAllMessagesFromList empties the list the user sees, after the server
// confirmed that Deleted Items holds nothing.
func (v *View) removeAllMessagesFromList() {
	for _, m := range v.messages {
		v.search.drop(m.ID())
	}
	v.messages = nil
	if v.search.phase == searchRunningLocal {
		v.runSearch()
	}
}

func emptyDeletedOutcomeMessage(outcome appmail.EmptyFolderOutcome) (string, theme.Tone) {
	if outcome.CacheErr != nil {
		return emptyDeletedCacheErr, theme.ToneWarning
	}
	report := outcome.Report
	switch report.Kind() {
	case appmail.EmptyFolderNothing:
		return "Deleted Items is empty.", theme.ToneSuccess
	case appmail.EmptyFolderAll:
		return "Deleted Items emptied.", theme.ToneSuccess
	case appmail.EmptyFolderItems:
		return emptyDeletedCountsMessage(report.Counts())
	default:
		return "Sync mail before trying again.", theme.ToneWarning
	}
}

func emptyDeletedCountsMessage(c appmail.EmptyFolderCounts) (string, theme.Tone) {
	switch {
	case c.Deleted() == c.Total():
		return "Deleted Items emptied. " + messageCount(c.Total()) + " deleted permanently.", theme.ToneSuccess
	case c.Deleted() == 0 && c.Uncertain() == 0:
		return "Nothing was deleted. The server refused the request. Try again later.", theme.ToneError
	}
	var rest []string
	if c.Failed() > 0 {
		rest = append(rest, fmt.Sprintf("%d could not be deleted", c.Failed()))
	}
	if c.Uncertain() > 0 {
		rest = append(rest, fmt.Sprintf("%d may or may not have been deleted", c.Uncertain()))
	}
	if c.NotAttempted() > 0 {
		verb := "were"
		if c.NotAttempted() == 1 {
			verb = "was"
		}
		rest = append(rest, fmt.Sprintf("%d %s not tried", c.NotAttempted(), verb))
	}
	return fmt.Sprintf("Deleted %d of %s. %s. Sync mail to see what is left.", c.Deleted(), messageCount(c.Total()), strings.Join(rest, ", ")),
		theme.ToneWarning
}

func emptyDeletedFailureMessage(err error) string {
	var tooLarge *appmail.EmptyFolderTooLargeError
	if errors.As(err, &tooLarge) {
		return fmt.Sprintf("Deleted Items has more than %d messages, which is too many to empty at once. Nothing was deleted.", tooLarge.Limit)
	}
	return deleteFailureMessage("Couldn't empty Deleted Items.", err)
}

// emptyDeletedNoticeVisible reports whether the notice shows for the folder on screen.
func (v *View) emptyDeletedNoticeVisible() bool {
	return v.emptyDeleted.notice.kind != writeIdle && v.selectedFolder != nil && v.emptyDeleted.notice.folder == *v.selectedFolder
}

func (v *View) buildEmptyDeletedNotice(c *ui.Context) {
	if !v.emptyDeletedNoticeVisible() {
		return
	}
	n := v.emptyDeleted.notice
	components.InfoBar(c, components.InfoBarSpec{
		ID:              "mail-empty-deleted-feedback",
		Tone:            n.tone,
		Message:         n.message,
		Alert:           n.alert,
		AccessibleLabel: n.message,
	})
}

// retireEmptyDeletedNotice runs after a sync that completed every folder
// round. That round decides an empty that did not settle, so the notice about
// it is stale; a failure notice stays until the user acts again.
func (v *View) retireEmptyDeletedNotice(gen uint64) {
	n := v.emptyDeleted.notice
	if (n.kind == writeConfirmed || n.kind == writeConfirmedNeedsSync) && gen > n.syncGen {
		v.emptyDeleted.notice = emptyDeletedNotice{}
	}
}
