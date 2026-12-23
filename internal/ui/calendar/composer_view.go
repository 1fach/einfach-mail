package calendar

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// composerMaxHeight is the tallest the dialog grows before its form scrolls:
// most of the window, so the title and buttons stay on screen at large text
// sizes and in short windows.
func composerMaxHeight() float32 {
	c := ui.Current()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	_, windowHeight := c.Size()
	if windowHeight <= 0 {
		return composerFallbackMaxHeight
	}
	return float32(windowHeight) * 0.9
}

// composerFallbackMaxHeight bounds the dialog before the window reports a size.
const composerFallbackMaxHeight = 680

// buildComposer builds the event dialog. It cannot be dismissed while a
// write is in flight, as its outcome must be shown.
func (v *View) buildComposer() {
	comp := v.composer
	if comp == nil {
		return
	}
	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep comp.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	modal := ui.Modal(&comp.open, func() {
		v.buildComposerBody(comp)
	}).Key("event-composer")

	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if modal.Dismissed() && comp.writeInFlight() {
		comp.open = true
	}
	if !comp.open {
		v.CloseComposer()
		return
	}
	subject := comp.subject
	if subject == "" {
		subject = "this appointment"
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep comp.confirmDelete in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&comp.confirmDelete, "Delete “"+subject+"”?",
		comp.deleteMessage(),
		ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: "Delete", Destructive: true}) {
	case 1:
		v.ConfirmDelete()
	}
	title, send := comp.inviteWording()
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep comp.confirmInvites in a *ui.Signal and pass it
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&comp.confirmInvites, title,
		inviteConfirmMessage, ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: send}).Key("composer-confirm-invites") {
	case 1:
		v.ConfirmInvites()
	}
}

func (v *View) buildComposerBody(comp *composer) {
	p := theme.Of()
	caps := v.capabilities()
	// TODO(mygo 1.0): .MaxHeight(composerMaxHeight()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("composer-body").Style(s.Width(420), s.MaxHeight(composerMaxHeight()), s.Gap(theme.SpaceM)).Children(func() {
		ui.Text(comp.title).Style(s.FontSize(theme.Subtitle()), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
		// The form scrolls, so the title and the buttons stay reachable at
		// large text sizes and in short windows.
		ui.ScrollView().Key("composer-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			v.buildComposerForm(comp, p, caps)
		})
		v.buildComposerButtons(comp)
	})
}

func (v *View) buildComposerForm(comp *composer, p theme.Palette, caps domainaccount.CalendarCapabilities) {
	ui.Column().Key("composer-form").Style(s.NoShrink(true), s.Gap(theme.SpaceM)).Children(func() {
		if comp.phase == phaseChooseScope {
			v.buildScopeChoice()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if comp.phase == phaseLoading {
			ui.Row().Key("composer-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
				ui.Spinner().Label("Checking event details…")
				ui.Text("Checking event details…")
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if note := comp.pendingNote(); note != "" {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(note).Style(s.TextColor(p.TextMuted))
			ui.Text("Saved event: " + comp.creation.Draft().Subject()).Style(s.FontWeight(s.Bold))
		}
		if comp.showFields(caps) {
			v.buildComposerFields(comp)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if comp.phase == phaseInvalidDraft || comp.phase == phaseEditInvalid {
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(draftErrorText(comp.draftErr)).Key("composer-validation").
				Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
		}
		if status := comp.statusText(); status != "" {
			components.InfoBar(components.InfoBarSpec{
				ID: "composer-status", Tone: comp.statusTone(), Message: status,
				Alert: comp.statusTone() == theme.ToneError,
			})
		}
		if comp.needsPermissionReview() {
			spec := components.InfoBarSpec{ID: "composer-permission", Tone: theme.ToneInfo, Message: permissionUnavailableNote}
			if v.canReviewWritePermission() {
				spec.Message, spec.ActionLabel, spec.OnAction = permissionNote, permissionReview, v.ReviewWritePermission
			}
			components.InfoBar(spec)
		}
	})
}

// buildScopeChoice asks whether to change one occurrence of a repeating event
// or the whole series.
func (v *View) buildScopeChoice() {
	ui.Text("This is a repeating event. What do you want to change?")
	ui.Row().Key("event-scope").Style(s.Gap(theme.SpaceS)).Children(func() {
		ui.Button("This occurrence").Key("event-scope-occurrence").OnClick(func() { v.chooseScope(scopeOccurrence) })
		ui.Button("Entire series").Key("event-scope-series").OnClick(func() { v.chooseScope(scopeSeries) })
		ui.Button("Cancel").Key("event-scope-cancel").OnClick(v.CloseComposer)
	})
}

func (v *View) buildComposerFields(comp *composer) {
	ui.Field("Title", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep comp.subject in a *ui.Signal and pass it
		ui.TextInput(&comp.subject).Placeholder("Event title").Key("composer-title").AutoFocus()
	})
	switch {
	case comp.scope == scopeOccurrence:
		buildFieldNote("composer-occurrence-note", occurrenceScopeNote)
	case comp.scope == scopeSeries && comp.scheduleLocked:
		buildFieldNote("composer-series-locked-note", seriesScheduleLockedNote)
	case comp.scope == scopeSeries:
		buildFieldNote("composer-series-note", seriesScopeNote)
	}
	if comp.showSchedule() {
		v.buildScheduleFields(comp)
	}
	v.buildRepeatFields(comp)
	v.buildReminderField(comp)
	v.buildOnlineMeetingField(comp)
	v.buildAttendeeFields(comp)
}

// buildScheduleFields builds the date and time fields of the event.
func (v *View) buildScheduleFields(comp *composer) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if comp.scope != scopeSeries && v.supports(domainaccount.CalendarActionWriteAllDayEvents) {
		// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep comp.allDay in a *ui.Signal and pass it
		ui.Checkbox(&comp.allDay, "All day").Key("composer-all-day")
	}
	if comp.allDay {
		buildDateField("composer-first-day", "First day", &comp.start)
		buildDateField("composer-last-day", "Last day", &comp.end)
		return
	}
	buildDateTimeField("composer-start", "Starts", &comp.start)
	buildDateTimeField("composer-end", "Ends", &comp.end)
	zone := v.period.ZoneLabel()
	if comp.scope == scopeSeries {
		zone = comp.seriesZoneLabel
	}
	// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text("Times use "+zone+".").Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted))
}

// buildReminderField offers the reminder picker, or says the account cannot
// set reminders.
func (v *View) buildReminderField(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteEventReminders) {
		buildFieldNote("composer-reminder-note", remindersUnavailableNote)
		return
	}
	ui.Field("Reminder", func() {
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep comp.reminderChoice in a *ui.Signal and pass it
		ui.Select(&comp.reminderChoice, comp.reminderOptions()).Key("composer-reminder").Label("Reminder")
	})
}

// buildOnlineMeetingField offers the Online meeting box with the state of the
// organization's permission, or says the account cannot add meetings.
func (v *View) buildOnlineMeetingField(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteOnlineMeetings) {
		buildFieldNote("composer-meeting-note", meetingsUnavailableNote)
		return
	}
	// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep comp.meetingOn in a *ui.Signal and pass it
	ui.Checkbox(&comp.meetingOn, "Online meeting").Key("composer-online-meeting").
		Disabled(!comp.canToggleMeeting())
	switch comp.meetingSupport {
	case meetingSupportChecking:
		buildFieldNote("composer-meeting-note", meetingCheckingNote)
	case meetingSupportDenied:
		buildFieldNote("composer-meeting-note", meetingDeniedNote)
	case meetingSupportFailed:
		buildFieldNote("composer-meeting-note", meetingCheckFailedNote)
	case meetingSupportAllowed:
		buildFieldNote("composer-meeting-note", "Hosted on "+meetingProviderLabel(comp.meetingProvider)+".")
	}
}

func buildFieldNote(key, text string) {
	// TODO(mygo 1.0): .TextColor(theme.Of().TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(text).Key(key).Style(s.FontSize(theme.Caption()), s.TextColor(theme.Of().TextMuted), s.NoShrink(true))
}

// buildDateField edits one date, whose wall time an all-day event ignores.
func buildDateField(key, label string, value *time.Time) {
	ui.Field(label, func() {
		ui.DateInput(value).Key(key + "-date").Label(label)
	}).Key(key)

}

// buildDateTimeField edits one wall time with a date and a time input.
func buildDateTimeField(key, label string, value *time.Time) {
	ui.Field(label, func() {
		ui.Row().Key(key + "-inputs").Style(s.Gap(theme.SpaceS)).Children(func() {
			ui.DateInput(value).Key(key + "-date").Label(label + " date")
			ui.TimeInput(value).Key(key + "-time").Label(label + " time")
		})
	}).Key(key)

}

func (v *View) buildComposerButtons(comp *composer) {
	if comp.phase == phaseChooseScope {
		return
	}
	caps := v.capabilities()
	ui.Row().Key("composer-buttons").Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if comp.canDelete(caps) {
			ui.Button("Delete…").Key("composer-delete").OnClick(v.RequestDelete)
		}
		ui.Spacer()
		closeLabel := "Cancel"
		if comp.phase == phaseCreated || comp.phase == phaseRejected || comp.phase == phaseUpdated ||
			comp.phase == phaseDeleted || comp.phase == phaseLoadFailed {
			closeLabel = "Done"
		}
		ui.Button(closeLabel).Key("composer-close").Disabled(comp.writeInFlight()).OnClick(v.CloseComposer)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if label, ok := comp.submitLabel(); ok {
			ui.PrimaryButton(label).Key("composer-submit").
				Disabled(!comp.canSubmit(caps)).OnClick(v.SubmitComposer)
		}
	})
}
