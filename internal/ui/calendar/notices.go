package calendar

import (
	"errors"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appshared "einfach-mail/internal/application/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// A banner here has no close button and no timeout, as the person must act on
// what it says.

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

func (v *View) hasWriteCapability() bool { return !v.capabilities().IsReadOnly() }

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
