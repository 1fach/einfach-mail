package calendar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// A status toast goes away by itself, offers no Undo and never retries. A write
// that may or may not have happened, a failed sync and the rest of notices.go
// stay inline.

const (
	syncedToast        = "Calendar is up to date."
	eventCreatedToast  = "Event created."
	eventUpdatedToast  = "Event updated."
	eventDeletedToast  = "Event deleted."
	responseSentToast  = "Response sent."
	loadingEventsLabel = "Loading events…"
)

// notify replaces a queued toast, as the window shows one at a time.
func (v *View) notify(spec components.StatusToastSpec) {
	v.pendingToast = &spec
}

// showToasts shows queued toasts only while the view it is made in lasts.
func (v *View) showToasts() {
	ui.Watch(func() *components.StatusToastSpec {
		v.rev.Follow()
		return v.pendingToast
	}, func(spec, _ *components.StatusToastSpec) {
		if spec == nil {
			return
		}
		v.pendingToast = nil
		components.ShowStatusToast(*spec)
	})
}

// syncOnRequest marks the sync as asked for. Only such a sync is worth a toast.
func (v *View) syncOnRequest() {
	v.commit(func() {
		v.Refresh()
		v.syncRequested = v.status.active()
	})
}

// announceFeedback leaves a failed sync and a partial refresh to their inline
// banners.
func (v *View) announceFeedback() {
	if v.syncRequested && !v.status.active() {
		v.syncRequested = false
		if v.status == statusUpToDate && !v.calendarWarn {
			v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: syncedToast})
		}
	}
	v.announceDialogResults()
}

// announceDialogResults reports a confirmed write when its dialog closes. A
// write whose outcome is unknown, or that the cache does not show yet, never
// closes into a toast: its dialog and then the banner say so until the calendar
// syncs.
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

func (v *View) loadingInPlace() bool { return v.status.active() && len(v.events) == 0 }

// buildLoadingSpinner lets the pointer through, so the slots under it keep
// their menus.
func (v *View) buildLoadingSpinner(top func() float32) {
	ui.Show(components.Derive(&v.rev, v.loadingInPlace), func() {
		p := theme.Of()
		ui.Row().Key("calendar-loading").Style(s.Position(s.Absolute), s.Top(top), s.Left(0), s.Right(0), s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.SpaceS)).PassThrough(true).
			Role(ui.RoleStatus).Label(loadingEventsLabel).Children(func() {
			ui.Spinner().Label(loadingEventsLabel).PassThrough(true)
			ui.Text(loadingEventsLabel).Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted)).PassThrough(true)
		})
	})
}
