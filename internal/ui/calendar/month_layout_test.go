package calendar

import (
	"fmt"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// monthCase lays out the weeks of one month for the given events.
type monthCase struct {
	zone   *time.Location
	period CalendarPeriod
	weeks  []monthWeek
	grid   monthGrid
	events []domaincalendar.Occurrence
}

func newMonthCase(t *testing.T, zone *time.Location, month components.Date, build func(view domaincalendar.ViewReference) []domaincalendar.Occurrence) monthCase {
	t.Helper()
	period := periodForZone(PeriodMonth, applicationtest.AccountID("calendar"), month, zone, time.Monday)
	events := build(period.View())
	agenda := buildPeriodAgenda(events, period, month, 24)
	grid := fittedMonthGrid(period.Start(), period.FirstWeekday())
	laid := monthCase{zone: zone, period: period, grid: grid, events: events}
	for _, week := range grid.weeks {
		laid.weeks = append(laid.weeks, layoutMonthWeek(week, agenda, zone))
	}
	return laid
}

// requireEveryEventReachable fails when a day of the month holds an event that
// is neither drawn nor in its "+N more" list, or one that is both.
func (c monthCase) requireEveryEventReachable(t *testing.T) {
	t.Helper()
	for w, week := range c.weeks {
		for col, day := range week.days {
			date := c.grid.weeks[w][col]
			if !c.grid.inMonth(date) {
				continue
			}
			drawn := map[string]int{}
			for _, bar := range week.bars {
				if col >= bar.col && col < bar.col+bar.span {
					drawn[eventIdentity(bar.shown)]++
				}
			}
			for _, chip := range week.chips {
				if chip.col == col {
					drawn[eventIdentity(chip.shown)]++
				}
			}
			for _, shown := range day.hidden {
				drawn[eventIdentity(shown)]++
			}
			for _, shown := range day.events {
				if drawn[eventIdentity(shown)] != 1 {
					t.Errorf("%s: %s is placed %d times, want once", dateKey(date), shown.key.eventID.Value(), drawn[eventIdentity(shown)])
				}
			}
			if len(drawn) != len(day.events) {
				t.Errorf("%s: %d events placed for %d events", dateKey(date), len(drawn), len(day.events))
			}
		}
	}
}

func (c monthCase) barsOf(subject string) []monthBar {
	var bars []monthBar
	for _, week := range c.weeks {
		for _, bar := range week.bars {
			if eventSubject(bar.shown.event) == subject {
				bars = append(bars, bar)
			}
		}
	}
	return bars
}

func TestMonthBarsCoverExactlyTheDaysOfAnEvent(t *testing.T) {
	newYork := mustZone(t, "America/New_York")
	at := func(zone *time.Location, month time.Month, day, hour, minute int) time.Time {
		return time.Date(2030, month, day, hour, minute, 0, 0, zone).UTC()
	}
	tests := []struct {
		name        string
		zone        *time.Location
		month       components.Date
		start, end  time.Time
		allDay      bool
		wantBars    []string // col and span of each bar, in order of the weeks
		wantChipDay []int    // days of the month that draw a chip instead
	}{
		{
			name: "all-day event ends the day before its exclusive end", zone: time.UTC, month: date(2030, time.January, 1),
			start: at(time.UTC, time.January, 8, 0, 0), end: at(time.UTC, time.January, 10, 0, 0), allDay: true,
			wantBars: []string{"1+2"},
		},
		{
			name: "one all-day day is a chip", zone: time.UTC, month: date(2030, time.January, 1),
			start: at(time.UTC, time.January, 8, 0, 0), end: at(time.UTC, time.January, 9, 0, 0), allDay: true,
			wantChipDay: []int{8},
		},
		{
			name: "an event over midnight is one bar", zone: time.UTC, month: date(2030, time.January, 1),
			start: at(time.UTC, time.January, 8, 22, 0), end: at(time.UTC, time.January, 9, 2, 0),
			wantBars: []string{"1+2"},
		},
		{
			name: "an event ending at midnight stays on its day", zone: time.UTC, month: date(2030, time.January, 1),
			start: at(time.UTC, time.January, 8, 22, 0), end: at(time.UTC, time.January, 9, 0, 0),
			wantChipDay: []int{8},
		},
		{
			name: "a week border cuts the bar in two", zone: time.UTC, month: date(2030, time.January, 1),
			start: at(time.UTC, time.January, 10, 9, 0), end: at(time.UTC, time.January, 15, 17, 0),
			wantBars: []string{"3+4", "0+2"},
		},
		{
			name: "spring forward keeps a day on the wall clock", zone: newYork, month: date(2030, time.March, 1),
			start: at(newYork, time.March, 9, 12, 0), end: at(newYork, time.March, 10, 12, 0),
			wantBars: []string{"5+2"},
		},
		{
			name: "fall back has two days when 24.5 hours cross midnight", zone: newYork, month: date(2030, time.November, 1),
			start: at(newYork, time.November, 2, 12, 0), end: at(newYork, time.November, 3, 11, 30),
			wantBars: []string{"5+2"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newMonthCase(t, tc.zone, tc.month, func(view domaincalendar.ViewReference) []domaincalendar.Occurrence {
				if tc.allDay {
					return []domaincalendar.Occurrence{allDayOccurrence(t, view, "e1", "Synthetic event", tc.start, tc.end)}
				}
				return []domaincalendar.Occurrence{applicationtest.Occurrence(view, "e1", "Synthetic event", tc.start, tc.end)}
			})
			var got []string
			for _, bar := range c.barsOf("Synthetic event") {
				got = append(got, fmt.Sprintf("%d+%d", bar.col, bar.span))
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.wantBars) {
				t.Errorf("bars = %v, want %v", got, tc.wantBars)
			}
			var chips []int
			for w, week := range c.weeks {
				for _, chip := range week.chips {
					chips = append(chips, c.grid.weeks[w][chip.col].Day)
				}
			}
			if fmt.Sprint(chips) != fmt.Sprint(tc.wantChipDay) {
				t.Errorf("chips on days %v, want %v", chips, tc.wantChipDay)
			}
			c.requireEveryEventReachable(t)
		})
	}
}

func TestMonthBarRunsThroughTheShadedDaysOfNeighborMonths(t *testing.T) {
	c := newMonthCase(t, time.UTC, date(2030, time.January, 1), func(view domaincalendar.ViewReference) []domaincalendar.Occurrence {
		start := time.Date(2029, time.December, 29, 0, 0, 0, 0, time.UTC)
		return []domaincalendar.Occurrence{
			allDayOccurrence(t, view, "freeze", "Synthetic freeze", start, start.AddDate(0, 0, 5)),
			allDayOccurrence(t, view, "release", "Synthetic release", time.Date(2030, time.January, 31, 0, 0, 0, 0, time.UTC), time.Date(2030, time.February, 6, 0, 0, 0, 0, time.UTC)),
		}
	})
	// January 2030 starts on a Tuesday, so the first row begins on Monday, December 31.
	first := c.barsOf("Synthetic freeze")
	if len(first) != 1 || first[0].col != 0 || first[0].span != 3 || !first[0].fromPrev || first[0].toNext {
		t.Fatalf("freeze bars = %d, want one from the row's start over Dec 31 to Jan 2, continuing from before", len(first))
	}
	if got := first[0].shown.key.date; got != date(2030, time.January, 1) {
		t.Errorf("the freeze bar is keyed to %v, want the first day of the shown month", got)
	}
	release := c.barsOf("Synthetic release")
	if len(release) != 1 || release[0].span != 4 || !release[0].toNext || release[0].fromPrev {
		t.Fatalf("release bars = %d, want one that goes on past the last row", len(release))
	}
}

func TestMonthDayShowsThreeEventsOrTwoAndMore(t *testing.T) {
	tests := []struct {
		name       string
		events     int
		bars       int
		wantChips  int
		wantHidden int
	}{
		{name: "three chips fit", events: 3, wantChips: 3},
		{name: "four chips become two and more", events: 4, wantChips: 2, wantHidden: 2},
		{name: "a bar takes a slot", events: 2, bars: 1, wantChips: 2},
		{name: "a bar and three chips", events: 3, bars: 1, wantChips: 1, wantHidden: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newMonthCase(t, time.UTC, date(2030, time.January, 1), func(view domaincalendar.ViewReference) []domaincalendar.Occurrence {
				day := time.Date(2030, time.January, 9, 0, 0, 0, 0, time.UTC)
				var events []domaincalendar.Occurrence
				for i := range tc.events {
					start := day.Add(time.Duration(9+i) * time.Hour)
					events = append(events, applicationtest.Occurrence(view, fmt.Sprintf("c%d", i), fmt.Sprintf("Chip %d", i), start, start.Add(time.Hour)))
				}
				for i := range tc.bars {
					events = append(events, allDayOccurrence(t, view, fmt.Sprintf("b%d", i), "Bar", day.Add(-24*time.Hour), day.Add(48*time.Hour)))
				}
				return events
			})
			week := c.weeks[1] // January 7 to 13
			col := 2
			chips := 0
			for _, chip := range week.chips {
				if chip.col == col {
					chips++
				}
			}
			if chips != tc.wantChips || len(week.days[col].hidden) != tc.wantHidden {
				t.Errorf("chips = %d, hidden = %d; want %d and %d", chips, len(week.days[col].hidden), tc.wantChips, tc.wantHidden)
			}
			c.requireEveryEventReachable(t)
		})
	}
}

func TestMonthMoreNeverSitsUnderABarInItsLane(t *testing.T) {
	// Three bars cross the day and a fourth event does not fit, so the last slot
	// belongs to "+N more" and the bars stay in the two lanes above it.
	c := newMonthCase(t, time.UTC, date(2030, time.January, 1), func(view domaincalendar.ViewReference) []domaincalendar.Occurrence {
		day := time.Date(2030, time.January, 9, 0, 0, 0, 0, time.UTC)
		var events []domaincalendar.Occurrence
		for i := range 3 {
			events = append(events, allDayOccurrence(t, view, fmt.Sprintf("b%d", i), fmt.Sprintf("Bar %d", i), day.Add(-24*time.Hour), day.Add(48*time.Hour)))
		}
		return append(events, applicationtest.Occurrence(view, "c", "Chip", day.Add(9*time.Hour), day.Add(10*time.Hour)))
	})
	for _, bar := range c.weeks[1].bars {
		if bar.lane >= monthSlots-1 {
			t.Errorf("bar %s sits in lane %d, the one of +N more", bar.shown.key.eventID.Value(), bar.lane)
		}
	}
	if got := len(c.weeks[1].days[2].hidden); got != 2 {
		t.Errorf("hidden = %d, want the third bar and the chip", got)
	}
	c.requireEveryEventReachable(t)
}
