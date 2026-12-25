package calendar

import (
	"cmp"
	"slices"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// monthSlots is how many events a day of the month grid holds. A day with more
// shows one fewer and "+N more" in the last slot.
const monthSlots = 3

// monthBar is an event of several days, drawn once across the days of a week
// row it covers. first and last are the dates the bar covers in the row, and
// fromPrev and toNext say the event goes on past the row's edge.
type monthBar struct {
	shown            displayEvent
	col, span, lane  int
	first, last      components.Date
	fromPrev, toNext bool
}

// monthChip is an event of one day, in a slot of its day.
type monthChip struct {
	shown     displayEvent
	col, slot int
}

// monthDay is what a day of the grid shows beyond its chips and bars: the
// events it holds, which "+N more" lists, and those it leaves out.
type monthDay struct {
	events []displayEvent
	hidden []displayEvent
}

// monthWeek is the layout of one row of the grid. It depends only on the events
// and the period, so it is made when they change and not when the grid paints.
type monthWeek struct {
	bars  []monthBar
	chips []monthChip
	days  [7]monthDay
}

// segment is an event over a week row before it has a lane.
type segment struct {
	bar   monthBar
	order int
}

func occurrenceDays(event domaincalendar.Occurrence, zone *time.Location) (first, last components.Date) {
	if startDate, endDate, ok := event.Time().AllDay(); ok {
		return fromDomainDate(startDate), fromDomainDate(endDate).AddDays(-1)
	}
	start, end, _ := event.Time().Timed()
	first = components.DateOf(start.In(zone))
	last = components.DateOf(end.Add(-time.Nanosecond).In(zone))
	if compareDates(last, first) < 0 {
		last = first
	}
	return first, last
}

func daysBetween(from, to components.Date) int {
	return int(noonUTC(to).Sub(noonUTC(from)).Hours() / 24)
}

// layoutMonthWeek places the events of one row. An event over more than one day
// is a bar in the same lane on every day it covers, and the others fill the free
// slots of their day in order. A day that cannot show all of its events gives its
// last slot to "+N more", so no bar may sit in that lane on such a day.
func layoutMonthWeek(week [7]components.Date, agenda periodAgenda, zone *time.Location) monthWeek {
	row := monthRow{week: week, agenda: agenda}
	row.segments, row.singles = monthSegments(week, agenda, zone)
	laid, conflict := row.place(monthSlots)
	if conflict {
		laid, _ = row.place(monthSlots - 1)
	}
	return laid
}

// monthRow is a week row with its events sorted into bars and chips.
type monthRow struct {
	week     [7]components.Date
	agenda   periodAgenda
	segments []segment
	singles  [7][]displayEvent
}

func monthSegments(week [7]components.Date, agenda periodAgenda, zone *time.Location) ([]segment, [7][]displayEvent) {
	var segments []segment
	var singles [7][]displayEvent
	seen := map[string]bool{}
	for col, date := range week {
		for _, shown := range agenda.dayEvents(agenda.column(date)) {
			first, last := occurrenceDays(shown.event, zone)
			if first == last {
				singles[col] = append(singles[col], shown)
				continue
			}
			id := shown.key.calendarID + "/" + shown.key.eventID.Value()
			if seen[id] {
				continue
			}
			seen[id] = true
			from, to := max(daysBetween(week[0], first), 0), min(daysBetween(week[0], last), 6)
			segments = append(segments, segment{order: len(segments), bar: monthBar{
				shown: shown, col: from, span: to - from + 1, first: week[from], last: week[to],
				fromPrev: first != week[from], toNext: last != week[to],
			}})
		}
	}
	slices.SortStableFunc(segments, func(a, b segment) int {
		return cmp.Or(cmp.Compare(a.bar.col, b.bar.col), cmp.Compare(b.bar.span, a.bar.span), cmp.Compare(a.order, b.order))
	})
	return segments, singles
}

// placeMonthWeek gives each bar the lowest lane below lanes that is free on all
// of its days. A bar with none is left out of the row and counted as hidden on
// its days. conflict says a day that shows "+N more" has a bar in its last slot.
func (r monthRow) place(lanes int) (laid monthWeek, conflict bool) {
	var taken [7][monthSlots]bool
	visibleBar := map[string]bool{}
	for _, seg := range r.segments {
		lane := freeLane(taken, seg.bar, lanes)
		if lane < 0 {
			continue
		}
		seg.bar.lane = lane
		for col := seg.bar.col; col < seg.bar.col+seg.bar.span; col++ {
			taken[col][lane] = true
		}
		visibleBar[eventIdentity(seg.bar.shown)] = true
		laid.bars = append(laid.bars, seg.bar)
	}
	for col, date := range r.week {
		events := r.agenda.dayEvents(r.agenda.column(date))
		day := monthDay{events: events}
		singles := r.singles[col]
		// Every event of the day that is not a chip is a bar, shown or not.
		overflow := len(events) > monthSlots || len(events) > len(singles)+barsOn(laid.bars, col)
		free := make([]int, 0, monthSlots)
		for slot := range monthSlots {
			switch {
			case overflow && slot == monthSlots-1:
				conflict = conflict || taken[col][slot]
			case !taken[col][slot]:
				free = append(free, slot)
			}
		}
		shownChips := singles[:min(len(singles), len(free))]
		for i, shown := range shownChips {
			laid.chips = append(laid.chips, monthChip{shown: shown, col: col, slot: free[i]})
		}
		for _, shown := range events {
			if !visibleBar[eventIdentity(shown)] && !slices.ContainsFunc(shownChips, func(c displayEvent) bool { return c.key == shown.key }) {
				day.hidden = append(day.hidden, shown)
			}
		}
		laid.days[col] = day
	}
	return laid, conflict
}

func barsOn(bars []monthBar, col int) int {
	count := 0
	for _, bar := range bars {
		if col >= bar.col && col < bar.col+bar.span {
			count++
		}
	}
	return count
}

func freeLane(taken [7][monthSlots]bool, bar monthBar, lanes int) int {
	for lane := range lanes {
		free := true
		for col := bar.col; col < bar.col+bar.span; col++ {
			free = free && !taken[col][lane]
		}
		if free {
			return lane
		}
	}
	return -1
}

func eventIdentity(shown displayEvent) string {
	return shown.key.calendarID + "/" + shown.key.eventID.Value()
}
