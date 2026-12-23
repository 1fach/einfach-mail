package mail

import (
	"errors"
	"slices"

	"github.com/egoist/mygo/ui"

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

// permanentDeleteTarget is a message a permanent delete was sent for.
type permanentDeleteTarget struct {
	folder    domainmail.FolderReference
	messageID domainshared.MessageID
}

// permanentDeleteState holds the confirmation dialog and the one delete whose
// outcome is unknown. The folder write marker blocks every other write in
// Deleted Items until the next sync decides it.
type permanentDeleteState struct {
	confirmOpen bool
	target      permanentDeleteTarget
	unresolved  *permanentDeleteTarget
	// kept is the message a sync found still cached after an unknown outcome:
	// the delete did not happen. The notice shows in any folder and goes away
	// when the user opens that folder again or starts another permanent delete.
	kept *permanentDeleteTarget
	// seq numbers the permanent deletes and cache reads that decide an unknown
	// outcome. A read that returns after a newer one started describes an
	// operation the user has since replaced, so its answer is dropped.
	seq uint64
}

// beginOperation marks that the user started a new permanent delete.
func (s *permanentDeleteState) beginOperation() { s.seq++ }

// beginReconciliation numbers one cache read that decides an unknown outcome.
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

// permanentDeleteCommands offers the action for a cached message in Deleted
// Items. It is secondary so that a short bar moves it into the overflow menu
// before the ordinary commands.
func (v *View) permanentDeleteCommands(msgID domainshared.MessageID) []components.Command {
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
		OnClick:   v.askPermanentDelete,
	}}
}

func (v *View) askPermanentDelete() {
	if v.selectedFolder == nil || v.workflow == nil || !v.selectedFolderIsDeletedItems() ||
		!v.mailWriteAllowed(domainaccount.MailActionPermanentDelete) {
		return
	}
	msgID, ok := v.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	v.permanentDelete.target = permanentDeleteTarget{folder: *v.selectedFolder, messageID: msgID}
	v.permanentDelete.confirmOpen = true
}

// buildPermanentDeleteDialog asks for confirmation. MyGo focuses the last
// button that is not destructive, so Enter and Escape both keep the message.
func (v *View) buildPermanentDeleteDialog() {
	if !v.permanentDelete.confirmOpen {
		return
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep v.permanentDelete.confirmOpen in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&v.permanentDelete.confirmOpen, "Delete this message permanently?", permanentDeleteWarning,
		ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: permanentDeleteLabel, Destructive: true}) {
	case 1:
		v.startPermanentDelete(v.permanentDelete.target)
	}
}

func (v *View) startPermanentDelete(target permanentDeleteTarget) {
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
			v.finishPermanentDelete(target, outcome, err)
		})
	}()
}

func (v *View) finishPermanentDelete(target permanentDeleteTarget, outcome appmail.PermanentDeleteOutcome, err error) {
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

// reconcilePermanentDelete runs after a sync that completed every folder
// round, in whatever folder the user is looking at. It asks the cache, not the
// visible list, whether the message is still there: a message the delta
// removed is gone, one still cached was not deleted.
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

// settlePermanentDeleteReconciliation applies the answer of the cache read
// numbered seq. A newer delete or read supersedes it. A failed read decides
// nothing: the outcome stays unresolved for the next completed sync.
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

func (v *View) buildPermanentDeleteNotice() {
	if v.permanentDelete.kept == nil {
		return
	}
	components.InfoBar(components.InfoBarSpec{
		ID:              "mail-permanent-delete-kept",
		Tone:            theme.ToneWarning,
		Message:         permanentDeleteKept,
		AccessibleLabel: permanentDeleteKept,
	})
}

func permanentDeleteFailureMessage(err error) string {
	return deleteFailureMessage("Couldn't delete the message permanently.", err)
}

// deleteFailureMessage prefixes the provider's reason when it is one the user
// can act on, and otherwise points at the connection.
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
