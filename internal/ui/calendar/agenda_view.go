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

// agendaDay is a day as the agenda heads it.
type agendaDay struct {
	date           components.Date
	isToday, empty bool
}

// agendaDays returns the days the agenda lists. A month leaves out the days
// with nothing on them.
func (v *View) agendaDays(agenda periodAgenda) []agendaDay {
	days := make([]agendaDay, 0, len(agenda.days))
	for _, day := range agenda.days {
		empty := len(agenda.dayEvents(day)) == 0
		if empty && v.period.Kind() == PeriodMonth {
			continue
		}
		days = append(days, agendaDay{date: day.date, isToday: day.isToday, empty: empty})
	}
	return days
}

// buildAgenda builds the period as one listbox of day-grouped events, moved
// through with Up, Down, Home and End; Enter opens the selected event.
func (v *View) buildAgenda(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	ui.ScrollView().Key("calendar-agenda").Style(s.Grow(1), s.Basis(0)).Children(func() {
		components.ListBox(components.ListBoxSpec{ID: "agenda-events", OnNavigate: v.navigateEvents}, func() {
			days := live(v, func() []agendaDay { return v.agendaDays(agenda.Get()) })
			ui.ForStore(days, func(day agendaDay) components.Date { return day.date }, func(day *ui.Store[agendaDay]) {
				v.buildAgendaDay(agenda, day, p)
			})
			ui.Show(ui.NewMemo(func() bool { return len(agenda.Get().events) == 0 }), func() {
				ui.Text(live(v, v.emptyPeriodMessage)).Key("agenda-empty-period").Style(s.TextColor(p.TextMuted), s.Padding(theme.SpaceL))
			})
		}).Label(live(v, func() string { return "Events this " + v.period.Kind().noun() }))
	})
}

func (v *View) buildAgendaDay(agenda *ui.Memo[periodAgenda], day *ui.Store[agendaDay], p theme.Palette) {
	date := day.Peek().date
	components.GroupHeader("agenda-day-"+dateKey(date), func() string { return dayHeaderLabel(date, day.Get().isToday) })
	ui.Show(func() bool { return day.Get().empty }, func() {
		ui.Text("No events").Key("agenda-empty-"+dateKey(date)).
			Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.Padding(theme.SpaceS, theme.SpaceL))
	})
	events := func() []displayEvent {
		shown := agenda.Get()
		return shown.dayEvents(shown.column(date))
	}
	ui.ForStore(events, displayEvent.drawn, func(item *ui.Store[displayEvent]) {
		v.buildAgendaOption(agenda, item, p)
	})
}

// buildAgendaOption builds one event's option of the list.
func (v *View) buildAgendaOption(agenda *ui.Memo[periodAgenda], item *ui.Store[displayEvent], p theme.Palette) {
	drawn := item.Peek().drawn()
	key := drawn.agendaKey
	look := v.lookOf(key, item.Get, p)
	index := func() int {
		v.rev.Follow()
		return agenda.Get().positionOf(key)
	}
	row := components.ListOption(components.ListOptionSpec{
		ID:       "agenda-" + eventKey(key),
		Label:    func() string { return eventAccessibleLabel(item.Get()) },
		Index:    index,
		Count:    func() int { return len(agenda.Get().events) },
		Selected: look.selected,
		TabStop: func() bool {
			at := index()
			selected := v.selectedIndex(agenda.Get())
			return at == selected || selected == components.NoSelection && at == 0
		},
		Focus:      v.eventFocus.Target(drawn),
		OnActivate: func() { v.activateEvent(key) },
	}, func() {
		buildCalendarDot(func() s.Color { return look.colors().Dot })
		ui.Text(func() string { return item.Get().timeLabel }).Style(s.Width(theme.Length(agendaTimeWidth)), s.NoShrink(true), s.TextColor(p.TextMuted), s.SingleLine(true))
		ui.Column().Style(s.Grow(1)).Children(func() {
			ui.Text(func() string { return eventSubject(item.Get().event) }).Style(s.FontWeight(s.Bold), s.SingleLine(true))
			location := func() string {
				location, _ := item.Get().event.Location().Get()
				return location
			}
			ui.Show(func() bool { return location() != "" }, func() {
				ui.Text(location).Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.SingleLine(true))
			})
		})
	})
	v.eventMenu(row, item.Get)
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
	v.commit(func() {
		if v.isSelected(key) {
			v.openSelectedEvent()
			return
		}
		v.selectEvent(key)
	})
}

// eventFacts is everything the details panel says about the selected event.
type eventFacts struct {
	shown           displayEvent
	calendarName    string // empty when calendars are not named
	when, zoneNamed string
}

func (v *View) factsOf(shown displayEvent) eventFacts {
	facts := eventFacts{shown: shown, when: v.eventTimeRange(shown), zoneNamed: "Times in " + v.period.ZoneLabel()}
	if v.showsCalendarNames() {
		facts.calendarName = v.styles[shown.key.calendarID].name
	}
	return facts
}

// detailActions is which actions the details panel pins under the facts.
type detailActions struct {
	key                                            agendaKey
	secondary, invitation, cancelled, hasAttendees bool
}

func actionsFor(shown displayEvent) detailActions {
	event := shown.event
	return detailActions{
		key:       shown.key,
		secondary: !event.Reference().IsPrimaryCalendar(), invitation: event.IsMeetingInvitation(),
		cancelled: event.IsCancelled(), hasAttendees: event.HasAttendees(),
	}
}

// buildEventDetails shows the selected event: its title, local time range,
// location and zone, with the actions the account supports. Every value is
// shown as plain text.
func (v *View) buildEventDetails(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	current := func() (displayEvent, bool) {
		v.rev.Follow()
		return v.selectedEvent(agenda.Get())
	}
	isShown := ui.NewMemo(func() bool {
		_, ok := current()
		return ok
	})
	// A card with a hairline on its left. The facts scroll and the actions are
	// pinned under them, so Accept, Edit and Delete stay reachable at large
	// text sizes and in short windows however many attendees the event has.
	ui.Show(isShown, func() {
		ui.Column().Key("event-details-panel").Style(s.Width(detailsWidth), s.NoShrink(true), s.MinHeight(0), s.Background(p.Card), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.ScrollView().Key("event-details-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.Column().Key("event-details").Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).
					Role(ui.RoleRegion).Label("Event details").
					Children(func() {
						facts := func() []eventFacts {
							if shown, ok := current(); ok {
								return []eventFacts{v.factsOf(shown)}
							}
							return nil
						}
						ui.For(facts, func(f eventFacts) agendaKey { return f.shown.key }, func(f eventFacts) {
							v.buildEventFacts(f, p)
						})
					})
			})
			actions := func() []detailActions {
				if shown, ok := current(); ok && v.hasDetailActions(shown.event) {
					return []detailActions{actionsFor(shown)}
				}
				return nil
			}
			ui.For(actions, func(a detailActions) detailActions { return a }, func(a detailActions) {
				ui.Row().Key("event-detail-actions").Style(s.NoShrink(true), s.Wrap(true), s.Gap(theme.SpaceS), s.Padding(theme.SpaceM, theme.SpaceL), s.BorderColor(p.Divider), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						v.buildDetailActions(a, current)
					})
			})
		})
	})
}

func (v *View) buildEventFacts(facts eventFacts, p theme.Palette) {
	event := facts.shown.event
	if facts.calendarName != "" {
		buildEventCalendar(facts.calendarName, live(v, func() theme.CalendarColors { return v.colorsOf(facts.shown, p) }))
	}
	ui.Text(eventSubject(event)).Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold)).Role(ui.RoleHeading).Level(2)
	ui.Text(facts.when).Tooltip(facts.zoneNamed)
	if location, ok := event.Location().Get(); ok && location != "" {
		ui.Text("Location: " + location)
	}
	if reminder, ok := event.Reminder().Get(); ok {
		ui.Text("Reminder: " + reminderLeadLabel(reminder.Minutes())).Key("event-reminder")
	}
	if event.IsOnlineMeeting() {
		ui.Text(onlineMeetingDetail(event)).Key("event-online-meeting")
	}
	v.buildRecurrenceDetail(event)
	v.buildMeetingDetails(event)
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

// buildDetailActions builds the actions of the selected event, which current
// returns. A click acts on the event as it is then.
func (v *View) buildDetailActions(actions detailActions, current func() (displayEvent, bool)) {
	if actions.secondary {
		buildFieldNote("event-calendar-readonly", secondaryReadOnlyNote)
		return
	}
	if actions.invitation {
		v.buildResponseActions(actions.cancelled, current)
		return
	}
	disabled := func() bool {
		shown, ok := current()
		return !ok || !v.canOpenEvent(shown.event)
	}
	withSelected := func(act func(displayEvent)) func() {
		return func() {
			if shown, ok := v.selectedEvent(v.periodAgenda()); ok {
				act(shown)
			}
		}
	}
	if actions.hasAttendees && !v.supports(domainaccount.CalendarActionWriteMeetingInvites) {
		buildFieldNote("event-meeting-unsupported", meetingEventUnsupported)
	}
	if v.supports(domainaccount.CalendarActionUpdateEvent) {
		ui.Button("Edit…").Key("event-edit").Disabled(disabled).
			OnClick(withSelected(func(shown displayEvent) { v.OpenEventComposer(shown.event) }))
	}
	if v.supports(domainaccount.CalendarActionDeleteEvent) {
		ui.Button("Delete…").Key("event-delete").Disabled(disabled).
			OnClick(withSelected(v.openEventForDeletion))
	}
}

// openEventForDeletion opens the event and asks to confirm its deletion
// once its provider version has loaded.
func (v *View) openEventForDeletion(selected displayEvent) {
	v.commit(func() {
		if !v.canOpenEvent(selected.event) {
			return
		}
		v.OpenEventComposer(selected.event)
		if v.composer != nil && v.composer.edit {
			v.composer.confirmOnLoad = true
		}
	})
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
