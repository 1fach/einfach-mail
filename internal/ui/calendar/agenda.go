package calendar

import (
	"cmp"
	"slices"
	"strings"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// agendaKey identifies one event on one day, so an event spanning days has
// several.
type agendaKey struct {
	date components.Date
	// calendarID is empty for the primary calendar. It keeps events of two
	// calendars from sharing a key.
	calendarID string
	eventID    domainshared.EventID
}

func eventKey(key agendaKey) string {
	if key.calendarID != "" {
		return dateKey(key.date) + "@" + key.calendarID + "/" + key.eventID.Value()
	}
	return dateKey(key.date) + "/" + key.eventID.Value()
}

func calendarKeyOf(event domaincalendar.Occurrence) string {
	if id, secondary := event.Reference().CalendarID().Get(); secondary {
		return id.Value()
	}
	return ""
}

type displayEvent struct {
	key   agendaKey
	event domaincalendar.Occurrence
	// timeLabel has no zone because the view names it once. spokenTimeLabel adds
	// it for the accessible name.
	timeLabel string
	// startLabel is the start alone, for a block too short to hold the range.
	startLabel      string
	spokenTimeLabel string
	// calendarName is set only when more than one calendar is shown, so a spoken
	// label tells them apart.
	calendarName string
	span         eventSpan
	sortKey      eventSortKey
}

// drawnKey names one drawn event. The all-day bit keeps the chip and the block
// of one event apart while a sync turns one into the other.
type drawnKey struct {
	agendaKey
	allDay bool
}

func (e displayEvent) drawn() drawnKey { return drawnKey{agendaKey: e.key, allDay: e.span.allDay} }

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

type dayColumn struct {
	date       components.Date
	isToday    bool
	start, end int
}

// periodAgenda holds the events in the one order that the keyboard, assistive
// technology and every layout share.
type periodAgenda struct {
	events []displayEvent
	days   []dayColumn
	time   timeLayout
}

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

func (a periodAgenda) positionOf(key agendaKey) int {
	for i, event := range a.events {
		if event.key == key {
			return i
		}
	}
	return components.NoSelection
}

func (a periodAgenda) column(date components.Date) dayColumn {
	for _, day := range a.days {
		if day.date == date {
			return day
		}
	}
	return dayColumn{date: date}
}

func (a periodAgenda) dayEvents(day dayColumn) []displayEvent { return a.events[day.start:day.end] }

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

type dayRange struct {
	date       components.Date
	start, end time.Time
	zone       *time.Location
	hourCycle  int
}

func (d dayRange) displayEvent(event domaincalendar.Occurrence, index int) (displayEvent, bool) {
	date, dayStart, dayEnd, zone := d.date, d.start, d.end, d.zone
	display := displayEvent{key: agendaKey{date: date, calendarID: calendarKeyOf(event), eventID: event.ID()}, event: event}
	if startDate, endDate, allDay := event.Time().AllDay(); allDay {
		if compareDates(fromDomainDate(startDate), date) > 0 || compareDates(date, fromDomainDate(endDate)) >= 0 {
			return displayEvent{}, false
		}
		display.timeLabel, display.startLabel, display.spokenTimeLabel = "All day", "All day", "All day"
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
	display.timeLabel = timedLabel(start.In(zone), end.In(zone), startsBefore, endsAfter, layout, clockRange)
	display.startLabel = display.timeLabel
	if !startsBefore && !endsAfter {
		display.startLabel = start.In(zone).Format(layout)
	}
	display.spokenTimeLabel = timedLabel(start.In(zone), end.In(zone), startsBefore, endsAfter, layout+" MST", spokenClockRange)
	if lastsADayOrMore(start, end, zone) {
		// The grid draws a multi-day event as an all-day chip on each day, so it
		// names its whole range. It sorts between all-day and timed events.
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

func spokenRangeLayout(hourCycle int) string {
	return "Jan 2 " + components.ClockLayout(hourCycle) + " MST"
}

// lastsADayOrMore counts wall-clock days, so noon to noon across a
// daylight-saving change is one day though it lasts 23 or 25 hours.
func lastsADayOrMore(start, end time.Time, zone *time.Location) bool {
	return !end.Before(start.In(zone).AddDate(0, 0, 1))
}

func timedLabel(start, end time.Time, startsBefore, endsAfter bool, layout string, within func(start, end time.Time, layout string) string) string {
	switch {
	case startsBefore && endsAfter:
		return "Continues"
	case startsBefore:
		return "Until " + end.Format(layout)
	case endsAfter:
		return start.Format(layout) + " · continues"
	default:
		return within(start, end, layout)
	}
}

// clockRange names the half of the day of a 12-hour range once, at its end,
// when both times are in the same half.
func clockRange(start, end time.Time, layout string) string {
	if layout, ok := strings.CutSuffix(layout, " PM"); ok && start.Hour()/12 == end.Hour()/12 {
		return start.Format(layout) + " – " + end.Format(layout+" PM")
	}
	return start.Format(layout) + " – " + end.Format(layout)
}

// spokenClockRange keeps the zone beside each time, as it is read out.
func spokenClockRange(start, end time.Time, layout string) string {
	return start.Format(layout) + "–" + end.Format(layout)
}

func minuteOfDay(t time.Time) int { return t.Hour()*60 + t.Minute() }

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
