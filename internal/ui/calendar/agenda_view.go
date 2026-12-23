package calendar

import (
	"fmt"
	"time"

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
func (v *View) buildAgenda(c *ui.Context, agenda periodAgenda) {
	p := theme.Of(c)
	selected := v.selectedIndex(agenda)
	ui.Scroll(c.Key("calendar-agenda")).Grow(1).Basis(0).Children(func() {
		components.ListBox(c, components.ListBoxSpec{
			ID:         "agenda-events",
			Label:      "Events this " + v.period.Kind().noun(),
			OnNavigate: v.navigateEvents,
		}, func() {
			for _, day := range agenda.days {
				events := agenda.dayEvents(day)
				if len(events) == 0 && v.period.Kind() == PeriodMonth {
					continue
				}
				components.GroupHeader(c, "agenda-day-"+dateKey(day.date), dayHeaderLabel(day.date, day.isToday))
				if len(events) == 0 {
					ui.Text(c.Key("agenda-empty-"+dateKey(day.date)), "No events").
						FontSize(theme.Caption(c)).TextColor(p.TextMuted).Padding(theme.SpaceS, theme.SpaceL)
				}
				for offset, event := range events {
					index := day.start + offset
					v.buildAgendaOption(c, event, components.ListOptionSpec{
						Index:    index,
						Count:    len(agenda.events),
						Selected: index == selected,
						TabStop:  index == selected || (selected == components.NoSelection && index == 0),
					})
				}
			}
			if len(agenda.events) == 0 {
				ui.Text(c.Key("agenda-empty-period"), v.emptyPeriodMessage()).TextColor(p.TextMuted).Padding(theme.SpaceL)
			}
		})
	})
}

// buildAgendaOption builds one event option at the place in the list that
// place gives.
func (v *View) buildAgendaOption(c *ui.Context, event displayEvent, place components.ListOptionSpec) {
	p := theme.Of(c)
	key := event.key
	place.ID = "agenda-" + eventKey(key)
	place.Label = eventAccessibleLabel(event)
	place.Focus = v.eventFocus.Handle(key)
	place.OnActivate = func() { v.activateEvent(key) }
	row := components.ListOption(c, place, func() {
		v.buildCalendarDot(c, event, false, p)
		ui.Text(c, event.timeLabel).Width(theme.Scaled(c, agendaTimeWidth)).Shrink(0).TextColor(p.TextMuted).SingleLine()
		ui.Column(c).Grow(1).Children(func() {
			ui.Text(c, eventSubject(event.event)).Bold().SingleLine()
			if location, ok := event.event.Location().Get(); ok && location != "" {
				ui.Text(c, location).FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
			}
		})
	})
	v.eventMenu(c, row, event)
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
func (v *View) buildEventDetails(c *ui.Context, agenda periodAgenda) {
	selected, ok := v.selectedEvent(agenda)
	if !ok {
		return
	}
	p := theme.Of(c)
	event := selected.event
	// A card with a hairline on its left. The facts scroll and the actions are
	// pinned under them, so Accept, Edit and Delete stay reachable at large
	// text sizes and in short windows however many attendees the event has.
	ui.Column(c.Key("event-details-panel")).Width(detailsWidth).Shrink(0).MinHeight(0).
		Background(p.Card).BorderWidth(0, 0, 0, 1).BorderColor(p.Divider).Children(func() {
		ui.Scroll(c.Key("event-details-scroll")).Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c.Key("event-details")).Padding(theme.SpaceL).Gap(theme.SpaceS).
				Role(ui.RoleRegion).Label("Event details").
				Children(func() {
					v.buildEventCalendar(c, selected, p)
					ui.Text(c, eventSubject(event)).FontSize(theme.Subtitle(c)).Bold().Role(ui.RoleHeading).Level(2)
					ui.Text(c, v.eventTimeRange(selected)).Tooltip("Times in " + v.period.ZoneLabel())
					if location, ok := event.Location().Get(); ok && location != "" {
						ui.Text(c, "Location: "+location)
					}
					if reminder, ok := event.Reminder().Get(); ok {
						ui.Text(c.Key("event-reminder"), "Reminder: "+reminderLeadLabel(reminder.Minutes()))
					}
					if event.IsOnlineMeeting() {
						ui.Text(c.Key("event-online-meeting"), onlineMeetingDetail(event))
					}
					v.buildRecurrenceDetail(c, event)
					v.buildMeetingDetails(c, event)
				})
		})
		if v.hasDetailActions(event) {
			ui.Row(c.Key("event-detail-actions")).Shrink(0).Wrap().Gap(theme.SpaceS).
				Padding(theme.SpaceM, theme.SpaceL).BorderWidth(1, 0, 0, 0).BorderColor(p.Divider).
				Children(func() {
					v.buildDetailActions(c, selected)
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
func (v *View) buildRecurrenceDetail(c *ui.Context, event domaincalendar.Occurrence) {
	if !event.IsRecurring() {
		return
	}
	label := repeatingEventLabel
	if event.Kind() == domaincalendar.OccurrenceSeriesException {
		label = editedOccurrenceLabel
	}
	ui.Text(c.Key("event-recurrence"), label)
	if !v.supports(domainaccount.CalendarActionWriteRecurringEvents) {
		buildFieldNote(c, "event-recurrence-unsupported", repeatingUnsupportedNote)
	}
}

func (v *View) buildDetailActions(c *ui.Context, selected displayEvent) {
	event := selected.event
	if !event.Reference().IsPrimaryCalendar() {
		buildFieldNote(c, "event-calendar-readonly", secondaryReadOnlyNote)
		return
	}
	if event.IsMeetingInvitation() {
		v.buildResponseActions(c, event)
		return
	}
	enabled := v.canOpenEvent(event)
	if event.HasAttendees() && !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		buildFieldNote(c, "event-meeting-unsupported", meetingEventUnsupported)
	}
	if v.supports(domainaccount.CalendarActionUpdateEvent) {
		ui.Button(c.Key("event-edit"), "Edit…").Disabled(!enabled).
			OnClick(func() { v.OpenEventComposer(event) })
	}
	if v.supports(domainaccount.CalendarActionDeleteEvent) {
		ui.Button(c.Key("event-delete"), "Delete…").Disabled(!enabled).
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
