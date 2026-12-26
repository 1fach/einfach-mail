package calendar

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// composerFallbackMaxHeight applies before the window reports a size.
const composerFallbackMaxHeight = 680

// composerMaxHeight keeps the title and buttons on screen at large text sizes
// and in short windows. Call it in a view.
func composerMaxHeight() func() float32 {
	size := ui.Current().Size()
	return func() float32 {
		if height := size.Get().Height; height > 0 {
			return height * 0.9
		}
		return composerFallbackMaxHeight
	}
}

// editorShown is the composer while its dialog shows. A delete asked from the
// details shows the question alone until it is answered.
func (c *composer) editorShown() *composer {
	if c == nil || c.questionOnly() {
		return nil
	}
	return c
}

// questionOnly reports that the event was opened to be deleted and the question
// is open, which stands alone over the window.
func (c *composer) questionOnly() bool { return c.confirmOnLoad && c.confirmDelete }

// submitFromDialog sends the draft, and when it is refused focuses the control
// of the row that says why, which brings the row into view.
func (v *View) submitFromDialog() {
	v.SubmitComposer()
	if c := v.composer; c != nil {
		if row := c.invalidRow(); row != rowNone {
			v.rowFocus.Focus(row)
		}
	}
}

// composerBackdropPadding is the room the scrim leaves around the editor in the
// Calendar content.
const composerBackdropPadding float32 = 24

// buildComposerPanel shows the event editor as a floating panel in the
// Calendar content, over a scrim that dims only the Calendar. The navigation
// rail, the title bar and the sidebar stay clickable, so a person leaves for
// another destination with the event kept. A press on the scrim is absorbed:
// it neither reaches the Calendar nor discards the event. Escape closes the
// editor while the focus is in it, and never while a write is in flight. Call
// it inside the Calendar content.
func (v *View) buildComposerPanel(mode func() components.NavigationMode) {
	ui.DynamicOn(v.composerShown.Get, func(comp *composer) {
		if comp == nil {
			return
		}
		var panel ui.Element
		ui.Box().Key("event-composer-backdrop").
			// The pointer handler makes the scrim a pressable node, which has no
			// name, so it is left out of what assistive technology reads.
			Role(ui.RoleNone).
			Style(
				s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center),
				s.Padding(composerBackdropPadding), s.Background(theme.Of().Overlay),
			).
			// A handler makes the scrim take the press. It keeps the focus in the
			// editor, so Escape still closes it after a press on the scrim.
			OnPointer(keepFocusOnPress(&panel)).
			Children(func() {
				panel = v.buildComposerFrame(comp, mode)
			})
	})
}

// buildComposerFrame is the panel itself. It takes the focus as it opens, so
// Escape works in every phase, and a field inside takes it in the phases that
// have one.
func (v *View) buildComposerFrame(comp *composer, mode func() components.NavigationMode) ui.Element {
	p := theme.Of()
	panel := ui.Column().Key("event-composer").
		Role(ui.RoleDialog).
		Label(live(v, func() string { return v.composerLabel(comp) })).
		Style(
			s.Background(p.Content), s.BorderWidth(1), s.BorderColor(p.HairlineStrong), s.Radius(theme.RadiusM),
			s.Shadow(
				s.BoxShadow{Y: 12, Blur: 32, Color: p.ShadowKey},
				s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
			),
			s.MaxHeight(s.Percent(100)),
		).
		TabStop(false).
		AutoFocus().
		// An element takes the pointer only with a handler. The panel takes the
		// focus from a press itself, so this one only keeps the press from
		// reaching the scrim.
		OnHover(func(bool) {}).
		OnShortcut(0, ui.KeyEscape, v.CloseComposer)
	styleDialogPanel(panel)
	panel.Children(func() { v.buildComposerBody(comp, mode) })
	return panel
}

// keepFocusOnPress takes a press that no control of the editor wanted and puts
// the focus on the panel, as a press on bare ground would otherwise leave it
// nowhere. It is a func of the element's address, as the panel is made after the
// scrim that holds it.
func keepFocusOnPress(panel *ui.Element) func(ui.PointerEvent) {
	return func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			panel.Focus()
		}
	}
}

// composerLabel names the panel by what it shows.
func (v *View) composerLabel(comp *composer) string {
	if comp.phase == phaseChooseScope {
		return comp.scopeDialogTitle()
	}
	return comp.title
}

func (v *View) buildQuestions() {
	v.buildDeleteQuestion()
	v.buildInviteQuestion()
}

// followQuestion records that a question was closed without a choice, with
// cancelled. The confirm button leaves it to its own commit, which clears the
// flag before the signal follows.
func (v *View) followQuestion(open *ui.Signal[bool], asking func(*composer) *bool, cancelled func(*composer)) {
	ui.Watch(open.Get, func(open, _ bool) {
		if open {
			return
		}
		v.commit(func() {
			if c := v.composer; c != nil && *asking(c) {
				*asking(c) = false
				cancelled(c)
			}
		})
	})
}

func (v *View) buildDeleteQuestion() {
	window := ui.Current()
	v.followQuestion(v.confirmDelete, func(c *composer) *bool { return &c.confirmDelete }, func(c *composer) {
		// Nothing was edited in a dialog opened only to delete, so it goes.
		if c.confirmOnLoad && !c.writeInFlight() {
			v.composer = nil
			// After the question's dialogs have gone, which take the focus with them.
			window.Post(func() { v.deleteButton.Focus() })
		}
	})
	v.buildConfirm(v.confirmDelete, func() confirmSpec {
		comp := v.composer
		subject := comp.subject
		if subject == "" {
			subject = "this appointment"
		}
		return confirmSpec{title: "Delete “" + subject + "”?", message: comp.deleteMessage(), confirm: "Delete", destructive: true, onConfirm: v.ConfirmDelete}
	})
}

// buildInviteQuestion's button says what is sent, as the question is made anew
// each time it opens.
func (v *View) buildInviteQuestion() {
	v.followQuestion(v.confirmInvites, func(c *composer) *bool { return &c.confirmInvites }, func(*composer) {})
	v.buildConfirm(v.confirmInvites, func() confirmSpec {
		title, send := v.composer.inviteWording()
		return confirmSpec{title: title, message: inviteConfirmMessage, confirm: send, onConfirm: v.ConfirmInvites}
	})
}

// confirmSpec is what a question before a write says and does. A destructive
// one has a red confirm button and starts on Cancel.
type confirmSpec struct {
	title, message string
	confirm        string
	destructive    bool
	onConfirm      func()
}

// buildConfirm is the last question before a write is sent: a plain Cancel and
// a confirm button, soft red when it removes something. Escape and a press
// outside cancel. The focus starts on the first button, Cancel, for a removal,
// and on the confirm button for a send, as Enter then does what the question
// says. It is made anew each time it opens, so its words are those of the draft
// as it opens.
func (v *View) buildConfirm(open *ui.Signal[bool], spec func() confirmSpec) {
	ui.Dialog(open, func(panel ui.Element) {
		q := spec()
		components.ConfirmPanel(panel).Role(ui.RoleAlertDialog).Label(q.title).Key("event-confirm")
		components.DialogHeading(q.title)
		components.DialogBody(q.message).Style(s.TextColor(theme.Of().TextMuted))
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("event-confirm-cancel").OnClick(func() { open.Set(false) })
			var ok ui.Element
			if q.destructive {
				ok = components.DialogDangerButton(q.confirm)
			} else {
				ok = components.DialogPrimaryButton(q.confirm).AutoFocus()
			}
			ok.Key("event-confirm-ok").OnClick(q.onConfirm)
		})
	})
}

func (v *View) buildComposerBody(comp *composer, mode func() components.NavigationMode) {
	editWidth, askWidth := contentWidth(composerWidth, mode), contentWidth(choiceWidth, mode)
	asking := v.when(func() bool { return comp.phase == phaseChooseScope })
	width := func() float32 {
		if asking.Get() {
			return askWidth()
		}
		return editWidth()
	}
	ui.Column().Key("composer-body").Style(s.Width(width), s.Shrink(1), s.MinHeight(0)).Children(func() {
		v.buildComposerHeader(comp)
		v.buildScopeNote(comp)
		follow := &endFollow{scroll: ui.NewScrollState()}
		follow.yieldTo(ui.ScrollView().Key("composer-scroll").TrackScroll(follow.scroll)).
			Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			v.buildComposerForm(comp, follow)
		})
		v.buildComposerButtons(comp)
	})
}

// scopeDialogTitle heads the question of which part of a repeating event, and
// scopeQuestion asks it, for an edit and for a delete.
func (c *composer) scopeDialogTitle() string {
	if c.confirmOnLoad {
		return "Delete repeating event"
	}
	return "Edit repeating event"
}

func (c *composer) scopeQuestion() string {
	if c.confirmOnLoad {
		return "Which part do you want to delete?"
	}
	return "What do you want to change?"
}

func (v *View) buildComposerHeader(comp *composer) {
	title := live(v, func() string {
		if comp.phase == phaseChooseScope {
			return comp.scopeDialogTitle()
		}
		return comp.title
	})
	v.buildDialogHeader("composer-header", title, v.when(func() bool { return comp.phase == phaseChooseScope }))
}

// buildDialogHeader is the title strip of a dialog. It has no rule under it
// while bare holds, as a dialog that only asks a question has no rows.
func (v *View) buildDialogHeader(key string, title func() string, bare *ui.Memo[bool]) {
	ui.Row().Key(key).Style(
		s.NoShrink(true), s.Padding(theme.SpaceL, composerPadX), s.BorderColor(theme.Of().Divider),
		s.Dynamic(func() s.Attr {
			if bare.Get() {
				return s.Padding(theme.SpaceXL, composerPadX, 0)
			}
			return s.BorderWidth(0, 0, 1, 0)
		}),
	).Children(func() {
		components.DialogHeading(title)
	})
}

// buildScopeNote is the strip under the header that says what an edit of a
// repeating event changes.
func (v *View) buildScopeNote(comp *composer) {
	p := theme.Of()
	note := components.Derive(&v.rev, func() [2]string {
		key, text := comp.scopeNote()
		return [2]string{key, text}
	})
	ui.DynamicOn(note.Get, func(note [2]string) {
		if note[0] == "" {
			return
		}
		ui.Row().Key(note[0]+"-strip").Role(ui.RoleStatus).Style(
			s.NoShrink(true), s.Gap(theme.SpaceM), s.Padding(10, composerPadX), s.Background(p.InfoSoft),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider),
		).Children(func() {
			ui.Icon(icons.Info).Style(s.FontSize(theme.Length(theme.IconS)), s.NoShrink(true), s.TextColor(p.Info.Base))
			ui.Text(note[1]).Key(note[0]).Style(s.FontSize(theme.Label), s.TextColor(p.Text), s.MinWidth(0), s.Shrink(1))
		})
	})
}

func (v *View) when(condition func() bool) *ui.Memo[bool] {
	return components.Derive(&v.rev, condition)
}

// buildPendingNote says what is unknown about a create and names the draft
// that is kept, as a card of its own.
func (v *View) buildPendingNote(comp *composer) {
	p := theme.Of()
	ui.Row().Style(s.Gap(theme.SpaceM), s.Align(s.Start)).Children(func() {
		ui.Icon(live(v, func() *ui.SVG {
			if comp.phase == phaseCreating || comp.phase == phaseDiscarding {
				return icons.Info
			}
			return icons.Warning
		})).Style(s.FontSize(theme.Length(theme.IconS)), s.NoShrink(true), s.TextColor(p.Warning.Base))
		ui.Text(live(v, comp.pendingSentence)).Style(s.FontSize(theme.Body), s.Grow(1), s.Basis(0), s.MinWidth(0))
	})
	ui.Column().Key("composer-pending-draft").Style(
		s.Gap(theme.SpaceXXS), s.Padding(theme.SpaceM, theme.SpaceL), s.Radius(theme.RadiusS), s.Background(p.Muted),
		s.BorderWidth(1), s.BorderColor(p.Divider),
	).Children(func() {
		ui.Text("Saved event").Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
		ui.Text(live(v, func() string { return comp.creation.Draft().Subject() })).Style(s.FontWeight(s.Medium))
		ui.Text(live(v, func() string { return v.timeRange(comp.creation.Draft().Time()) })).Style(s.FontSize(theme.Label), s.TextColor(p.TextMuted))
	})
}

// composerNotice puts a block that is not a row inside the form's margins.
// questionNotice is the text and buttons of a question the dialog asks, under a
// header that has no rule.
func questionNotice(key string, content func()) {
	ui.Column().Key(key).Style(s.NoShrink(true), s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, composerPadX, theme.SpaceXL)).Children(content)
}

func composerNotice(key string, content func()) {
	ui.Column().Key(key).Style(s.NoShrink(true), s.Gap(theme.SpaceM), s.Padding(theme.SpaceL, composerPadX)).Children(content)
}

// buildComposerForm fills the dialog's scroll container, which follow scrolls.
func (v *View) buildComposerForm(comp *composer, follow *endFollow) {
	p := theme.Of()
	ui.Column().Key("composer-form").Style(s.NoShrink(true)).Children(func() {
		ui.Show(v.when(func() bool { return comp.phase == phaseChooseScope }), func() { questionNotice("composer-scope", func() { v.buildScopeChoice(comp) }) })
		ui.Show(v.when(func() bool { return comp.phase == phaseLoading }), func() {
			composerNotice("composer-loading-notice", func() {
				ui.Row().Key("composer-loading").Style(s.Gap(theme.SpaceS)).Role(ui.RoleStatus).Children(func() {
					ui.Spinner().Label("Checking event details…")
					ui.Text("Checking event details…")
				})
			})
		})
		ui.Show(v.when(func() bool { return comp.pendingSentence() != "" }), func() {
			composerNotice("composer-pending", func() { v.buildPendingNote(comp) })
		})
		ui.Show(v.when(func() bool { return comp.showFields(v.capabilities()) }), func() { v.buildComposerFields(comp) })
		ui.Show(v.when(comp.generalError), func() {
			composerNotice("composer-validation-notice", func() {
				ui.Text(live(v, func() string { return draftErrorText(comp.draftErr) })).Key("composer-validation").
					Style(s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
			})
		})
		ui.Show(v.when(comp.statusStrip), func() {
			strip := components.InfoBar(live(v, func() components.InfoBarSpec {
				return components.InfoBarSpec{
					ID: "composer-status", Tone: comp.statusTone(), Message: comp.statusText(),
					Alert: comp.statusTone() == theme.ToneError, Flush: true,
				}
			}))
			// The strip is the outcome of a write and ends the form, so a short
			// window scrolls to it once for each outcome. A strip that shows
			// again with the same words is a new outcome, as the form was
			// rebuilt for it.
			status, size, shown := live(v, comp.statusText), strip.Size(), ""
			ui.Effect(func() {
				text := status()
				follow.step(text != shown, size.Get().Height > 0)
				shown = text
			})
		})
		ui.Show(v.when(comp.needsPermissionReview), func() { components.InfoBar(live(v, v.permissionNotice)) })
	})
}

func (v *View) permissionNotice() components.InfoBarSpec {
	spec := components.InfoBarSpec{ID: "composer-permission", Tone: theme.ToneInfo, Message: permissionUnavailableNote, Flush: true}
	if v.canReviewWritePermission() {
		spec.Message, spec.ActionLabel, spec.OnAction = permissionNote, permissionReview, v.ReviewWritePermission
	}
	return spec
}

func (v *View) buildScopeChoice(comp *composer) {
	components.DialogBody(func() string { return "This is a repeating event. " + comp.scopeQuestion() }).Style(s.TextColor(theme.Of().TextMuted))
	ui.Row().Key("event-scope").Style(s.Wrap(true), s.Gap(theme.SpaceS), s.Justify(s.End), s.PaddingTop(theme.SpaceS)).Children(func() {
		buildScopeButtons("event-scope", v.CloseComposer, v.chooseScope)
	})
}

// buildScopeButtons asks which part of a repeating event. The answer that
// covers the most comes last.
func buildScopeButtons(key string, cancel func(), choose func(composerScope)) {
	components.DialogCancelButton("Cancel").Key(key + "-cancel").OnClick(cancel)
	components.DialogCancelButton("This occurrence").Key(key + "-occurrence").OnClick(func() { choose(scopeOccurrence) })
	components.DialogCancelButton("Entire series").Key(key + "-series").OnClick(func() { choose(scopeSeries) })
}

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
	v.composerRow(comp, rowTitle, "composer-title-row", "Title", func() {
		input := ui.TextInputBase(form.subject).Placeholder("Event title")
		input.Style(s.Grow(1), s.MinWidth(0), s.MinHeight(theme.Length(composerRowHeight)), s.FontSize(theme.Body), s.TextColor(theme.Of().Text))
		v.rowFocus.Target(rowTitle).Bind(input.Key("composer-title").Label("Title").AutoFocus())
		input.OnChange(store(v, form.subject, &comp.subject))
	})
	ui.Show(v.when(comp.showSchedule), func() { v.buildScheduleFields(comp) })
	v.buildRepeatFields(comp)
	v.buildReminderField(comp)
	v.buildOnlineMeetingField(comp)
	v.buildAttendeeFields(comp)
}

func (v *View) buildScheduleFields(comp *composer) {
	form := comp.form()
	ui.Show(v.when(func() bool {
		return comp.scope != scopeSeries && v.supports(domainaccount.CalendarActionWriteAllDayEvents)
	}), func() {
		v.composerRow(comp, rowNone, "composer-all-day-row", "All day", func() {
			valueLine("composer-all-day-line", func() {
				components.Switch(form.allDay).Key("composer-all-day").Label("All day").OnChange(store(v, form.allDay, &comp.allDay))
			})
		})
	})
	start, end := store(v, form.start, &comp.start), store(v, form.end, &comp.end)
	ui.Show(v.when(func() bool { return comp.allDay }), func() {
		v.composerRow(comp, rowStarts, "composer-first-day-row", "First day", func() {
			valueLine("composer-first-day-line", func() { quietDate("composer-first-day", "First day", form.start, start) })
		})
		v.composerRow(comp, rowEnds, "composer-last-day-row", "Last day", func() {
			valueLine("composer-last-day-line", func() { v.rowFocus.Target(rowEnds).Bind(quietDate("composer-last-day", "Last day", form.end, end)) })
		})
	}, func() {
		v.composerRow(comp, rowStarts, "composer-start-row", "Starts", func() {
			valueLine("composer-start-line", func() {
				quietDate("composer-start-date", "Starts date", form.start, start)
				quietTime("composer-start-time", "Starts time", form.start, start)
			})
		})
		v.composerRow(comp, rowEnds, "composer-end-row", "Ends", func() {
			valueLine("composer-end-line", func() {
				quietDate("composer-end-date", "Ends date", form.end, end)
				v.rowFocus.Target(rowEnds).Bind(quietTime("composer-end-time", "Ends time", form.end, end))
				zone := live(v, func() string {
					if comp.scope == scopeSeries {
						return comp.seriesZoneLabel
					}
					return v.period.ZoneLabel()
				})
				ui.Text(zone).Key("composer-zone").Tooltip("Time zone of the times").
					Style(s.FontSize(theme.Label), s.TextColor(theme.Of().TextSubtle))
			})
		})
	})
}

func (v *View) buildReminderField(comp *composer) {
	v.composerRow(comp, rowReminder, "composer-reminder-row", "Reminder", func() {
		if !v.supports(domainaccount.CalendarActionWriteEventReminders) {
			buildFieldNote("composer-reminder-note", remindersUnavailableNote)
			return
		}
		form := comp.form()
		valueLine("composer-reminder-line", func() {
			v.rowFocus.Target(rowReminder).Bind(quietSelect("composer-reminder", "Reminder", form.reminder, comp.reminderOptions, store(v, form.reminder, &comp.reminderChoice)))
		})
	})
}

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

func (v *View) buildOnlineMeetingField(comp *composer) {
	v.composerRow(comp, rowMeeting, "composer-meeting-row", "Online meeting", func() {
		if !v.supports(domainaccount.CalendarActionWriteOnlineMeetings) {
			buildFieldNote("composer-meeting-note", meetingsUnavailableNote)
			return
		}
		form := comp.form()
		valueLine("composer-meeting-line", func() {
			v.rowFocus.Target(rowMeeting).Bind(components.Switch(form.meetingOn).Key("composer-online-meeting").Label("Online meeting")).
				Disabled(v.when(func() bool { return !comp.canToggleMeeting() })).
				OnChange(store(v, form.meetingOn, &comp.meetingOn))
			ui.Show(v.when(func() bool { return comp.meetingNote() != "" }), func() {
				buildFieldNote("composer-meeting-note", live(v, comp.meetingNote))
			})
		})
	})
}

func buildFieldNote[V ui.StringValue](key string, text V) {
	ui.Text(text).Key(key).Style(s.FontSize(theme.Label), s.TextColor(theme.Of().TextMuted), s.MinWidth(0), s.Shrink(1))
}

func (c *composer) closeLabel() string {
	switch c.phase {
	case phaseCreated, phaseRejected, phaseUpdated, phaseDeleted, phaseLoadFailed:
		return "Done"
	}
	return "Cancel"
}

func (v *View) buildComposerButtons(comp *composer) {
	p := theme.Of()
	ui.Show(v.when(func() bool { return comp.phase != phaseChooseScope }), func() {
		ui.Row().Key("composer-buttons").Style(
			s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, composerPadX),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Divider),
		).Children(func() {
			ui.Show(v.when(func() bool { return comp.canDelete(v.capabilities()) }), func() {
				ui.ButtonBase().Key("composer-delete").Label("Delete…").
					Style(append(components.QuietField(), s.TextColor(p.Danger.Base), s.FontWeight(s.Medium), s.NoShrink(true))...).
					OnClick(v.RequestDelete).Children(func() { ui.Text("Delete…") })
			})
			ui.Show(v.when(func() bool { return comp.attendees.emailsPeople() }), func() {
				ui.Text(attendeeEmailNote).Key("composer-attendee-email-note").Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.MinWidth(0), s.Shrink(1))
			})
			ui.Spacer()
			ui.Button(live(v, comp.closeLabel)).Key("composer-close").Style(components.CommandButton(false)...).
				Disabled(v.when(comp.writeInFlight)).OnClick(v.CloseComposer)
			ui.Show(v.when(func() bool { _, ok := comp.submitLabel(); return ok }), func() {
				label := live(v, func() string { label, _ := comp.submitLabel(); return label })
				ui.PrimaryButton(label).Key("composer-submit").Style(components.CommandButton(true)...).
					Disabled(v.when(func() bool { return !comp.canSubmit(v.capabilities()) })).OnClick(v.submitFromDialog)
			})
		})
	})
}
