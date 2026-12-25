package calendar

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	detailsWidth    float32 = 296
	agendaTimeWidth float32 = 150
	// detailActionsHeight is the least height of the bar under the facts.
	detailActionsHeight float32 = 64
	// factIconSize is the icon of a fact row of the details.
	factIconSize float32 = 18
	// emptyPeriodIconSize is the icon above the message of an empty period.
	emptyPeriodIconSize float32 = 32
)

type agendaDay struct {
	date           components.Date
	isToday, empty bool
}

func (v *View) agendaDays(agenda periodAgenda) []agendaDay {
	if len(agenda.events) == 0 {
		// The period says why it is empty, once, in its middle.
		return nil
	}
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

// buildAgenda is one listbox: Up, Down, Home and End move through the events
// and Enter opens the selected one.
func (v *View) buildAgenda(agenda *ui.Memo[periodAgenda]) {
	p := theme.Of()
	ui.ScrollView().Key("calendar-agenda").Style(s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.MinHeight(s.Percent(100))).Children(func() {
			components.ListBox(components.ListBoxSpec{ID: "agenda-events", OnNavigate: v.navigateEvents}, func() {
				days := live(v, func() []agendaDay { return v.agendaDays(agenda.Get()) })
				ui.ForStore(days, func(day agendaDay) components.Date { return day.date }, func(day *ui.Store[agendaDay]) {
					v.buildAgendaDay(agenda, day, p)
				})
			}).Label(live(v, func() string { return "Events this " + v.period.Kind().noun() })).
				Style(s.Gap(0), s.Padding(theme.SpaceS, theme.SpaceM, theme.SpaceM))
			ui.Show(ui.NewMemo(func() bool { return len(agenda.Get().events) == 0 }), func() {
				v.buildEmptyPeriod(p)
			})
		})
	})
}

// buildEmptyPeriod says why the period is empty in the middle of the pane.
func (v *View) buildEmptyPeriod(p theme.Palette) {
	ui.Column().Key("agenda-empty-period").Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceM)).Children(func() {
		ui.Icon(icons.Calendar).Style(s.FontSize(theme.Length(emptyPeriodIconSize)), s.TextColor(p.TextSubtle))
		ui.Text(live(v, v.emptyPeriodMessage)).Style(s.FontSize(theme.BodyLarge), s.TextColor(p.TextMuted), s.TextAlign(s.Center)).Role(ui.RoleStatus)
	})
}

// buildAgendaHeader is the caption over a day's events. Today's is in the accent
// and says so, since its color alone would not.
func buildAgendaHeader(id string, date components.Date, isToday func() bool, p theme.Palette) {
	ui.Row().Key(id).Role(ui.RoleHeading).Level(3).Label(func() string { return agendaHeaderLabel(date, isToday()) }).
		Style(s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(14, theme.SpaceM, theme.SpaceS-2, theme.SpaceM)).
		Children(func() {
			ui.Text(dateLabel(date)).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.SingleLine(true),
				s.TextColor(func() s.Color {
					if isToday() {
						return p.TextAccent
					}
					return p.TextSubtle
				}),
			)
			ui.Show(isToday, func() {
				ui.Text("Today").Style(s.FontSize(theme.Caption), s.SingleLine(true), s.TextColor(p.TextAccent))
			})
		})
}

func (v *View) buildAgendaDay(agenda *ui.Memo[periodAgenda], day *ui.Store[agendaDay], p theme.Palette) {
	date := day.Peek().date
	buildAgendaHeader("agenda-day-"+dateKey(date), date, func() bool { return day.Get().isToday }, p)
	ui.Show(func() bool { return day.Get().empty }, func() {
		ui.Text("No events").Key("agenda-empty-"+dateKey(date)).
			Style(s.FontSize(theme.Caption), s.TextColor(p.TextMuted), s.Padding(theme.SpaceS, theme.SpaceM))
	})
	events := func() []displayEvent {
		shown := agenda.Get()
		return shown.dayEvents(shown.column(date))
	}
	ui.ForStore(events, displayEvent.drawn, func(item *ui.Store[displayEvent]) {
		v.buildAgendaOption(agenda, item, p)
	})
}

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
		// The time wraps in a narrow pane, as the pane beside the details panel is.
		ui.Text(func() string { return item.Get().timeLabel }).Style(s.Width(theme.Length(agendaTimeWidth)), s.Shrink(1), s.MinWidth(0), s.TextColor(p.TextMuted))
		ui.Column().Style(s.Grow(1), s.Gap(1), s.MinWidth(0)).Children(func() {
			ui.Text(func() string { return eventSubject(item.Get().event) }).Style(s.FontWeight(s.Medium), s.SingleLine(true))
			location := func() string {
				location, _ := item.Get().event.Location().Get()
				return location
			}
			ui.Show(func() bool { return location() != "" }, func() {
				ui.Text(location).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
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

// isEventSelected is true of every bar of the selected event, for an event over
// several days has one in each week it covers.
func (v *View) isEventSelected(shown displayEvent) bool {
	selected, ok := v.selected.Get()
	return ok && selected.calendarID == shown.key.calendarID && selected.eventID == shown.key.eventID
}

func (v *View) activateEvent(key agendaKey) {
	v.commit(func() {
		if v.isSelected(key) {
			v.openSelectedEvent()
			return
		}
		v.selectEvent(key)
	})
}

type eventFacts struct {
	shown        displayEvent
	calendarName string // empty when calendars are not named
	date, clock  string
	zoneNamed    string
}

func (v *View) factsOf(shown displayEvent) eventFacts {
	date, clock := v.eventWhen(shown)
	facts := eventFacts{shown: shown, date: date, clock: clock, zoneNamed: "Times in " + v.period.ZoneLabel()}
	if v.showsCalendarNames() {
		facts.calendarName = v.styles[shown.key.calendarID].name
	}
	return facts
}

type detailActions struct {
	key                                            agendaKey
	secondary, invitation, cancelled, hasAttendees bool
	// answered drops Accept's primary look once the user has answered.
	answered bool
}

func actionsFor(shown displayEvent) detailActions {
	event := shown.event
	return detailActions{
		key:       shown.key,
		secondary: !event.Reference().IsPrimaryCalendar(), invitation: event.IsMeetingInvitation(),
		cancelled: event.IsCancelled(), hasAttendees: event.HasAttendees(),
		answered: answerLabel(myResponse(event)) != "",
	}
}

// buildEventDetails is the panel at the window's right edge, beside the header
// strip. The facts scroll and the actions are pinned under them, so Accept, Edit
// and Delete stay reachable at large text sizes and in short windows.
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
	ui.Show(isShown, func() {
		ui.Column().Key("event-details-panel").Style(s.Width(detailsWidth), s.NoShrink(true), s.MinHeight(0), s.Background(p.List), s.BorderColor(p.Divider), s.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.ScrollView().Key("event-details-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
				ui.Column().Key("event-details").Style(s.Padding(theme.Space5, theme.Space5, 0, theme.Space5), s.Gap(theme.SpaceL)).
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
				ui.Row().Key("event-detail-actions").Style(s.NoShrink(true), s.Wrap(true), s.Align(s.Center), s.Gap(theme.SpaceS), s.MinHeight(theme.Length(detailActionsHeight)), s.Padding(theme.SpaceM, theme.Space5),
					s.BorderColor(p.Divider), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						v.buildDetailActions(a, current)
					})
			})
		})
	})
}

// closeDetails clears the selection and puts the focus back on the event, since
// the close button that had it goes with the panel.
func (v *View) closeDetails() {
	v.commit(func() {
		key, ok := v.selected.Get()
		if !ok {
			return
		}
		v.selected = domainshared.None[agendaKey]()
		v.eventFocus.Focus(v.drawnOf(key))
	})
}

func (v *View) buildDetailsHeader(facts eventFacts) {
	ui.Row().Key("event-details-header").Style(s.Align(s.Center), s.MinHeight(theme.Length(theme.ControlHeightSmall))).Children(func() {
		if facts.calendarName != "" {
			buildEventCalendar(facts.calendarName, live(v, func() theme.CalendarColors { return v.colorsOf(facts.shown, theme.Of()) }))
		}
		ui.Spacer()
		components.GhostIconButton(func() components.GlassPillAction {
			return components.GlassPillAction{ID: "event-details-close", Label: "Close details", Icon: icons.Close, OnClick: v.closeDetails}
		}, theme.ControlHeightSmall, theme.IconS)
	})
}

func (v *View) buildEventFacts(facts eventFacts, p theme.Palette) {
	event := facts.shown.event
	v.buildDetailsHeader(facts)
	ui.Column().Key("event-title-block").Style(s.Gap(theme.SpaceXS)).Children(func() {
		ui.Text(eventSubject(event)).Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Semibold)).Role(ui.RoleHeading).Level(2)
		if location, ok := event.Location().Get(); ok && location != "" {
			ui.Text(location).Key("event-location").Style(s.FontSize(theme.Label), s.TextColor(p.TextMuted))
		}
	})
	buildFactRow("event-when", icons.Calendar, p.TextMuted, p, func() {
		ui.Text(facts.date).Style(s.FontWeight(s.Medium))
		ui.Text(facts.clock).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle)).Tooltip(facts.zoneNamed)
	})
	v.buildRecurrenceDetail(event, p)
	if reminder, ok := event.Reminder().Get(); ok {
		buildFactRow("event-reminder", icons.Bell, p.TextMuted, p, func() {
			ui.Text(reminderLeadLabel(reminder.Minutes())).Style(s.FontWeight(s.Medium))
		})
	}
	if event.IsOnlineMeeting() {
		buildFactRow("event-online-meeting", icons.Link, p.TextMuted, p, func() {
			ui.Text("Online meeting").Style(s.FontWeight(s.Medium))
			if provider, ok := event.OnlineMeetingProvider().Get(); ok {
				ui.Text(meetingProviderLabel(provider)).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle))
			}
		})
	}
	v.buildMeetingDetails(event)
}

// buildFactRow is a fact with its icon, as the date and the organizer are.
func buildFactRow(key string, icon *ui.SVG, iconColor s.Color, p theme.Palette, lines func()) {
	ui.Row().Key(key).Style(s.Gap(theme.SpaceM)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(theme.Length(factIconSize)), s.NoShrink(true), s.TextColor(iconColor))
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(lines)
	})
}

// hasDetailActions reports whether buildDetailActions draws anything for event.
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

func (v *View) buildRecurrenceDetail(event domaincalendar.Occurrence, p theme.Palette) {
	if !event.IsRecurring() {
		return
	}
	label := repeatingEventLabel
	if event.Kind() == domaincalendar.OccurrenceSeriesException {
		label = editedOccurrenceLabel
	}
	buildFactRow("event-recurrence", icons.Rotate, p.TextMuted, p, func() {
		ui.Text(label).Style(s.FontWeight(s.Medium))
		if !v.supports(domainaccount.CalendarActionWriteRecurringEvents) {
			ui.Text(repeatingUnsupportedNote).Key("event-recurrence-unsupported").
				Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.MinWidth(0), s.Shrink(1))
		}
	})
}

// buildDetailActions reads the event through current, so a click acts on it as
// it is then.
func (v *View) buildDetailActions(actions detailActions, current func() (displayEvent, bool)) {
	if actions.secondary {
		buildDetailNote("event-calendar-readonly", secondaryReadOnlyNote)
		return
	}
	if actions.invitation {
		v.buildResponseActions(actions, current)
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
		buildDetailNote("event-meeting-unsupported", meetingEventUnsupported)
	}
	if v.supports(domainaccount.CalendarActionUpdateEvent) {
		ui.Button("Edit…").Style(components.CommandButton(false)...).Key("event-edit").Disabled(disabled).
			OnClick(withSelected(func(shown displayEvent) { v.OpenEventComposer(shown.event) }))
	}
	if v.supports(domainaccount.CalendarActionDeleteEvent) {
		ui.Button("Delete…").Style(append(components.CommandButton(false), s.TextColor(theme.Of().Danger.Base))...).Key("event-delete").Disabled(disabled).
			OnClick(withSelected(v.openEventForDeletion)).Ref(&v.deleteButton)
	}
}

// openEventForDeletion asks to confirm only after the provider version has
// loaded.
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

// eventWhen is the date line and the clock line of the details. A range over
// several days names its first and last day.
func (v *View) eventWhen(shown displayEvent) (date, clock string) {
	if startDate, endDate, ok := shown.event.Time().AllDay(); ok {
		return dayRangeLabel(fromDomainDate(startDate), fromDomainDate(endDate).AddDays(-1)), "All day"
	}
	start, end, _ := shown.event.Time().Timed()
	zone, layout := v.period.Zone(), components.ClockLayout(v.hourCycle)
	start, end = start.In(zone), end.In(zone)
	return dayRangeLabel(components.DateOf(start), components.DateOf(end)), start.Format(layout) + " – " + end.Format(layout)
}

func dayRangeLabel(first, last components.Date) string {
	if first == last {
		return dateLabel(first)
	}
	return dateLabel(first) + " – " + dateLabel(last)
}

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

func formatLocalRange(start, end time.Time, hourCycle int) string {
	day, clock := "Mon, Jan 2", components.ClockLayout(hourCycle)
	if components.DateOf(start) == components.DateOf(end) {
		return fmt.Sprintf("%s · %s – %s", start.Format(day), start.Format(clock), end.Format(clock))
	}
	return fmt.Sprintf("%s · %s – %s · %s", start.Format(day), start.Format(clock), end.Format(day), end.Format(clock))
}

// buildDetailNote is a caption in the details panel. It wraps inside the
// panel where the editor's one-line field note would run past its edge.
func buildDetailNote(key, text string) {
	ui.Text(text).Key(key).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted), s.MinWidth(0), s.Shrink(1))
}
