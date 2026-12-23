package calendar

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// detailsWidth is the width of the selected event's panel.
	detailsWidth float32 = 296
	// agendaTimeWidth is the width of the time column of an agenda row.
	agendaTimeWidth float32 = 120
)

// buildAgenda builds the period as one listbox of day-grouped events, moved
// through with Up, Down, Home and End; Enter opens the selected event.
func (v *View) buildAgenda(agenda periodAgenda) {
	p := theme.Of()
	selected := v.selectedIndex(agenda)
	ui.ScrollView().Key("calendar-agenda").Style(s.Grow(1), s.Basis(0)).Children(func() {
		components.ListBox(components.ListBoxSpec{
			ID:         "agenda-events",
			Label:      "Events this " + v.period.Kind().noun(),
			OnNavigate: v.navigateEvents,
		}, func() {
			for _, day := range agenda.days {
				events := agenda.dayEvents(day)
				if len(events) == 0 && v.period.Kind() == PeriodMonth {
					continue
				}
				components.GroupHeader("agenda-day-"+dateKey(day.date), dayHeaderLabel(day.date, day.isToday))
				if len(events) == 0 {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("No events").Key("agenda-empty-"+dateKey(day.date)).
						Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.Padding(theme.SpaceS, theme.SpaceL))
				}
				for offset, event := range events {
					index := day.start + offset
					v.buildAgendaOption(event, components.ListOptionSpec{
						Index:    index,
						Count:    len(agenda.events),
						Selected: index == selected,
						TabStop:  index == selected || (selected == components.NoSelection && index == 0),
					})
				}
			}
			if len(agenda.events) == 0 {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(v.emptyPeriodMessage()).Key("agenda-empty-period").Style(s.TextColor(p.TextMuted), s.Padding(theme.SpaceL))
			}
		})
	})
}

// buildAgendaOption builds one event option at the place in the list that
// place gives.
func (v *View) buildAgendaOption(event displayEvent, place components.ListOptionSpec) {
	p := theme.Of()
	key := event.key
	place.ID = "agenda-" + eventKey(key)
	place.Label = eventAccessibleLabel(event)
	place.Focus = v.eventFocus.Handle(key)
	place.OnActivate = func() { v.activateEvent(key) }
	row := components.ListOption(place, func() {
		v.buildCalendarDot(event, false, p)
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(event.timeLabel).Style(s.Width(theme.Scaled(agendaTimeWidth)), s.NoShrink(true), s.TextColor(p.TextMuted), s.SingleLine(true))
		ui.Column().Style(s.Grow(1)).Children(func() {
			ui.Text(eventSubject(event.event)).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			if location, ok := event.event.Location().Get(); ok && location != "" {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(location).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true))
			}
		})
	})
	v.eventMenu(row, event)
}

func (v *View) emptyPeriodMessage() string {
	noun := v.period.Kind().noun()
	switch v.status {
	case statusIdle:
		return "Sync this calendar to load events for this " + noun + "."
	case statusLoadingCache, statusSyncing:
		return "Loading events for this " + noun + "…"
	case statusFailed:
		return "No cached events are available for this " + noun + "."
	default:
		return "No events this " + noun + "."
	}
}

// selectedIndex returns the selected event's flat index, or NoSelection.
func (v *View) selectedIndex(agenda periodAgenda) int {
	if key, ok := v.selected.Get(); ok {
		return agenda.positionOf(key)
	}
	return components.NoSelection
}

func (v *View) isSelected(key agendaKey) bool {
	selected, ok := v.selected.Get()
	return ok && selected == key
}

// activateEvent selects an event, or opens it when it is already selected.
func (v *View) activateEvent(key agendaKey) {
	if v.isSelected(key) {
		v.openSelectedEvent()
		return
	}
	v.selectEvent(key)
}

// buildEventDetails shows the selected event: its title, local time range,
// location and zone, with the actions the account supports. Every value is
// shown as plain text.
func (v *View) buildEventDetails(agenda periodAgenda) {
	selected, ok := v.selectedEvent(agenda)
	if !ok {
		return
	}
	p := theme.Of()
	event := selected.event
	// A card with a hairline on its left. The facts scroll and the actions are
	// pinned under them, so Accept, Edit and Delete stay reachable at large
	// text sizes and in short windows however many attendees the event has.
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("event-details-panel").Style(s.Width(detailsWidth), s.NoShrink(true), s.MinHeight(0), s.Background(p.Card), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.ScrollView().Key("event-details-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
			ui.Column().Key("event-details").Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).
				Role(ui.RoleRegion).Label("Event details").
				Children(func() {
					v.buildEventCalendar(selected, p)
					ui.Text(eventSubject(event)).Style(s.FontSize(theme.Subtitle()), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
					ui.Text(v.eventTimeRange(selected)).Tooltip("Times in " + v.period.ZoneLabel())
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if location, ok := event.Location().Get(); ok && location != "" {
						ui.Text("Location: " + location)
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if reminder, ok := event.Reminder().Get(); ok {
						ui.Text("Reminder: " + reminderLeadLabel(reminder.Minutes())).Key("event-reminder")
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if event.IsOnlineMeeting() {
						ui.Text(onlineMeetingDetail(event)).Key("event-online-meeting")
					}
					v.buildRecurrenceDetail(event)
					v.buildMeetingDetails(event)
				})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.hasDetailActions(event) {
			// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key("event-detail-actions").Style(s.NoShrink(true), s.Wrap(true), s.Gap(theme.SpaceS), s.Padding(theme.SpaceM, theme.SpaceL), s.BorderColor(p.Divider), s.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					v.buildDetailActions(selected)
				})
		}
	})
}

// hasDetailActions reports whether buildDetailActions draws anything for
// event: a secondary calendar's note, an open invitation's answers or note,
// or an own event's actions and notes.
func (v *View) hasDetailActions(event domaincalendar.Occurrence) bool {
	switch {
	case !event.Reference().IsPrimaryCalendar():
		return true
	case event.IsMeetingInvitation():
		return !event.IsCancelled()
	}
	return event.HasAttendees() && !v.supports(domainaccount.CalendarActionWriteMeetingInvites) ||
		v.supports(domainaccount.CalendarActionUpdateEvent) || v.supports(domainaccount.CalendarActionDeleteEvent)
}

// buildRecurrenceDetail says an event repeats, and that this account cannot
// change it when it lacks the recurring capability.
func (v *View) buildRecurrenceDetail(event domaincalendar.Occurrence) {
	if !event.IsRecurring() {
		return
	}
	label := repeatingEventLabel
	if event.Kind() == domaincalendar.OccurrenceSeriesException {
		label = editedOccurrenceLabel
	}
	ui.Text(label).Key("event-recurrence")
	if !v.supports(domainaccount.CalendarActionWriteRecurringEvents) {
		buildFieldNote("event-recurrence-unsupported", repeatingUnsupportedNote)
	}
}

func (v *View) buildDetailActions(selected displayEvent) {
	event := selected.event
	if !event.Reference().IsPrimaryCalendar() {
		buildFieldNote("event-calendar-readonly", secondaryReadOnlyNote)
		return
	}
	if event.IsMeetingInvitation() {
		v.buildResponseActions(event)
		return
	}
	enabled := v.canOpenEvent(event)
	if event.HasAttendees() && !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		buildFieldNote("event-meeting-unsupported", meetingEventUnsupported)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.supports(domainaccount.CalendarActionUpdateEvent) {
		ui.Button("Edit…").Key("event-edit").Disabled(!enabled).
			OnClick(func() { v.OpenEventComposer(event) })
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.supports(domainaccount.CalendarActionDeleteEvent) {
		ui.Button("Delete…").Key("event-delete").Disabled(!enabled).
			OnClick(func() { v.openEventForDeletion(selected) })
	}
}

// openEventForDeletion opens the event and asks to confirm its deletion
// once its provider version has loaded.
func (v *View) openEventForDeletion(selected displayEvent) {
	v.OpenEventComposer(selected.event)
	if v.composer != nil && v.composer.edit {
		v.composer.confirmOnLoad = true
	}
}

// eventTimeRange writes the event's local time range in the period's zone.
func (v *View) eventTimeRange(selected displayEvent) string {
	return v.timeRange(selected.event.Time())
}

// timeRange writes a time range in the period's zone.
func (v *View) timeRange(occurrenceTime domaincalendar.OccurrenceTime) string {
	if startDate, endDate, ok := occurrenceTime.AllDay(); ok {
		start, last := fromDomainDate(startDate), fromDomainDate(endDate).AddDays(-1)
		if start == last {
			return dateLabel(start) + " · All day"
		}
		return dateLabel(start) + " – " + dateLabel(last) + " · All day"
	}
	start, end, _ := occurrenceTime.Timed()
	return formatLocalRange(start.In(v.period.Zone()), end.In(v.period.Zone()), v.hourCycle)
}

// formatLocalRange writes a timed range, with the end's date only when it
// differs from the start's.
func formatLocalRange(start, end time.Time, hourCycle int) string {
	day, clock := "Mon, Jan 2", components.ClockLayout(hourCycle)
	if components.DateOf(start) == components.DateOf(end) {
		return fmt.Sprintf("%s · %s–%s", start.Format(day), start.Format(clock), end.Format(clock))
	}
	return fmt.Sprintf("%s · %s – %s · %s", start.Format(day), start.Format(clock), end.Format(day), end.Format(clock))
}
