package calendar

import (
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// composerMaxHeight is the tallest the dialog grows before its form scrolls:
// most of the window, so the title and buttons stay on screen at large text
// sizes and in short windows.
func composerMaxHeight(c *ui.Context) float32 {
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
func (v *View) buildComposer(c *ui.Context) {
	comp := v.composer
	if comp == nil {
		return
	}
	modal := ui.Modal(c.Key("event-composer"), &comp.open, func() {
		v.buildComposerBody(c, comp)
	})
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
	switch ui.AlertDialogWith(c, &comp.confirmDelete, "Delete “"+subject+"”?",
		comp.deleteMessage(),
		ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: "Delete", Destructive: true}) {
	case 1:
		v.ConfirmDelete()
	}
	title, send := comp.inviteWording()
	switch ui.AlertDialogWith(c.Key("composer-confirm-invites"), &comp.confirmInvites, title,
		inviteConfirmMessage, ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: send}) {
	case 1:
		v.ConfirmInvites()
	}
}

func (v *View) buildComposerBody(c *ui.Context, comp *composer) {
	p := theme.Of(c)
	caps := v.capabilities()
	ui.Column(c.Key("composer-body")).Width(420).MaxHeight(composerMaxHeight(c)).Gap(theme.SpaceM).Children(func() {
		ui.Text(c, comp.title).FontSize(theme.Subtitle(c)).Bold().Role(ui.RoleHeading).Level(2)
		// The form scrolls, so the title and the buttons stay reachable at
		// large text sizes and in short windows.
		ui.Scroll(c.Key("composer-scroll")).Grow(1).MinHeight(0).Children(func() {
			v.buildComposerForm(c, comp, p, caps)
		})
		v.buildComposerButtons(c, comp)
	})
}

func (v *View) buildComposerForm(c *ui.Context, comp *composer, p theme.Palette, caps domainaccount.CalendarCapabilities) {
	ui.Column(c.Key("composer-form")).Shrink(0).Gap(theme.SpaceM).Children(func() {
		if comp.phase == phaseChooseScope {
			v.buildScopeChoice(c)
		}
		if comp.phase == phaseLoading {
			ui.Row(c.Key("composer-loading")).Gap(theme.SpaceS).Role(ui.RoleStatus).Children(func() {
				ui.Spinner(c).Label("Checking event details…")
				ui.Text(c, "Checking event details…")
			})
		}
		if note := comp.pendingNote(); note != "" {
			ui.Text(c, note).TextColor(p.TextMuted)
			ui.Text(c, "Saved event: "+comp.creation.Draft().Subject()).Bold()
		}
		if comp.showFields(caps) {
			v.buildComposerFields(c, comp)
		}
		if comp.phase == phaseInvalidDraft || comp.phase == phaseEditInvalid {
			ui.Text(c.Key("composer-validation"), draftErrorText(comp.draftErr)).
				TextColor(p.Danger.Base).Role(ui.RoleAlert)
		}
		if status := comp.statusText(); status != "" {
			components.InfoBar(c, components.InfoBarSpec{
				ID: "composer-status", Tone: comp.statusTone(), Message: status,
				Alert: comp.statusTone() == theme.ToneError,
			})
		}
		if comp.needsPermissionReview() {
			spec := components.InfoBarSpec{ID: "composer-permission", Tone: theme.ToneInfo, Message: permissionUnavailableNote}
			if v.canReviewWritePermission() {
				spec.Message, spec.ActionLabel, spec.OnAction = permissionNote, permissionReview, v.ReviewWritePermission
			}
			components.InfoBar(c, spec)
		}
	})
}

// buildScopeChoice asks whether to change one occurrence of a repeating event
// or the whole series.
func (v *View) buildScopeChoice(c *ui.Context) {
	ui.Text(c, "This is a repeating event. What do you want to change?")
	ui.Row(c.Key("event-scope")).Gap(theme.SpaceS).Children(func() {
		ui.Button(c.Key("event-scope-occurrence"), "This occurrence").OnClick(func() { v.chooseScope(scopeOccurrence) })
		ui.Button(c.Key("event-scope-series"), "Entire series").OnClick(func() { v.chooseScope(scopeSeries) })
		ui.Button(c.Key("event-scope-cancel"), "Cancel").OnClick(v.CloseComposer)
	})
}

func (v *View) buildComposerFields(c *ui.Context, comp *composer) {
	ui.Field(c, "Title", func() {
		ui.TextInput(c.Key("composer-title"), &comp.subject).Placeholder("Event title").AutoFocus()
	})
	switch {
	case comp.scope == scopeOccurrence:
		buildFieldNote(c, "composer-occurrence-note", occurrenceScopeNote)
	case comp.scope == scopeSeries && comp.scheduleLocked:
		buildFieldNote(c, "composer-series-locked-note", seriesScheduleLockedNote)
	case comp.scope == scopeSeries:
		buildFieldNote(c, "composer-series-note", seriesScopeNote)
	}
	if comp.showSchedule() {
		v.buildScheduleFields(c, comp)
	}
	v.buildRepeatFields(c, comp)
	v.buildReminderField(c, comp)
	v.buildOnlineMeetingField(c, comp)
	v.buildAttendeeFields(c, comp)
}

// buildScheduleFields builds the date and time fields of the event.
func (v *View) buildScheduleFields(c *ui.Context, comp *composer) {
	if comp.scope != scopeSeries && v.supports(domainaccount.CalendarActionWriteAllDayEvents) {
		ui.Checkbox(c.Key("composer-all-day"), &comp.allDay, "All day")
	}
	if comp.allDay {
		buildDateField(c, "composer-first-day", "First day", &comp.start)
		buildDateField(c, "composer-last-day", "Last day", &comp.end)
		return
	}
	buildDateTimeField(c, "composer-start", "Starts", &comp.start)
	buildDateTimeField(c, "composer-end", "Ends", &comp.end)
	zone := v.period.ZoneLabel()
	if comp.scope == scopeSeries {
		zone = comp.seriesZoneLabel
	}
	ui.Text(c, "Times use "+zone+".").FontSize(theme.Caption(c)).TextColor(theme.Of(c).TextMuted)
}

// buildReminderField offers the reminder picker, or says the account cannot
// set reminders.
func (v *View) buildReminderField(c *ui.Context, comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteEventReminders) {
		buildFieldNote(c, "composer-reminder-note", remindersUnavailableNote)
		return
	}
	ui.Field(c, "Reminder", func() {
		ui.Select(c.Key("composer-reminder"), &comp.reminderChoice, comp.reminderOptions()).Label("Reminder")
	})
}

// buildOnlineMeetingField offers the Online meeting box with the state of the
// organization's permission, or says the account cannot add meetings.
func (v *View) buildOnlineMeetingField(c *ui.Context, comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteOnlineMeetings) {
		buildFieldNote(c, "composer-meeting-note", meetingsUnavailableNote)
		return
	}
	ui.Checkbox(c.Key("composer-online-meeting"), &comp.meetingOn, "Online meeting").
		Disabled(!comp.canToggleMeeting())
	switch comp.meetingSupport {
	case meetingSupportChecking:
		buildFieldNote(c, "composer-meeting-note", meetingCheckingNote)
	case meetingSupportDenied:
		buildFieldNote(c, "composer-meeting-note", meetingDeniedNote)
	case meetingSupportFailed:
		buildFieldNote(c, "composer-meeting-note", meetingCheckFailedNote)
	case meetingSupportAllowed:
		buildFieldNote(c, "composer-meeting-note", "Hosted on "+meetingProviderLabel(comp.meetingProvider)+".")
	}
}

func buildFieldNote(c *ui.Context, key, text string) {
	ui.Text(c.Key(key), text).FontSize(theme.Caption(c)).TextColor(theme.Of(c).TextMuted).Shrink(0)
}

// buildDateField edits one date, whose wall time an all-day event ignores.
func buildDateField(c *ui.Context, key, label string, value *time.Time) {
	ui.Field(c.Key(key), label, func() {
		ui.DateInput(c.Key(key+"-date"), value).Label(label)
	})
}

// buildDateTimeField edits one wall time with a date and a time input.
func buildDateTimeField(c *ui.Context, key, label string, value *time.Time) {
	ui.Field(c.Key(key), label, func() {
		ui.Row(c.Key(key + "-inputs")).Gap(theme.SpaceS).Children(func() {
			ui.DateInput(c.Key(key+"-date"), value).Label(label + " date")
			ui.TimeInput(c.Key(key+"-time"), value).Label(label + " time")
		})
	})
}

func (v *View) buildComposerButtons(c *ui.Context, comp *composer) {
	if comp.phase == phaseChooseScope {
		return
	}
	caps := v.capabilities()
	ui.Row(c.Key("composer-buttons")).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
		if comp.canDelete(caps) {
			ui.Button(c.Key("composer-delete"), "Delete…").OnClick(v.RequestDelete)
		}
		ui.Spacer(c)
		closeLabel := "Cancel"
		if comp.phase == phaseCreated || comp.phase == phaseRejected || comp.phase == phaseUpdated ||
			comp.phase == phaseDeleted || comp.phase == phaseLoadFailed {
			closeLabel = "Done"
		}
		ui.Button(c.Key("composer-close"), closeLabel).Disabled(comp.writeInFlight()).OnClick(v.CloseComposer)
		if label, ok := comp.submitLabel(); ok {
			ui.PrimaryButton(c.Key("composer-submit"), label).
				Disabled(!comp.canSubmit(caps)).OnClick(v.SubmitComposer)
		}
	})
}
