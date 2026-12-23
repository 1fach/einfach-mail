package calendar

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// composerFallbackMaxHeight bounds the dialog before the window reports a size.
const composerFallbackMaxHeight = 680

// composerMaxHeight returns the tallest the dialog grows before its form
// scrolls: most of the window, so the title and buttons stay on screen at large
// text sizes and in short windows. Call it in a view.
func composerMaxHeight() func() float32 {
	size := ui.Current().Size()
	return func() float32 {
		if height := size.Get().Height; height > 0 {
			return height * 0.9
		}
		return composerFallbackMaxHeight
	}
}

// buildComposer builds the event dialog. It cannot be dismissed while a
// write is in flight, as its outcome must be shown.
func (v *View) buildComposer() {
	// Made before the dialog, so that a refused dismissal puts the dialog back
	// before it is taken away.
	ui.Watch(v.composerShown.Get, func(shown, _ *composer) {
		if shown == nil && v.composer != nil {
			v.CloseComposer()
		}
	})
	ui.DialogFor(v.composerShown, func(comp *composer, panel ui.Element) {
		panel.Key("event-composer")
		v.buildComposerBody(comp)
		v.buildDeleteAlert(comp)
		v.buildInviteAlert(comp)
	})
}

// followAlert records that an alert was closed without a choice.
func (v *View) followAlert(open *ui.Signal[bool], asking *bool) {
	ui.Watch(open.Get, func(open, _ bool) {
		if !open && *asking {
			v.commit(func() { *asking = false })
		}
	})
}

func (v *View) buildDeleteAlert(comp *composer) {
	open := comp.form().confirmDelete
	v.followAlert(open, &comp.confirmDelete)
	title := live(v, func() string {
		subject := comp.subject
		if subject == "" {
			subject = "this appointment"
		}
		return "Delete “" + subject + "”?"
	})
	ui.AlertDialog(open, title, live(v, comp.deleteMessage),
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Delete", Destructive: true, OnClick: v.ConfirmDelete})
}

// buildInviteAlert asks before a save sends email. Its button says what is
// sent, so it is made anew when that changes.
func (v *View) buildInviteAlert(comp *composer) {
	open := comp.form().confirmInvites
	v.followAlert(open, &comp.confirmInvites)
	send := components.Derive(&v.rev, func() string {
		_, send := comp.inviteWording()
		return send
	})
	ui.DynamicOn(send.Get, func(send string) {
		title := live(v, func() string {
			title, _ := comp.inviteWording()
			return title
		})
		ui.AlertDialog(open, title, inviteConfirmMessage,
			ui.AlertButton{Label: "Cancel"}, ui.AlertButton{Label: send, OnClick: v.ConfirmInvites})
	})
}

func (v *View) buildComposerBody(comp *composer) {
	maxHeight := composerMaxHeight()
	ui.Column().Key("composer-body").Style(s.Width(420), s.MaxHeight(maxHeight), s.Gap(theme.SpaceM)).Children(func() {
		ui.Text(live(v, func() string { return comp.title })).Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
		// The form scrolls, so the title and the buttons stay reachable at
		// large text sizes and in short windows.
		ui.ScrollView().Key("composer-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			v.buildComposerForm(comp)
		})
		v.buildComposerButtons(comp)
	})
}

// when derives a condition of the view's state, for ui.Show.
func (v *View) when(condition func() bool) *ui.Memo[bool] {
	return components.Derive(&v.rev, condition)
}

func (v *View) buildComposerForm(comp *composer) {
	p := theme.Of()
	ui.Column().Key("composer-form").Style(s.NoShrink(true), s.Gap(theme.SpaceM)).Children(func() {
		ui.Show(v.when(func() bool { return comp.phase == phaseChooseScope }), v.buildScopeChoice)
		ui.Show(v.when(func() bool { return comp.phase == phaseLoading }), func() {
			ui.Row().Key("composer-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
				ui.Spinner().Label("Checking event details…")
				ui.Text("Checking event details…")
			})
		})
		ui.Show(v.when(func() bool { return comp.pendingNote() != "" }), func() {
			ui.Text(live(v, comp.pendingNote)).Style(s.TextColor(p.TextMuted))
			ui.Text(live(v, func() string { return "Saved event: " + comp.creation.Draft().Subject() })).Style(s.FontWeight(s.Bold))
		})
		ui.Show(v.when(func() bool { return comp.showFields(v.capabilities()) }), func() { v.buildComposerFields(comp) })
		ui.Show(v.when(func() bool { return comp.phase == phaseInvalidDraft || comp.phase == phaseEditInvalid }), func() {
			ui.Text(live(v, func() string { return draftErrorText(comp.draftErr) })).Key("composer-validation").
				Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
		})
		ui.Show(v.when(func() bool { return comp.statusText() != "" }), func() {
			components.InfoBar(live(v, func() components.InfoBarSpec {
				return components.InfoBarSpec{
					ID: "composer-status", Tone: comp.statusTone(), Message: comp.statusText(),
					Alert: comp.statusTone() == theme.ToneError,
				}
			}))
		})
		ui.Show(v.when(comp.needsPermissionReview), func() { components.InfoBar(live(v, v.permissionNotice)) })
	})
}

// permissionNotice offers the write permission review, or says there is none.
func (v *View) permissionNotice() components.InfoBarSpec {
	spec := components.InfoBarSpec{ID: "composer-permission", Tone: theme.ToneInfo, Message: permissionUnavailableNote}
	if v.canReviewWritePermission() {
		spec.Message, spec.ActionLabel, spec.OnAction = permissionNote, permissionReview, v.ReviewWritePermission
	}
	return spec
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

// scopeNote says what a change to a repeating event affects, as the key and
// text of a note, both empty for none.
func (c *composer) scopeNote() (key, text string) {
	switch {
	case c.scope == scopeOccurrence:
		return "composer-occurrence-note", occurrenceScopeNote
	case c.scope == scopeSeries && c.scheduleLocked:
		return "composer-series-locked-note", seriesScheduleLockedNote
	case c.scope == scopeSeries:
		return "composer-series-note", seriesScopeNote
	}
	return "", ""
}

func (v *View) buildComposerFields(comp *composer) {
	form := comp.form()
	ui.Field("Title", func() {
		input := ui.TextInput(form.subject).Placeholder("Event title")
		input.Key("composer-title").AutoFocus()
		input.OnChange(store(v, form.subject, &comp.subject))
	})
	note := components.Derive(&v.rev, func() [2]string {
		key, text := comp.scopeNote()
		return [2]string{key, text}
	})
	ui.DynamicOn(note.Get, func(note [2]string) {
		if note[0] != "" {
			buildFieldNote(note[0], note[1])
		}
	})
	ui.Show(v.when(comp.showSchedule), func() { v.buildScheduleFields(comp) })
	v.buildRepeatFields(comp)
	v.buildReminderField(comp)
	v.buildOnlineMeetingField(comp)
	v.buildAttendeeFields(comp)
}

// buildScheduleFields builds the date and time fields of the event.
func (v *View) buildScheduleFields(comp *composer) {
	form := comp.form()
	ui.Show(v.when(func() bool {
		return comp.scope != scopeSeries && v.supports(domainaccount.CalendarActionWriteAllDayEvents)
	}), func() {
		ui.Checkbox(form.allDay, "All day").Key("composer-all-day").OnChange(store(v, form.allDay, &comp.allDay))
	})
	start, end := store(v, form.start, &comp.start), store(v, form.end, &comp.end)
	ui.Show(v.when(func() bool { return comp.allDay }), func() {
		buildDateField("composer-first-day", "First day", form.start, start)
		buildDateField("composer-last-day", "Last day", form.end, end)
	}, func() {
		buildDateTimeField("composer-start", "Starts", form.start, start)
		buildDateTimeField("composer-end", "Ends", form.end, end)
		zone := live(v, func() string {
			if comp.scope == scopeSeries {
				return "Times use " + comp.seriesZoneLabel + "."
			}
			return "Times use " + v.period.ZoneLabel() + "."
		})
		ui.Text(zone).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted))
	})
}

// buildReminderField offers the reminder picker, or says the account cannot
// set reminders.
func (v *View) buildReminderField(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteEventReminders) {
		buildFieldNote("composer-reminder-note", remindersUnavailableNote)
		return
	}
	form := comp.form()
	ui.Field("Reminder", func() {
		picker := ui.Select(form.reminder, live(v, comp.reminderOptions))
		picker.Key("composer-reminder").Label("Reminder")
		picker.OnChange(store(v, form.reminder, &comp.reminderChoice))
	})
}

// meetingNote says what the organization answered about online meetings, empty
// before there is anything to say.
func (c *composer) meetingNote() string {
	switch c.meetingSupport {
	case meetingSupportChecking:
		return meetingCheckingNote
	case meetingSupportDenied:
		return meetingDeniedNote
	case meetingSupportFailed:
		return meetingCheckFailedNote
	case meetingSupportAllowed:
		return "Hosted on " + meetingProviderLabel(c.meetingProvider) + "."
	}
	return ""
}

// buildOnlineMeetingField offers the Online meeting box with the state of the
// organization's permission, or says the account cannot add meetings.
func (v *View) buildOnlineMeetingField(comp *composer) {
	if !v.supports(domainaccount.CalendarActionWriteOnlineMeetings) {
		buildFieldNote("composer-meeting-note", meetingsUnavailableNote)
		return
	}
	form := comp.form()
	ui.Checkbox(form.meetingOn, "Online meeting").Key("composer-online-meeting").
		Disabled(v.when(func() bool { return !comp.canToggleMeeting() })).
		OnChange(store(v, form.meetingOn, &comp.meetingOn))
	ui.Show(v.when(func() bool { return comp.meetingNote() != "" }), func() {
		buildFieldNote("composer-meeting-note", live(v, comp.meetingNote))
	})
}

func buildFieldNote[V ui.StringValue](key string, text V) {
	ui.Text(text).Key(key).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted), s.NoShrink(true))
}

// buildDateField edits one date, whose wall time an all-day event ignores.
func buildDateField(key, label string, value *ui.Signal[time.Time], changed func()) {
	ui.Field(label, func() {
		date := ui.DateInput(value)
		date.Key(key + "-date").Label(label)
		date.OnChange(changed)
	}).Key(key)
}

// buildDateTimeField edits one wall time with a date and a time input.
func buildDateTimeField(key, label string, value *ui.Signal[time.Time], changed func()) {
	ui.Field(label, func() {
		ui.Row().Key(key + "-inputs").Style(s.Gap(theme.SpaceS)).Children(func() {
			date := ui.DateInput(value)
			date.Key(key + "-date").Label(label + " date")
			date.OnChange(changed)
			clock := ui.TimeInput(value)
			clock.Key(key + "-time").Label(label + " time")
			clock.OnChange(changed)
		})
	}).Key(key)
}

// closeLabel says whether closing gives up or is done with the dialog.
func (c *composer) closeLabel() string {
	switch c.phase {
	case phaseCreated, phaseRejected, phaseUpdated, phaseDeleted, phaseLoadFailed:
		return "Done"
	}
	return "Cancel"
}

func (v *View) buildComposerButtons(comp *composer) {
	ui.Show(v.when(func() bool { return comp.phase != phaseChooseScope }), func() {
		ui.Row().Key("composer-buttons").Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(func() {
			ui.Show(v.when(func() bool { return comp.canDelete(v.capabilities()) }), func() {
				ui.Button("Delete…").Key("composer-delete").OnClick(v.RequestDelete)
			})
			ui.Spacer()
			ui.Button(live(v, comp.closeLabel)).Key("composer-close").
				Disabled(v.when(comp.writeInFlight)).OnClick(v.CloseComposer)
			ui.Show(v.when(func() bool { _, ok := comp.submitLabel(); return ok }), func() {
				label := live(v, func() string { label, _ := comp.submitLabel(); return label })
				ui.PrimaryButton(label).Key("composer-submit").
					Disabled(v.when(func() bool { return !comp.canSubmit(v.capabilities()) })).OnClick(v.SubmitComposer)
			})
		})
	})
}
