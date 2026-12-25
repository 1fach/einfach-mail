package mail

import (
	"errors"
	"slices"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	permanentDeleteLabel   = "Delete permanently"
	permanentDeleteWarning = "This message is deleted permanently. This cannot be undone."
	permanentDeleteUnknown = "The message may or may not have been deleted. It stays in the list until the next sync confirms."
	permanentDeleteKept    = "The message was not deleted. It is still in Deleted Items."
)

type permanentDeleteTarget struct {
	folder    domainmail.FolderReference
	messageID domainshared.MessageID
}

// permanentDeleteState holds the confirmation and the one delete whose outcome
// is unknown. The folder write marker blocks every other write in Deleted Items
// until the next sync decides it.
type permanentDeleteState struct {
	confirmOpen bool
	target      permanentDeleteTarget
	unresolved  *permanentDeleteTarget
	// kept is the message a sync found still cached after an unknown outcome,
	// so it was not deleted. Its notice shows in any folder until the user
	// opens that folder again or starts another permanent delete.
	kept *permanentDeleteTarget
	// seq numbers the permanent deletes and the cache reads that decide an
	// unknown outcome. A read that returns after a newer one started is
	// dropped.
	seq uint64
}

func (s *permanentDeleteState) beginOperation() { s.seq++ }

func (s *permanentDeleteState) beginReconciliation() uint64 {
	s.seq++
	return s.seq
}

func (v *View) selectedFolderIsDeletedItems() bool {
	if v.selectedFolder == nil {
		return false
	}
	for _, f := range v.folders {
		if f.Reference() == *v.selectedFolder {
			kind, ok := f.Kind().Get()
			return ok && kind == domainmail.FolderKindDeletedItems
		}
	}
	return false
}

// permanentDeleteCommands marks the command secondary, so a short bar moves it
// into the overflow menu before the ordinary commands.
func (v *View) permanentDeleteCommands(pane *readerPane, msgID domainshared.MessageID) []components.Command {
	if !v.mailCaps().Supports(domainaccount.MailActionPermanentDelete) || !v.selectedFolderIsDeletedItems() {
		return nil
	}
	label := permanentDeleteLabel
	if v.permanentFeedback.kind == writePending && v.permanentFeedback.messageID == msgID {
		label = "Deleting…"
	}
	return []components.Command{{
		ID:        "message-permanent-delete",
		Label:     label,
		Icon:      icons.Trash,
		Secondary: true,
		Disabled:  !v.mailWriteAllowed(domainaccount.MailActionPermanentDelete),
		OnClick:   func() { v.askPermanentDelete(pane) },
	}}
}

func (v *View) askPermanentDelete(pane *readerPane) {
	if v.messageDialogOpen() {
		return
	}
	if v.selectedFolder == nil || v.workflow == nil || !v.selectedFolderIsDeletedItems() ||
		!v.mailWriteAllowed(domainaccount.MailActionPermanentDelete) {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	v.permanentDelete.target = permanentDeleteTarget{folder: *v.selectedFolder, messageID: msgID}
	v.permanentDelete.confirmOpen = true
	v.dialogPane = pane
}

// buildPermanentDeleteDialog starts on Cancel, so Enter and Escape both keep
// the message.
func (v *View) buildPermanentDeleteDialog(pane *readerPane) {
	v.confirm(confirmSpec{
		open:      func() bool { return v.permanentDelete.confirmOpen && v.dialogPane == pane },
		dismissed: func() { v.permanentDelete.confirmOpen = false },
		title:     components.Fixed("Delete this message permanently?"),
		message:   components.Fixed(permanentDeleteWarning),
		cancel:    "Cancel",
		action: confirmAction{label: permanentDeleteLabel, destructive: true, onClick: v.act(func() {
			v.permanentDelete.confirmOpen = false
			v.startPermanentDelete(pane, v.permanentDelete.target)
		})},
	})
}

func (v *View) startPermanentDelete(pane *readerPane, target permanentDeleteTarget) {
	if v.workflow == nil || v.messageUpdateActive {
		return
	}
	v.messageUpdateActive = true
	v.permanentDelete.beginOperation()
	v.permanentDelete.kept = nil
	v.permanentFeedback = messageWriteStatus{
		kind:       writePending,
		messageID:  target.messageID,
		message:    "Deleting message permanently…",
		actionKind: "permanent-delete",
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.PermanentlyDeleteMessage(ctx, target.folder, target.messageID)
		v.postUI(func() {
			v.messageUpdateActive = false
			v.finishPermanentDelete(pane, target, outcome, err)
		})
	}()
}

func (v *View) finishPermanentDelete(pane *readerPane, target permanentDeleteTarget, outcome appmail.PermanentDeleteOutcome, err error) {
	switch {
	case errors.Is(err, appmail.ErrPermanentDeleteOutcomeUnknown):
		v.permanentFeedback = messageWriteStatus{}
		v.clearDetailOf(target.messageID)
		v.permanentDelete.unresolved = &target
		v.writeRecovery = recoveryPermanentDeleteOutcomeUnknown
	case err != nil:
		v.permanentFeedback = messageWriteStatus{
			kind:       writeFailed,
			messageID:  target.messageID,
			message:    permanentDeleteFailureMessage(err),
			isAlert:    true,
			allowPerm:  errors.Is(err, appshared.ErrAccessDenied),
			persist:    persistentFailure(err),
			actionKind: "permanent-delete",
		}
		keepWriteInWindow(&v.permanentFeedback, pane)
	default:
		v.permanentFeedback = messageWriteStatus{}
		v.removeMessageFromList(target.messageID)
		v.clearDetailOf(target.messageID)
		v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: "Message deleted permanently."})
		if outcome.CacheErr != nil {
			v.writeRecovery = recoveryPermanentDeleteCacheNeedsSync
		}
	}
}

// reconcilePermanentDelete is for after a sync that completed every folder
// round. It asks the cache, not the visible list, because the user may be in
// another folder: a message the delta removed is gone, one still cached was not
// deleted.
func (v *View) reconcilePermanentDelete() {
	target := v.permanentDelete.unresolved
	v.permanentDelete.unresolved = nil
	if target == nil || v.workflow == nil {
		return
	}
	seq := v.permanentDelete.beginReconciliation()
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		messages, err := workflow.ListCachedMessages(ctx, target.folder)
		still := slices.ContainsFunc(messages, func(m domainmail.Message) bool { return m.ID() == target.messageID })
		v.postUI(func() { v.settlePermanentDeleteReconciliation(seq, *target, still, err) })
	}()
}

// settlePermanentDeleteReconciliation drops the answer of read seq when a newer
// delete or read supersedes it. A failed read decides nothing: the outcome
// stays unresolved for the next completed sync.
func (v *View) settlePermanentDeleteReconciliation(seq uint64, target permanentDeleteTarget, still bool, readErr error) {
	if seq != v.permanentDelete.seq {
		return
	}
	switch {
	case readErr != nil:
		v.permanentDelete.unresolved = &target
	case still:
		v.permanentDelete.kept = &target
	}
}

func (v *View) permanentDeleteNotice() (components.InfoBarSpec, bool) {
	return components.InfoBarSpec{
		ID:              "mail-permanent-delete-kept",
		Tone:            theme.ToneWarning,
		Message:         permanentDeleteKept,
		AccessibleLabel: permanentDeleteKept,
	}, v.permanentDelete.kept != nil
}

func permanentDeleteFailureMessage(err error) string {
	return deleteFailureMessage("Couldn't delete the message permanently.", err)
}

func deleteFailureMessage(prefix string, err error) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied), errors.Is(err, appshared.ErrSignInRequired),
		errors.Is(err, appshared.ErrRateLimited), errors.Is(err, appmail.ErrMessageChanged),
		errors.Is(err, appmail.ErrFolderSyncRequired), errors.Is(err, appmail.ErrAccountSyncRequired),
		errors.Is(err, appshared.ErrUnsupportedOperation):
		return prefix + " " + mailErrorMessage(err)
	default:
		return prefix + " Check your connection and try again."
	}
}
