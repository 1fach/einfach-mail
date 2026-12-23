package calendar

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// What the person needs only to see goes to the window's status toast: one
// frosted pill that goes by itself, offers no Undo and never retries anything.
// A write that may or may not have happened, a failed sync and the rest of
// notices.go stay inline.

// Messages of the status toasts.
const (
	syncedToast        = "Calendar is up to date."
	eventCreatedToast  = "Event created."
	eventUpdatedToast  = "Event updated."
	eventDeletedToast  = "Event deleted."
	responseSentToast  = "Response sent."
	loadingEventsLabel = "Loading events…"
)

// notify queues a status toast for the next build. A later one replaces it,
// because the window shows one at a time.
func (v *View) notify(spec components.StatusToastSpec) {
	v.pendingToast = &spec
}

// flushToast announces the results that finished since the last build and shows
// the newest status toast. It runs at the start of a build, on the UI thread.
func (v *View) flushToast(c *ui.Context) {
	v.announceFeedback()
	spec := v.pendingToast
	if spec == nil {
		return
	}
	v.pendingToast = nil
	components.ShowStatusToast(c, *spec)
}

// syncOnRequest syncs because the person asked to, which is the one sync whose
// result is worth a toast: the automatic ones say nothing while they work out.
func (v *View) syncOnRequest() {
	v.Refresh()
	v.syncRequested = v.status.active()
}

// announceFeedback turns what finished since the last build into toasts, each
// once. A failed sync keeps its inline banner, and so does a partial refresh.
func (v *View) announceFeedback() {
	if v.syncRequested && !v.status.active() {
		v.syncRequested = false
		if v.status == statusUpToDate && !v.calendarWarn {
			v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: syncedToast})
		}
	}
	v.announceDialogResults()
}

// announceDialogResults reports a confirmed write when its dialog closes, which
// takes the dialog's own outcome text with it. A write whose outcome is unknown,
// or that the cache does not show yet, never closes into a toast: its dialog and
// the banner that follows say so until the calendar syncs.
func (v *View) announceDialogResults() {
	if closed := v.watchedComposer; closed != nil && closed != v.composer {
		switch closed.phase {
		case phaseCreated:
			v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: eventCreatedToast})
		case phaseUpdated:
			v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: eventUpdatedToast})
		case phaseDeleted:
			v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: eventDeletedToast})
		}
	}
	v.watchedComposer = v.composer
	if closed := v.watchedResponder; closed != nil && closed != v.responder && closed.phase == responseSent {
		v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: responseSentToast})
	}
	v.watchedResponder = v.responder
}

// loadingInPlace reports whether the period has nothing to show yet and is
// loading, which gets a spinner where its events will appear.
func (v *View) loadingInPlace() bool { return v.status.active() && len(v.events) == 0 }

// buildLoadingSpinner is the quiet spinner over an empty grid that is loading.
// It lets the pointer through, so the slots under it keep their menus.
func (v *View) buildLoadingSpinner(c *ui.Context, top float32) {
	if !v.loadingInPlace() {
		return
	}
	p := theme.Of(c)
	ui.Row(c.Key("calendar-loading")).Absolute().Top(top).Left(0).Right(0).
		Justify(ui.Center).AlignItems(ui.Center).Gap(theme.SpaceS).PassThrough().
		Role(ui.RoleStatus).Label(loadingEventsLabel).Children(func() {
		ui.Spinner(c).Label(loadingEventsLabel).PassThrough()
		ui.Text(c, loadingEventsLabel).FontSize(theme.Caption(c)).TextColor(p.TextMuted).PassThrough()
	})
}
