package calendar

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// These tests cover days that start at 01:00, or have 00:00 twice, because the
// clock changes at midnight. The model steps through real instants five minutes
// at a time. Every offset of the zones below is a multiple of 15 minutes, so it
// meets each clock change.

var (
	// midnightZones change the clock at midnight.
	midnightZones = []string{"America/Santiago", "America/Havana", "Asia/Beirut", "America/Asuncion"}
	// otherZones change it at another hour, or by other than an hour.
	otherZones = []string{"UTC", "America/New_York", "Europe/Berlin", "Australia/Lord_Howe", "Pacific/Chatham"}
)

const modelStep = 5 * time.Minute

// firstInstantOnOrAfter is the model of the start of a day: the first instant
// whose local date is date or later.
func firstInstantOnOrAfter(day components.Date, zone *time.Location) time.Time {
	at := time.Date(day.Year, day.Month, day.Day, 0, 0, 0, 0, time.UTC).Add(-15 * time.Hour)
	for compareDates(components.DateOf(at.In(zone)), day) < 0 {
		at = at.Add(modelStep)
	}
	return at
}

// localDaysOf is the model of the days an event covers: the local date of each
// instant from its start up to, not including, its end.
func localDaysOf(start, end time.Time, zone *time.Location) map[components.Date]bool {
	days := map[components.Date]bool{}
	for at := start; at.Before(end); at = at.Add(modelStep) {
		days[components.DateOf(at.In(zone))] = true
	}
	return days
}

// testYears are the years of the clock changes. Paraguay changed its clock
// at midnight until 2024, and the other zones keep doing it.
var testYears = []int{2023, 2030}

// clockChangeDays lists the local dates around each change of the offset of
// zone in the test years.
func clockChangeDays(zone *time.Location) []components.Date {
	var days []components.Date
	for _, year := range testYears {
		at := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
		_, previous := at.In(zone).Zone()
		for ; at.Year() == year; at = at.Add(time.Hour) {
			if _, offset := at.In(zone).Zone(); offset != previous {
				day := components.DateOf(at.In(zone))
				days = append(days, day.AddDays(-1), day, day.AddDays(1))
				previous = offset
			}
		}
	}
	return days
}

// Issue 767: the agenda listed an event of 23:30 on Saturday on Sunday as well.
func TestSantiagoSpringForwardDayStartsAtOneOClock(t *testing.T) {
	t.Parallel()
	zone := mustZone(t, "America/Santiago")
	sunday := date(2030, time.September, 8)
	// The clock jumps from 24:00 on Saturday to 01:00 on Sunday.
	if got, want := localMidnight(sunday, zone), time.Date(2030, time.September, 8, 4, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("start of %v = %v, want %v", sunday, got.UTC(), want)
	}
	period := newPeriod(t, PeriodWeek, sunday, zone, time.Monday)
	late := time.Date(2030, time.September, 7, 23, 30, 0, 0, zone).UTC()
	events := []domaincalendar.Occurrence{
		applicationtest.Occurrence(period.View(), "late", "Late", late, late.Add(15*time.Minute)),
		applicationtest.Occurrence(period.View(), "early", "Early", late.Add(time.Hour+30*time.Minute), late.Add(2*time.Hour)),
	}
	agenda := buildPeriodAgenda(events, period, sunday, 24)
	for date, want := range map[components.Date][]string{
		sunday.AddDays(-1): {"Late"},
		sunday:             {"Early"},
	} {
		var got []string
		for _, shown := range agenda.dayEvents(agenda.column(date)) {
			got = append(got, eventSubject(shown.event))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%v lists %q, want %q", date, got, want)
		}
	}
}

func TestStartOfLocalDayMatchesTheFirstInstantOfTheDay(t *testing.T) {
	t.Parallel()
	for _, name := range append(slices.Clone(midnightZones), otherZones...) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			zone := mustZone(t, name)
			days := clockChangeDays(zone)
			days = append(days, date(2030, time.January, 15), date(2030, time.July, 15))
			for _, day := range days {
				if got, want := localMidnight(day, zone), firstInstantOnOrAfter(day, zone); !got.Equal(want) {
					t.Errorf("start of %v = %v, want %v", day, got.UTC(), want.UTC())
				}
			}
		})
	}
}

// randomEvents makes events that start and end on a five-minute mark in or near
// period. One in five is an all-day event, which is a pair of dates.
func randomEvents(t *testing.T, rng *rand.Rand, period CalendarPeriod, changes []components.Date, count int) []domaincalendar.Occurrence {
	t.Helper()
	zone := period.Zone()
	first := localMidnight(period.Start(), zone).AddDate(0, 0, -3)
	window := int(localMidnight(period.Last(), zone).AddDate(0, 0, 7).Sub(first) / modelStep)
	durations := []time.Duration{modelStep, 30 * time.Minute, time.Hour, 5 * time.Hour, 23 * time.Hour, 24 * time.Hour, 25 * time.Hour, 49 * time.Hour, 9 * 24 * time.Hour}
	changes = slices.DeleteFunc(slices.Clone(changes), func(day components.Date) bool {
		return compareDates(day, period.Start().AddDays(-2)) < 0 || compareDates(day, period.Last().AddDays(2)) > 0
	})
	var events []domaincalendar.Occurrence
	for i := range count {
		id := fmt.Sprintf("e%d", i)
		if rng.IntN(5) == 0 {
			startDate := period.Start().AddDays(rng.IntN(len(period.Days())+6) - 3)
			start := applicationtest.Must(domaincalendar.NewDate(startDate.Year, startDate.Month, startDate.Day))
			endDate := startDate.AddDays(1 + rng.IntN(4))
			end := applicationtest.Must(domaincalendar.NewDate(endDate.Year, endDate.Month, endDate.Day))
			events = append(events, applicationtest.AllDayOccurrence(period.View(), id, id, start, end))
			continue
		}
		start := first.Add(time.Duration(rng.IntN(window)) * modelStep).UTC()
		end := start.Add(durations[rng.IntN(len(durations))])
		if rng.IntN(5) < 3 {
			// Most events touch a midnight, often one where the clock changes.
			day := period.Start().AddDays(rng.IntN(len(period.Days())+4) - 2)
			if len(changes) > 0 && rng.IntN(4) > 0 {
				day = changes[rng.IntN(len(changes))]
			}
			start = nearMidnight(rng, day, zone)
			end = nearMidnight(rng, day.AddDays(rng.IntN(3)), zone)
			if !start.Before(end) {
				end = start.Add(modelStep)
			}
		}
		events = append(events, applicationtest.Occurrence(period.View(), id, id, start, end))
	}
	return events
}

// nearMidnight is an instant within three hours of the start of day.
func nearMidnight(rng *rand.Rand, day components.Date, zone *time.Location) time.Time {
	return firstInstantOnOrAfter(day, zone).Add(time.Duration(rng.IntN(73)-36) * modelStep).UTC()
}

// modelDays says on which days each event is listed.
func modelDays(events []domaincalendar.Occurrence, zone *time.Location) map[string]map[components.Date]bool {
	listed := map[string]map[components.Date]bool{}
	for _, event := range events {
		days := map[components.Date]bool{}
		if first, last, allDay := event.Time().AllDay(); allDay {
			for day := fromDomainDate(first); compareDates(day, fromDomainDate(last)) < 0; day = day.AddDays(1) {
				days[day] = true
			}
		} else {
			start, end, _ := event.Time().Timed()
			days = localDaysOf(start, end, zone)
		}
		listed[event.ID().Value()] = days
	}
	return listed
}

func idsOf(shown []displayEvent) []string {
	ids := make([]string, len(shown))
	for i, event := range shown {
		ids[i] = event.event.ID().Value()
	}
	slices.Sort(ids)
	return ids
}

func wantIDs(listed map[string]map[components.Date]bool, day components.Date) []string {
	ids := []string{}
	for id, days := range listed {
		if days[day] {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func TestEveryViewListsAnEventOnTheLocalDaysItCovers(t *testing.T) {
	t.Parallel()
	const eventsPerPeriod = 30
	for i, name := range append(slices.Clone(midnightZones), otherZones...) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			zone := mustZone(t, name)
			rng := rand.New(rand.NewPCG(767, uint64(i)))
			// The months of the changes, then two others.
			changes := clockChangeDays(zone)
			var months []components.Date
			for _, day := range changes {
				if month := firstOfMonth(day); !slices.Contains(months, month) {
					months = append(months, month)
				}
			}
			months = append(months, date(2030, time.January, 1), date(2030, time.June, 1))
			for _, month := range months {
				for _, kind := range []PeriodKind{PeriodMonth, PeriodWeek, PeriodDay} {
					on := month.AddDays(rng.IntN(daysInMonth(month)))
					if kind == PeriodMonth {
						on = month
					}
					period := newPeriod(t, kind, on, zone, time.Monday)
					events := randomEvents(t, rng, period, changes, eventsPerPeriod)
					requireListedOnLocalDays(t, period, events)
				}
			}
		})
	}
}

// requireListedOnLocalDays checks the agenda behind the day, week and agenda
// views, the layout of the month grid and the range that the view asks for.
func requireListedOnLocalDays(t *testing.T, period CalendarPeriod, events []domaincalendar.Occurrence) {
	t.Helper()
	zone, listed := period.Zone(), modelDays(events, period.Zone())
	label := fmt.Sprintf("%v %v in %v", period.Kind(), period.Start(), zone)
	if r := period.View().Range(); !r.Start().Equal(firstInstantOnOrAfter(period.Start(), zone)) ||
		!r.End().Equal(firstInstantOnOrAfter(period.Last().AddDays(1), zone)) {
		t.Errorf("%s: view range = %v..%v", label, r.Start().UTC(), r.End().UTC())
	}
	agenda := buildPeriodAgenda(events, period, period.Start(), 24)
	for _, day := range period.Days() {
		if got, want := idsOf(agenda.dayEvents(agenda.column(day))), wantIDs(listed, day); !slices.Equal(got, want) {
			t.Errorf("%s: %v lists %v, want %v", label, day, got, want)
		}
	}
	if period.Kind() != PeriodMonth {
		return
	}
	grid := fittedMonthGrid(period.Start(), period.FirstWeekday())
	for w, week := range grid.weeks {
		laid := layoutMonthWeek(week, agenda, zone)
		for col, day := range week {
			if !grid.inMonth(day) {
				continue
			}
			if got, want := idsOf(laid.days[col].events), wantIDs(listed, day); !slices.Equal(got, want) {
				t.Errorf("%s: month row %d day %v lists %v, want %v", label, w, day, got, want)
			}
		}
	}
}
