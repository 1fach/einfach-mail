package calendar

import (
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	"einfach-mail/internal/ui/components"
)

func newPeriod(t *testing.T, kind PeriodKind, on components.Date, zone *time.Location, first time.Weekday) CalendarPeriod {
	t.Helper()
	return periodForZone(kind, applicationtest.AccountID("calendar"), on, zone, first)
}

func TestPeriodsStartAndLastByKind(t *testing.T) {
	t.Parallel()
	wednesday := date(2030, time.January, 9)
	saturday := date(2030, time.January, 12)
	cases := []struct {
		name        string
		kind        PeriodKind
		on          components.Date
		first       time.Weekday
		start, last components.Date
		days        int
	}{
		{"day", PeriodDay, wednesday, time.Monday, wednesday, wednesday, 1},
		{"work week", PeriodWorkWeek, wednesday, time.Monday, date(2030, time.January, 7), date(2030, time.January, 11), 5},
		{"work week of a sunday-first region", PeriodWorkWeek, wednesday, time.Sunday, date(2030, time.January, 7), date(2030, time.January, 11), 5},
		{"work week on a saturday is the one just ended", PeriodWorkWeek, saturday, time.Monday, date(2030, time.January, 7), date(2030, time.January, 11), 5},
		{"work week on a sunday is the one just ended", PeriodWorkWeek, date(2030, time.January, 13), time.Monday, date(2030, time.January, 7), date(2030, time.January, 11), 5},
		{"week from monday", PeriodWeek, wednesday, time.Monday, date(2030, time.January, 7), date(2030, time.January, 13), 7},
		{"week from sunday", PeriodWeek, wednesday, time.Sunday, date(2030, time.January, 6), date(2030, time.January, 12), 7},
		{"thirty-one-day month", PeriodMonth, wednesday, time.Monday, date(2030, time.January, 1), date(2030, time.January, 31), 31},
		{"february", PeriodMonth, date(2030, time.February, 14), time.Monday, date(2030, time.February, 1), date(2030, time.February, 28), 28},
		{"leap february", PeriodMonth, date(2028, time.February, 29), time.Monday, date(2028, time.February, 1), date(2028, time.February, 29), 29},
		{"thirty-day month", PeriodMonth, date(2030, time.April, 30), time.Monday, date(2030, time.April, 1), date(2030, time.April, 30), 30},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			period := newPeriod(t, tc.kind, tc.on, time.UTC, tc.first)
			if period.Kind() != tc.kind || period.Start() != tc.start || period.Last() != tc.last {
				t.Fatalf("period = %v %v..%v, want %v %v..%v", period.Kind(), period.Start(), period.Last(), tc.kind, tc.start, tc.last)
			}
			days := period.Days()
			if len(days) != tc.days || days[0] != tc.start || days[len(days)-1] != tc.last {
				t.Fatalf("Days() = %d days %v..%v, want %d", len(days), days[0], days[len(days)-1], tc.days)
			}
			if !period.Contains(tc.start) || !period.Contains(tc.last) ||
				period.Contains(tc.start.AddDays(-1)) || period.Contains(tc.last.AddDays(1)) {
				t.Fatal("Contains does not match the first and last days")
			}
			wantEnd := localMidnight(tc.last.AddDays(1), time.UTC)
			if r := period.View().Range(); !r.Start().Equal(localMidnight(tc.start, time.UTC)) || !r.End().Equal(wantEnd) {
				t.Fatalf("view range = %v..%v, want %v..%v", r.Start(), r.End(), tc.start, wantEnd)
			}
		})
	}
}

// The view range is local midnights in the zone, so a period across a
// daylight-saving change is an hour shorter or longer than whole days.
func TestPeriodViewsSpanDaylightSavingChanges(t *testing.T) {
	t.Parallel()
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("time zone data unavailable: %v", err)
	}
	cases := []struct {
		name  string
		kind  PeriodKind
		on    components.Date
		hours int
	}{
		{"spring forward day", PeriodDay, date(2030, time.March, 10), 23},
		{"spring forward week", PeriodWeek, date(2030, time.March, 6), 7*24 - 1},
		{"spring forward month", PeriodMonth, date(2030, time.March, 20), 31*24 - 1},
		{"fall back day", PeriodDay, date(2030, time.November, 3), 25},
		{"fall back week", PeriodWeek, date(2030, time.November, 1), 7*24 + 1},
		{"fall back month", PeriodMonth, date(2030, time.November, 20), 30*24 + 1},
		{"work week without a change", PeriodWorkWeek, date(2030, time.November, 6), 5 * 24},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			period := newPeriod(t, tc.kind, tc.on, zone, time.Monday)
			r := period.View().Range()
			if got := r.End().Sub(r.Start()); got != time.Duration(tc.hours)*time.Hour {
				t.Fatalf("range length = %v, want %dh", got, tc.hours)
			}
			if got, want := len(period.Days()), tc.kind.length(period.Start()); got != want {
				t.Fatalf("Days() = %d, want %d", got, want)
			}
		})
	}
}

func TestShiftMovesByPeriodsAndClampsMonths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		kind  PeriodKind
		from  components.Date
		count int
		want  components.Date
	}{
		{"next day", PeriodDay, date(2030, time.January, 31), 1, date(2030, time.February, 1)},
		{"previous day", PeriodDay, date(2030, time.March, 1), -1, date(2030, time.February, 28)},
		{"next work week keeps the weekday", PeriodWorkWeek, date(2030, time.January, 9), 1, date(2030, time.January, 16)},
		{"previous work week from a saturday", PeriodWorkWeek, date(2030, time.January, 12), -1, date(2030, time.January, 5)},
		{"next week", PeriodWeek, date(2030, time.December, 30), 1, date(2031, time.January, 6)},
		{"next month clamps to the last day", PeriodMonth, date(2030, time.January, 31), 1, date(2030, time.February, 28)},
		{"next month into a leap february", PeriodMonth, date(2028, time.January, 31), 1, date(2028, time.February, 29)},
		{"previous month clamps", PeriodMonth, date(2030, time.March, 31), -1, date(2030, time.February, 28)},
		{"next month across the year", PeriodMonth, date(2030, time.December, 15), 1, date(2031, time.January, 15)},
		{"previous month across the year", PeriodMonth, date(2030, time.January, 15), -1, date(2029, time.December, 15)},
		{"several months", PeriodMonth, date(2030, time.January, 30), 13, date(2031, time.February, 28)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.kind.shift(tc.from, tc.count); got != tc.want {
				t.Fatalf("shift(%v, %d) = %v, want %v", tc.from, tc.count, got, tc.want)
			}
		})
	}
}

func TestOfKindKeepsTheDateAndRejectsMisalignedStarts(t *testing.T) {
	t.Parallel()
	week := newPeriod(t, PeriodWeek, date(2030, time.January, 9), time.UTC, time.Monday)
	for kind, want := range map[PeriodKind]components.Date{
		PeriodDay:      date(2030, time.January, 9),
		PeriodWorkWeek: date(2030, time.January, 7),
		PeriodWeek:     date(2030, time.January, 7),
		PeriodMonth:    date(2030, time.January, 1),
	} {
		got, ok := week.OfKind(kind, date(2030, time.January, 9))
		if !ok || got.Kind() != kind || got.Start() != want {
			t.Fatalf("OfKind(%v) = %v %v, %v; want start %v", kind, got.Kind(), got.Start(), ok, want)
		}
		if got.ZoneLabel() != week.ZoneLabel() || got.FirstWeekday() != week.FirstWeekday() {
			t.Fatalf("OfKind(%v) changed the zone or first weekday", kind)
		}
	}
	if _, ok := week.WithStart(date(2030, time.January, 8)); ok {
		t.Fatal("WithStart accepted a Tuesday for a Monday week")
	}
	month, _ := week.OfKind(PeriodMonth, date(2030, time.January, 9))
	if _, ok := month.WithStart(date(2030, time.January, 2)); ok {
		t.Fatal("WithStart accepted the second day of a month")
	}
	workWeek, _ := week.OfKind(PeriodWorkWeek, date(2030, time.January, 9))
	if _, ok := workWeek.WithStart(date(2030, time.January, 6)); ok {
		t.Fatal("WithStart accepted a Sunday for a work week")
	}
}

func TestFittedMonthGridHasOnlyTheWeeksTheMonthNeeds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		month components.Date
		first time.Weekday
		rows  int
	}{
		{"february starting on a friday, monday first", date(2030, time.February, 1), time.Monday, 5},
		{"february starting on a sunday, monday first", date(2026, time.February, 1), time.Monday, 5},
		{"february starting on a sunday, sunday first", date(2026, time.February, 1), time.Sunday, 4},
		{"december ending on a tuesday, monday first", date(2030, time.December, 1), time.Monday, 6},
		{"june ending on a sunday, sunday first", date(2030, time.June, 1), time.Sunday, 6},
		{"january", date(2030, time.January, 1), time.Monday, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			grid := fittedMonthGrid(tc.month, tc.first)
			if len(grid.weeks) != tc.rows {
				t.Fatalf("%d rows, want %d", len(grid.weeks), tc.rows)
			}
			first, last := grid.weeks[0][0], grid.weeks[len(grid.weeks)-1][6]
			if weekday(first) != tc.first {
				t.Fatalf("grid starts on a %v, want %v", weekday(first), tc.first)
			}
			if compareDates(first, tc.month) > 0 || compareDates(first, tc.month.AddDays(-6)) < 0 {
				t.Fatalf("grid starts on %v, more than a week before the month", first)
			}
			monthEnd := tc.month.AddDays(daysInMonth(tc.month) - 1)
			if compareDates(last, monthEnd) < 0 || compareDates(last, monthEnd.AddDays(6)) > 0 {
				t.Fatalf("grid ends on %v, not within a week after the month's end %v", last, monthEnd)
			}
		})
	}
}
