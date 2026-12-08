package calendar_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared/redacttest"
)

func TestRecurrencePatternConstructorsValidateBounds(t *testing.T) {
	t.Parallel()
	monday := []time.Weekday{time.Monday}
	tests := []struct {
		name string
		make func() (calendar.RecurrencePattern, error)
		ok   bool
	}{
		{"daily min interval", func() (calendar.RecurrencePattern, error) { return calendar.NewDailyRecurrencePattern(1) }, true},
		{"daily max interval", func() (calendar.RecurrencePattern, error) { return calendar.NewDailyRecurrencePattern(999) }, true},
		{"daily zero interval", func() (calendar.RecurrencePattern, error) { return calendar.NewDailyRecurrencePattern(0) }, false},
		{"daily interval 1000", func() (calendar.RecurrencePattern, error) { return calendar.NewDailyRecurrencePattern(1000) }, false},
		{"weekly", func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(2, monday, time.Sunday)
		}, true},
		{"weekly without days", func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(1, nil, time.Sunday)
		}, false},
		{"weekly invalid day", func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(1, []time.Weekday{7}, time.Sunday)
		}, false},
		{"weekly negative day", func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(1, []time.Weekday{-1, time.Monday}, time.Sunday)
		}, false},
		{"weekly invalid first day", func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(1, monday, 7)
		}, false},
		{"absolute monthly day 31", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteMonthlyRecurrencePattern(1, 31)
		}, true},
		{"absolute monthly day 32", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteMonthlyRecurrencePattern(1, 32)
		}, false},
		{"absolute monthly day 0", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteMonthlyRecurrencePattern(1, 0)
		}, false},
		{"relative monthly", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeMonthlyRecurrencePattern(1, calendar.WeekIndexLast, monday)
		}, true},
		{"relative monthly unknown index", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeMonthlyRecurrencePattern(1, "fifth", monday)
		}, false},
		{"relative monthly without days", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeMonthlyRecurrencePattern(1, calendar.WeekIndexFirst, nil)
		}, false},
		{"absolute yearly leap day", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteYearlyRecurrencePattern(1, 2, 29)
		}, true},
		{"absolute yearly february 30", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteYearlyRecurrencePattern(1, 2, 30)
		}, false},
		{"absolute yearly april 31", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteYearlyRecurrencePattern(1, 4, 31)
		}, false},
		{"absolute yearly month 13", func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteYearlyRecurrencePattern(1, 13, 1)
		}, false},
		{"relative yearly", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeYearlyRecurrencePattern(1, 11, calendar.WeekIndexFourth, []time.Weekday{time.Thursday})
		}, true},
		{"relative yearly month 0", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeYearlyRecurrencePattern(1, 0, calendar.WeekIndexFourth, monday)
		}, false},
		{"relative yearly unknown index", func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeYearlyRecurrencePattern(1, 1, "", monday)
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			pattern, err := test.make()
			switch {
			case test.ok && (err != nil || pattern.IsZero()):
				t.Fatalf("error = %v, zero = %v", err, pattern.IsZero())
			case !test.ok && !errors.Is(err, calendar.ErrInvalidRecurrence):
				t.Fatalf("error = %v, want ErrInvalidRecurrence", err)
			}
		})
	}
}

func TestWeeklyPatternSortsDeduplicatesAndDefendsItsDays(t *testing.T) {
	t.Parallel()
	input := []time.Weekday{time.Friday, time.Monday, time.Friday, time.Wednesday}
	pattern, err := calendar.NewWeeklyRecurrencePattern(1, input, time.Monday)
	if err != nil {
		t.Fatal(err)
	}
	want := []time.Weekday{time.Monday, time.Wednesday, time.Friday}
	if got := pattern.DaysOfWeek(); !slices.Equal(got, want) {
		t.Fatalf("DaysOfWeek() = %v, want %v", got, want)
	}
	if input[0] != time.Friday {
		t.Error("the constructor sorted the caller's slice")
	}
	pattern.DaysOfWeek()[0] = time.Saturday
	if pattern.DaysOfWeek()[0] != time.Monday {
		t.Error("DaysOfWeek() exposed the pattern's own slice")
	}
	if pattern.Type() != calendar.RecurrenceWeekly || pattern.Interval() != 1 || pattern.FirstDayOfWeek() != time.Monday {
		t.Errorf("pattern = %v %d %v", pattern.Type(), pattern.Interval(), pattern.FirstDayOfWeek())
	}
}

func TestRecurrencePatternAccessorsAndEquality(t *testing.T) {
	t.Parallel()
	yearly, err := calendar.NewAbsoluteYearlyRecurrencePattern(3, 2, 29)
	if err != nil {
		t.Fatal(err)
	}
	if yearly.Month() != 2 || yearly.DayOfMonth() != 29 || yearly.Interval() != 3 {
		t.Errorf("yearly = %d/%d every %d", yearly.Month(), yearly.DayOfMonth(), yearly.Interval())
	}
	relative, err := calendar.NewRelativeMonthlyRecurrencePattern(1, calendar.WeekIndexSecond, []time.Weekday{time.Tuesday})
	if err != nil {
		t.Fatal(err)
	}
	if relative.Index() != calendar.WeekIndexSecond {
		t.Errorf("Index() = %q", relative.Index())
	}
	again, _ := calendar.NewAbsoluteYearlyRecurrencePattern(3, 2, 29)
	other, _ := calendar.NewAbsoluteYearlyRecurrencePattern(3, 2, 28)
	if !yearly.Equal(again) || yearly.Equal(other) || yearly.Equal(relative) {
		t.Error("Equal() must compare every pattern field")
	}
}

func TestRecurrenceRangeConstructorsValidateDatesCountsAndZones(t *testing.T) {
	t.Parallel()
	start, end := date(t, 2030, time.January, 7), date(t, 2030, time.February, 7)
	tests := []struct {
		name string
		make func() (calendar.RecurrenceRange, error)
		ok   bool
	}{
		{"no end", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, "Europe/Berlin")
		}, true},
		{"windows zone with spaces", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, "W. Europe Standard Time")
		}, true},
		{"zero start date", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(calendar.Date{}, "UTC")
		}, false},
		{"empty zone", func() (calendar.RecurrenceRange, error) { return calendar.NewNoEndRecurrenceRange(start, "") }, false},
		{"leading space", func() (calendar.RecurrenceRange, error) { return calendar.NewNoEndRecurrenceRange(start, " UTC") }, false},
		{"trailing space", func() (calendar.RecurrenceRange, error) { return calendar.NewNoEndRecurrenceRange(start, "UTC ") }, false},
		{"tab inside", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, "Pacific\tTime")
		}, false},
		{"newline inside", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, "Pacific\nTime")
		}, false},
		{"no-break space inside", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, "Pacific Time")
		}, false},
		{"control character", func() (calendar.RecurrenceRange, error) { return calendar.NewNoEndRecurrenceRange(start, "UTC\x00") }, false},
		{"oversized zone", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, strings.Repeat("z", 256))
		}, false},
		{"max-size zone", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNoEndRecurrenceRange(start, strings.Repeat("z", 255))
		}, true},
		{"end date", func() (calendar.RecurrenceRange, error) { return calendar.NewEndDateRecurrenceRange(start, end, "UTC") }, true},
		{"end date on start", func() (calendar.RecurrenceRange, error) {
			return calendar.NewEndDateRecurrenceRange(start, start, "UTC")
		}, true},
		{"end date before start", func() (calendar.RecurrenceRange, error) {
			return calendar.NewEndDateRecurrenceRange(end, start, "UTC")
		}, false},
		{"end date zero start", func() (calendar.RecurrenceRange, error) {
			return calendar.NewEndDateRecurrenceRange(calendar.Date{}, end, "UTC")
		}, false},
		{"numbered 1", func() (calendar.RecurrenceRange, error) { return calendar.NewNumberedRecurrenceRange(start, 1, "UTC") }, true},
		{"numbered 999", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNumberedRecurrenceRange(start, 999, "UTC")
		}, true},
		{"numbered 0", func() (calendar.RecurrenceRange, error) { return calendar.NewNumberedRecurrenceRange(start, 0, "UTC") }, false},
		{"numbered 1000", func() (calendar.RecurrenceRange, error) {
			return calendar.NewNumberedRecurrenceRange(start, 1000, "UTC")
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			span, err := test.make()
			switch {
			case test.ok && (err != nil || span.IsZero()):
				t.Fatalf("error = %v, zero = %v", err, span.IsZero())
			case !test.ok && !errors.Is(err, calendar.ErrInvalidRecurrence):
				t.Fatalf("error = %v, want ErrInvalidRecurrence", err)
			}
		})
	}
}

func TestRecurrenceRangeAccessorsReportOnlyTheirOwnEnd(t *testing.T) {
	t.Parallel()
	start, end := date(t, 2030, time.January, 7), date(t, 2030, time.February, 7)
	endDate, _ := calendar.NewEndDateRecurrenceRange(start, end, "Europe/Berlin")
	numbered, _ := calendar.NewNumberedRecurrenceRange(start, 5, "Europe/Berlin")
	noEnd, _ := calendar.NewNoEndRecurrenceRange(start, "Europe/Berlin")

	if got, ok := endDate.EndDate(); !ok || got != end || endDate.Type() != calendar.RecurrenceRangeEndDate {
		t.Errorf("EndDate() = %v, %v", got, ok)
	}
	if _, ok := endDate.Occurrences(); ok {
		t.Error("an end-date range reported an occurrence count")
	}
	if got, ok := numbered.Occurrences(); !ok || got != 5 || numbered.Type() != calendar.RecurrenceRangeNumbered {
		t.Errorf("Occurrences() = %d, %v", got, ok)
	}
	if _, ok := numbered.EndDate(); ok {
		t.Error("a numbered range reported an end date")
	}
	if _, ok := noEnd.EndDate(); ok || noEnd.Type() != calendar.RecurrenceRangeNoEnd {
		t.Error("a no-end range reported an end date")
	}
	if noEnd.StartDate() != start || noEnd.TimeZone() != "Europe/Berlin" {
		t.Errorf("start = %v zone = %q", noEnd.StartDate(), noEnd.TimeZone())
	}
	if noEnd.Equal(numbered) || !noEnd.Equal(noEnd) {
		t.Error("Equal() must compare the whole range")
	}
}

func TestNewRecurrenceRejectsZeroParts(t *testing.T) {
	t.Parallel()
	pattern, _ := calendar.NewDailyRecurrencePattern(1)
	span, _ := calendar.NewNoEndRecurrenceRange(date(t, 2030, time.January, 7), "UTC")
	for name, parts := range map[string][2]any{
		"zero pattern": {calendar.RecurrencePattern{}, span},
		"zero range":   {pattern, calendar.RecurrenceRange{}},
	} {
		if _, err := calendar.NewRecurrence(parts[0].(calendar.RecurrencePattern), parts[1].(calendar.RecurrenceRange)); !errors.Is(err, calendar.ErrInvalidRecurrence) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	recurrence, err := calendar.NewRecurrence(pattern, span)
	if err != nil {
		t.Fatal(err)
	}
	if recurrence.IsZero() || !recurrence.Pattern().Equal(pattern) || !recurrence.Range().Equal(span) || !recurrence.Equal(recurrence) {
		t.Error("recurrence lost its parts")
	}
	if !(calendar.Recurrence{}).IsZero() {
		t.Error("the zero recurrence must report IsZero")
	}
}

func TestRecurrenceValuesHideTheirContentsInFormatting(t *testing.T) {
	t.Parallel()
	pattern, _ := calendar.NewWeeklyRecurrencePattern(7, []time.Weekday{time.Friday}, time.Monday)
	span, _ := calendar.NewNumberedRecurrenceRange(date(t, 2031, time.March, 5), 42, "Synthetic/Zone Name")
	recurrence, _ := calendar.NewRecurrence(pattern, span)
	markers := []string{"2031", "Synthetic", "Zone", "weekly", "Friday", "42", "daily"}
	for _, value := range []any{pattern, span, recurrence} {
		redacttest.AssertHides(t, value, markers...)
	}
}

func TestRecurrenceMatchesConfirmedTreatsAWindowsZoneAsItsIANAName(t *testing.T) {
	t.Parallel()
	start := date(t, 2030, time.January, 7)
	berlin := weeklyRecurrence(t, start, "Europe/Berlin")
	windows := weeklyRecurrence(t, start, "W. Europe Standard Time")
	if berlin.Equal(windows) || windows.Equal(berlin) {
		t.Error("Equal must keep comparing the zone exactly")
	}
	if !berlin.MatchesConfirmed(windows) || !windows.MatchesConfirmed(berlin) || !berlin.MatchesConfirmed(berlin) {
		t.Error("an IANA zone and its Windows ID must match once confirmed")
	}
	pattern, _ := calendar.NewDailyRecurrencePattern(1)
	daily, _ := calendar.NewRecurrence(pattern, berlin.Range())
	endDate, _ := calendar.NewEndDateRecurrenceRange(start, date(t, 2030, time.February, 7), "Europe/Berlin")
	numbered, _ := calendar.NewNumberedRecurrenceRange(start, 4, "Europe/Berlin")
	ends, _ := calendar.NewRecurrence(berlin.Pattern(), endDate)
	counted, _ := calendar.NewRecurrence(berlin.Pattern(), numbered)
	for name, other := range map[string]calendar.Recurrence{
		"other pattern":    daily,
		"other start date": weeklyRecurrence(t, date(t, 2030, time.January, 14), "W. Europe Standard Time"),
		"other zone":       weeklyRecurrence(t, start, "Eastern Standard Time"),
		"other range kind": ends,
		"other count":      counted,
	} {
		if berlin.MatchesConfirmed(other) {
			t.Errorf("%s must not match", name)
		}
	}
	if ends.MatchesConfirmed(counted) {
		t.Error("an end date and an occurrence count must not match")
	}
}
