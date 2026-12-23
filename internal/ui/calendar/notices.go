package calendar

import (
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// Feedback comes in two tiers. What the person needs only to see goes to the
// window's status toast (feedback.go). Whatever they must act on stays in a
// banner here, with no close button and no timeout: a failed sync, a calendar
// that did not refresh, the system time zone falling back to UTC, a write that
// waits for a sync and a saved creation whose outcome is unknown. Loading is
// quiet: the Sync glyph turns, and an empty period shows a spinner in place.

// notices returns the persistent banners to show, in order. No banner is
// returned while everything is fine, so the calendar draws no row for them.
func (v *View) notices() []components.InfoBarSpec {
	var specs []components.InfoBarSpec
	if spec, ok := v.statusNotice(); ok {
		specs = append(specs, spec)
	}
	if spec, ok := v.calendarNotice(); ok {
		specs = append(specs, spec)
	}
	if v.period.IsUTCFallback() {
		specs = append(specs, components.InfoBarSpec{ID: "calendar-utc", Tone: theme.ToneWarning, Message: utcFallbackMessage})
	}
	if spec, ok := v.writeReadinessNotice(); ok {
		specs = append(specs, spec)
	}
	if spec, ok := v.pendingCreationNotice(); ok {
		specs = append(specs, spec)
	}
	return specs
}

// buildNotices builds the banners above the period, or nothing at all.
func (v *View) buildNotices() {
	specs := live(v, v.notices)
	ui.Show(components.Derive(&v.rev, func() bool { return len(v.notices()) > 0 }), func() {
		ui.Column().Key("calendar-notices").Style(s.NoShrink(true), s.Gap(theme.SpaceS), s.Padding(theme.SpaceS, theme.SpaceL)).Children(func() {
			ui.ForStore(specs, func(spec components.InfoBarSpec) string { return spec.ID }, func(spec *ui.Store[components.InfoBarSpec]) {
				components.InfoBar(spec.Get)
			})
		})
	})
}

// hasWriteCapability reports whether the account can change events at all.
func (v *View) hasWriteCapability() bool { return !v.capabilities().IsReadOnly() }

// statusNotice is the failed sync. A rejected sync position offers a rebuild of
// the period. A period that loads or is up to date has no banner.
func (v *View) statusNotice() (components.InfoBarSpec, bool) {
	if v.status != statusFailed {
		return components.InfoBarSpec{}, false
	}
	message := calendarErrorMessage(v.statusErr, len(v.events) > 0, v.canReviewWritePermission(), v.period.Kind())
	spec := components.InfoBarSpec{
		ID: "calendar-status", Tone: theme.ToneError, Message: message, Alert: true, AccessibleLabel: message,
	}
	if errors.Is(v.statusErr, appshared.ErrDeltaCursorRejected) {
		spec.ActionLabel, spec.OnAction = rebuildLabel(v.period.Kind()), v.RebuildPeriod
	}
	return spec, true
}

// calendarNotice says a calendar did not refresh, and offers a rebuild when a
// saved sync position was rejected.
func (v *View) calendarNotice() (components.InfoBarSpec, bool) {
	if !v.calendarWarn || v.status.active() {
		return components.InfoBarSpec{}, false
	}
	spec := components.InfoBarSpec{ID: "calendar-sync-warning", Tone: theme.ToneWarning, Message: calendarsNotRefreshedMessage}
	if v.cursorRejected {
		spec.ActionLabel, spec.OnAction = rebuildLabel(v.period.Kind()), v.RebuildPeriod
	}
	return spec, true
}

// writeReadinessNotice says writes wait for a sync, with the sync as its one
// action. It stays while the account can write and no sync runs.
func (v *View) writeReadinessNotice() (components.InfoBarSpec, bool) {
	msg := writeReadinessMessage(v.writeReadiness, v.period.Kind())
	if msg == "" || v.status.active() || !v.hasWriteCapability() {
		return components.InfoBarSpec{}, false
	}
	return components.InfoBarSpec{
		ID: "calendar-write-readiness", Tone: theme.ToneInfo, Message: msg,
		ActionLabel: syncLabel, OnAction: v.syncOnRequest,
	}, true
}

// pendingCreationNotice offers to resolve the account's saved creation, which
// blocks new events until it is checked or cleared.
func (v *View) pendingCreationNotice() (components.InfoBarSpec, bool) {
	pending, ok := v.pendingCreation.Get()
	if !ok {
		return components.InfoBarSpec{}, false
	}
	label, _ := creationAction(pending, true)
	subject := pending.Creation().Draft().Subject()
	message := "Saved event draft: " + subject + ". This event may already exist; check its status before creating another."
	if pending.IsRejected() {
		message = "Saved event draft: " + subject + ". The calendar server rejected it; clear the draft before creating another."
	}
	spec := components.InfoBarSpec{ID: "calendar-pending-creation", Tone: theme.ToneWarning, Message: message}
	if v.canCreate() {
		spec.ActionLabel, spec.OnAction = label, v.OpenCreateComposer
	}
	return spec, true
}
