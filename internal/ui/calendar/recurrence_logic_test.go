package calendar

import (
	"testing"
	"time"

	domaincalendar "einfach-mail/internal/domain/calendar"
)

// A Wednesday, the second of its weekday in January 2031 and the fifth of
// May 2032's Wednesdays.
var (
	secondWednesday = time.Date(2031, time.January, 8, 9, 0, 0, 0, time.UTC)
	fifthSaturday   = time.Date(2032, time.May, 29, 9, 0, 0, 0, time.UTC)
)

func TestWeekIndexNamesTheOccurrenceOfTheWeekdayInItsMonth(t *testing.T) {
	for day, want := range map[int]domaincalendar.RecurrenceWeekIndex{
		1: domaincalendar.WeekIndexFirst, 7: domaincalendar.WeekIndexFirst,
		8: domaincalendar.WeekIndexSecond, 14: domaincalendar.WeekIndexSecond,
		15: domaincalendar.WeekIndexThird, 21: domaincalendar.WeekIndexThird,
		22: domaincalendar.WeekIndexFourth, 28: domaincalendar.WeekIndexFourth,
		29: domaincalendar.WeekIndexLast, 31: domaincalendar.WeekIndexLast,
	} {
		if got := weekIndexOf(time.Date(2030, time.January, day, 0, 0, 0, 0, time.UTC)); got != want {
			t.Errorf("weekIndexOf(day %d) = %q, want %q", day, got, want)
		}
	}
}

func TestRepeatFormRoundTripsEveryPatternTheControlsExpress(t *testing.T) {
	for name, tc := range map[string]struct {
		start time.Time
		set   func(*repeatForm)
		want  string
	}{
		"daily": {secondWednesday, func(f *repeatForm) { f.choice, f.interval = repeatDaily, 3 }, "Every 3 days."},
		"weekly": {secondWednesday, func(f *repeatForm) {
			f.choice = repeatWeekly
			f.days[time.Friday] = true
		}, "Every week on Wed, Fri."},
		"monthly by date": {secondWednesday, func(f *repeatForm) { f.choice = repeatMonthly }, "Every month on day 8."},
		"monthly by weekday": {secondWednesday, func(f *repeatForm) {
			f.choice, f.monthly = repeatMonthly, repeatByWeekday
		}, "Every month on the second Wednesday."},
		"monthly by the last weekday": {fifthSaturday, func(f *repeatForm) {
			f.choice, f.monthly = repeatMonthly, repeatByWeekday
		}, "Every month on the last Saturday."},
		"yearly by date": {secondWednesday, func(f *repeatForm) { f.choice = repeatYearly }, "Every year on January 8."},
		"yearly by weekday": {secondWednesday, func(f *repeatForm) {
			f.choice, f.yearly = repeatYearly, repeatByWeekday
		}, "Every year on the second Wednesday of January."},
		"until a date": {secondWednesday, func(f *repeatForm) {
			f.choice, f.ends, f.endDate = repeatDaily, endsOnDay, time.Date(2031, time.January, 18, 0, 0, 0, 0, time.UTC)
		}, "Every day, until Saturday, January 18."},
		"a number of times": {secondWednesday, func(f *repeatForm) {
			f.choice, f.ends, f.count = repeatDaily, endsAfter, 4
		}, "Every day, 4 times."},
	} {
		t.Run(name, func(t *testing.T) {
			form := newRepeatForm(tc.start, time.Monday)
			tc.set(&form)
			if got := form.summary(tc.start); got != tc.want {
				t.Errorf("summary = %q, want %q", got, tc.want)
			}
			recurrence, draftErr := form.recurrence(tc.start, "Europe/Berlin")
			if draftErr != draftOK {
				t.Fatalf("recurrence refused: %v", draftErr)
			}
			loaded, expressible := repeatFormOf(recurrence, tc.start, "Europe/Berlin", time.Monday)
			if !expressible || loaded != form {
				t.Errorf("a loaded series differs from the form that made it: expressible %v\n got %+v\nwant %+v", expressible, loaded, form)
			}
		})
	}
}

func TestRepeatFormOfRefusesARecurrenceTheControlsCannotRewrite(t *testing.T) {
	start := secondWednesday
	startDate := domaincalendar.DateOf(start)
	pattern, err := domaincalendar.NewRelativeMonthlyRecurrencePattern(
		1, domaincalendar.WeekIndexThird, []time.Weekday{time.Wednesday}) // the form would say the second
	if err != nil {
		t.Fatal(err)
	}
	span, err := domaincalendar.NewNoEndRecurrenceRange(startDate, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	recurrence, err := domaincalendar.NewRecurrence(pattern, span)
	if err != nil {
		t.Fatal(err)
	}
	if _, expressible := repeatFormOf(recurrence, start, "UTC", time.Monday); expressible {
		t.Fatal("a recurrence on another weekday of the month was treated as editable")
	}
}
