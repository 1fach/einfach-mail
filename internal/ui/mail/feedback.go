package mail

import (
	"errors"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// Feedback comes in two tiers. A result the user needs only to see, and a
// failure that definitely changed nothing, go to the status toast, which goes
// by itself, offers at most one follow-up and never an Undo. Whatever the user
// must act on (an uncertain write, a first sync, a sign-in or permission
// problem) stays in an inline banner with no close button and no timeout.
// Nothing is ever retried for the user.

// notify queues a status toast for the main window, replacing an earlier one.
func (v *View) notify(spec components.StatusToastSpec) {
	v.pendingToast = &spec
}

// failedIn reports an action that failed in pane. A window of its own shows the
// failure in its own inline notice, whether Mail is hidden or not, because the
// toast host is the main window's. The main window keeps its toast. A window
// that has closed has nobody to tell.
func (v *View) failedIn(pane *readerPane, message string) {
	if pane.closed {
		return
	}
	if pane.isPopout {
		pane.detail.failure = readerFailure{message: message}
		return
	}
	v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: message})
}

// keepWriteInWindow keeps a pop-out reader window's failed write in that
// window's inline notice, and drops a late failure whose window has closed.
func keepWriteInWindow(dst *messageWriteStatus, pane *readerPane) {
	if pane == nil {
		return
	}
	if pane.closed {
		*dst = messageWriteStatus{}
	} else if pane.isPopout {
		dst.reader = pane
	}
}

func (v *View) writeStatuses() []*messageWriteStatus {
	return []*messageWriteStatus{
		&v.readStateFeedback, &v.flagFeedback, &v.classificationFeedback, &v.categoryFeedback,
		&v.junkFeedback, &v.moveFeedback, &v.copyFeedback, &v.wellKnownFeedback, &v.permanentFeedback,
	}
}

func (v *View) notifyMoved(label string, dest domainmail.FolderReference) {
	v.notify(components.StatusToastSpec{
		Kind:        components.StatusSuccess,
		Message:     "Moved to " + label + ".",
		ActionLabel: showInFolderLabel,
		OnAction:    func() { v.selectFolder(dest) },
	})
}

const showInFolderLabel = "Show in folder"

// buildToasts builds in the main window, whichever window the result came from.
func (v *View) buildToasts() {
	queued := live(v, func() *components.StatusToastSpec { return v.pendingToast })
	ui.Watch(queued, func(spec, _ *components.StatusToastSpec) {
		if spec == nil {
			return
		}
		shown := *spec
		shown.OnAction = v.act(spec.OnAction)
		shown.OnClose = v.act(func() { v.toastShowing = false })
		v.commit(func() {
			v.pendingToast = nil
			v.toastShowing = true
		})
		components.ShowStatusToast(shown)
	})
}

// announceFeedback turns each finished message result into a toast, once. A
// pending or doubtful result keeps its inline notice.
func (v *View) announceFeedback() {
	// A result stays in the inline notice of the window that raised it while
	// Mail is hidden, because a toast would wait where nobody sees it.
	if v.hidden {
		return
	}
	for _, st := range v.writeStatuses() {
		v.announceWrite(st)
	}
	v.announceFolderFeedback()
	v.announceEmptied(&v.emptyDeleted.notice, v.emptyDeletedNoticeVisible())
	v.announceEmptied(&v.emptyFolder.notice, v.emptyFolderNoticeVisible())
}

func (v *View) announceWrite(st *messageWriteStatus) {
	if st.announced || st.message == "" || st.reader != nil {
		return
	}
	kind := components.StatusSuccess
	switch {
	case st.kind == writeConfirmed && !st.isAlert:
	case st.kind == writeFailed && !st.persist && !st.allowPerm:
		kind = components.StatusError
	default:
		return
	}
	st.announced = true
	v.notify(components.StatusToastSpec{Kind: kind, Message: st.message})
}

// announceFolderFeedback keeps a change that needs a permission review inline.
func (v *View) announceFolderFeedback() {
	if v.folderFeedbackMsg == "" || v.folderCreate.open || v.folderRename.open || v.folderMove.open || v.folderFeedbackPerm || v.folderFeedbackPersist {
		return
	}
	kind := components.StatusSuccess
	if v.folderFeedbackAlert {
		kind = components.StatusError
	}
	v.notify(components.StatusToastSpec{Kind: kind, Message: v.folderFeedbackMsg})
	v.folderFeedbackMsg, v.folderFeedbackAlert = "", false
}

// confirmFolderChange replaces any earlier notice, including one that stayed
// inline, so the success reaches the toast.
func (v *View) confirmFolderChange(message string) {
	v.folderFeedbackMsg = message
	v.folderFeedbackAlert = false
	v.folderFeedbackPerm = false
	v.folderFeedbackPersist = false
}

// announceEmptied keeps a partial or unreconciled empty inline, since it blocks
// further writes until a sync.
func (v *View) announceEmptied(n *emptyDeletedNotice, visible bool) {
	if n.announced || !visible || n.kind != writeConfirmed || n.alert || n.message == "" {
		return
	}
	if n.tone != theme.ToneSuccess {
		return
	}
	n.announced = true
	v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: n.message})
}

// authIcon is the shield of a notice that asks the user to sign in or review
// permissions, and nil, the tone's own glyph, for any other.
func authIcon(err error) *ui.SVG {
	if errors.Is(err, appshared.ErrSignInRequired) || errors.Is(err, appshared.ErrAccessDenied) {
		return icons.ShieldWarning
	}
	return nil
}

// persistentFailure reports a failed write that must stay inline: the server
// may or may not have applied it, or the user has to sign in or review
// permissions before another try can work.
func persistentFailure(err error) bool {
	return errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) ||
		errors.Is(err, appshared.ErrSignInRequired) ||
		errors.Is(err, appshared.ErrAccessDenied) ||
		errors.Is(err, appmail.ErrFolderHierarchyChanged)
}

func tabFor(target domainmail.InferenceClassification) inboxTab {
	if target == domainmail.InferenceClassificationOther {
		return inboxTabOther
	}
	return inboxTabFocused
}
