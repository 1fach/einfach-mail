package calendar

import (
	"cmp"
	"slices"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// agendaKey identifies one event on one day. An event that spans days has a
// key for each day it shows on.
type agendaKey struct {
	date components.Date
	// calendarID names a secondary calendar and is empty for the primary
	// one, so events of two calendars never share a key.
	calendarID string
	eventID    domainshared.EventID
}

// eventKey writes key as a widget key, unique among the week's events.
func eventKey(key agendaKey) string {
	if key.calendarID != "" {
		return dateKey(key.date) + "@" + key.calendarID + "/" + key.eventID.Value()
	}
	return dateKey(key.date) + "/" + key.eventID.Value()
}

// calendarKeyOf is the calendar an event belongs to as a map key: the empty
// string for the primary calendar.
func calendarKeyOf(event domaincalendar.Occurrence) string {
	if id, secondary := event.Reference().CalendarID().Get(); secondary {
		return id.Value()
	}
	return ""
}

// displayEvent is what one event shows on one day.
type displayEvent struct {
	key   agendaKey
	event domaincalendar.Occurrence
	// timeLabel is the time range without a zone, because the view names its
	// zone once; spokenTimeLabel adds it for the accessible name.
	timeLabel       string
	spokenTimeLabel string
	// calendarName is the name of the event's calendar. The view fills it when
	// more than one calendar is shown, so a spoken label tells them apart.
	calendarName string
	span         eventSpan
	sortKey      eventSortKey
}

// drawnKey names one drawn event: its row and its focus. The all-day bit keeps
// the chip and the block of one event apart while a sync turns one into the
// other.
type drawnKey struct {
	agendaKey
	allDay bool
}

func (e displayEvent) drawn() drawnKey { return drawnKey{agendaKey: e.key, allDay: e.span.allDay} }

// eventSortKey orders a day's events: all-day first, then by start, then by
// their order in the cache.
type eventSortKey struct {
	timed         bool
	start         time.Time
	originalIndex int
}

func (a eventSortKey) compare(b eventSortKey) int {
	if a.timed != b.timed {
		if a.timed {
			return 1
		}
		return -1
	}
	return cmp.Or(a.start.Compare(b.start), cmp.Compare(a.originalIndex, b.originalIndex))
}

// dayColumn is one day of the period and the range of the flat order that
// holds its events.
type dayColumn struct {
	date       components.Date
	isToday    bool
	start, end int
}

// periodAgenda is the period's events in the one order the keyboard, assistive
// technology and every layout share: day by day, then by time.
type periodAgenda struct {
	events []displayEvent
	days   []dayColumn
	time   timeLayout
}

// buildPeriodAgenda groups events into the days of period, writing their times
// on hourCycle.
func buildPeriodAgenda(
	events []domaincalendar.Occurrence,
	period CalendarPeriod,
	today components.Date,
	hourCycle int,
) periodAgenda {
	var agenda periodAgenda
	for _, date := range period.Days() {
		first := len(agenda.events)
		agenda.events = append(agenda.events, displayEventsForDay(events, date, period.Zone(), hourCycle)...)
		agenda.days = append(agenda.days, dayColumn{date: date, isToday: date == today, start: first, end: len(agenda.events)})
	}
	spans := make([]eventSpan, len(agenda.events))
	for i, event := range agenda.events {
		spans[i] = event.span
	}
	agenda.time = newTimeLayout(spans, agenda.days)
	return agenda
}

// positionOf returns the flat index of key, or components.NoSelection.
func (a periodAgenda) positionOf(key agendaKey) int {
	for i, event := range a.events {
		if event.key == key {
			return i
		}
	}
	return components.NoSelection
}

// column returns the day of date, or an empty one for a date outside the
// period.
func (a periodAgenda) column(date components.Date) dayColumn {
	for _, day := range a.days {
		if day.date == date {
			return day
		}
	}
	return dayColumn{date: date}
}

// dayEvents returns the events of one day.
func (a periodAgenda) dayEvents(day dayColumn) []displayEvent { return a.events[day.start:day.end] }

// displayEventsForDay returns the events that show on date in zone, in order,
// with times written on hourCycle.
func displayEventsForDay(
	events []domaincalendar.Occurrence,
	date components.Date,
	zone *time.Location,
	hourCycle int,
) []displayEvent {
	day := dayRange{
		date: date, start: localMidnight(date, zone), end: localMidnight(date.AddDays(1), zone),
		zone: zone, hourCycle: hourCycle,
	}
	var shown []displayEvent
	for index, event := range events {
		display, ok := day.displayEvent(event, index)
		if ok {
			shown = append(shown, display)
		}
	}
	slices.SortStableFunc(shown, func(a, b displayEvent) int { return a.sortKey.compare(b.sortKey) })
	return shown
}

// dayRange is one local day: its date, the instants it starts and ends, and
// the hour cycle its times are written on.
type dayRange struct {
	date       components.Date
	start, end time.Time
	zone       *time.Location
	hourCycle  int
}

// displayEvent returns what event, at index in the cache order, shows on the
// day, or false when it does not overlap the day.
func (d dayRange) displayEvent(event domaincalendar.Occurrence, index int) (displayEvent, bool) {
	date, dayStart, dayEnd, zone := d.date, d.start, d.end, d.zone
	display := displayEvent{key: agendaKey{date: date, calendarID: calendarKeyOf(event), eventID: event.ID()}, event: event}
	if startDate, endDate, allDay := event.Time().AllDay(); allDay {
		if compareDates(fromDomainDate(startDate), date) > 0 || compareDates(date, fromDomainDate(endDate)) >= 0 {
			return displayEvent{}, false
		}
		display.timeLabel, display.spokenTimeLabel = "All day", "All day"
		display.span = eventSpan{allDay: true}
		display.sortKey = eventSortKey{originalIndex: index}
		return display, true
	}
	start, end, _ := event.Time().Timed()
	if !start.Before(dayEnd) || !end.After(dayStart) {
		return displayEvent{}, false
	}
	startsBefore, endsAfter := start.Before(dayStart), end.After(dayEnd)
	layout := components.ClockLayout(d.hourCycle)
	display.timeLabel = timedLabel(start.In(zone), end.In(zone), startsBefore, endsAfter, layout)
	display.spokenTimeLabel = timedLabel(start.In(zone), end.In(zone), startsBefore, endsAfter, layout+" MST")
	if lastsADayOrMore(start, end, zone) {
		// The grid draws it as a chip in the all-day row on every day it
		// covers, so it names its whole range, and it sorts after the true
		// all-day events and before the timed ones.
		display.spokenTimeLabel = start.In(zone).Format(spokenRangeLayout(d.hourCycle)) + "–" + end.In(zone).Format(spokenRangeLayout(d.hourCycle))
		display.span = eventSpan{allDay: true}
		display.sortKey = eventSortKey{start: maxTime(start, dayStart), originalIndex: index}
		return display, true
	}
	display.span = eventSpan{startMinute: 0, endMinute: minutesPerDay}
	if !startsBefore {
		display.span.startMinute = minuteOfDay(start.In(zone))
	}
	if end.Before(dayEnd) {
		display.span.endMinute = minuteOfDay(end.In(zone))
	}
	display.sortKey = eventSortKey{timed: true, start: maxTime(start, dayStart), originalIndex: index}
	return display, true
}

// spokenRangeLayout writes an instant of a multi-day timed event with its date.
func spokenRangeLayout(hourCycle int) string {
	return "Jan 2 " + components.ClockLayout(hourCycle) + " MST"
}

// lastsADayOrMore reports whether a timed event spans a calendar day or more
// in zone. It counts wall-clock days, so an event from noon to noon across a
// daylight-saving change is still one day, though it lasts 23 or 25 hours.
func lastsADayOrMore(start, end time.Time, zone *time.Location) bool {
	return !end.Before(start.In(zone).AddDate(0, 0, 1))
}

// timedLabel writes the part of a timed event that falls on one day.
func timedLabel(start, end time.Time, startsBefore, endsAfter bool, layout string) string {
	switch {
	case startsBefore && endsAfter:
		return "Continues"
	case startsBefore:
		return "Until " + end.Format(layout)
	case endsAfter:
		return start.Format(layout) + " · continues"
	default:
		return start.Format(layout) + "–" + end.Format(layout)
	}
}

func minuteOfDay(t time.Time) int { return t.Hour()*60 + t.Minute() }

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
