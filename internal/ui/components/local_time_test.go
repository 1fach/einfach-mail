package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

var (
	// zoneNewYork is UTC-5 in December, zoneKiritimati UTC+14, with no
	// database lookup so the tests run on any machine.
	zoneNewYork    = time.FixedZone("EST", -5*3600)
	zoneKiritimati = time.FixedZone("LINT", 14*3600)
)

func utc(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, time.UTC)
}

func TestClockTodayCrossesMidnightInItsOwnZone(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		zone *time.Location
		want Date
	}{
		{name: "new york before local midnight", now: utc(2026, 12, 4, 4, 59), zone: zoneNewYork, want: Date{2026, 12, 3}},
		{name: "new york at local midnight", now: utc(2026, 12, 4, 5, 0), zone: zoneNewYork, want: Date{2026, 12, 4}},
		{name: "same instant in utc", now: utc(2026, 12, 4, 4, 59), zone: time.UTC, want: Date{2026, 12, 4}},
		{name: "same instant far east", now: utc(2026, 12, 4, 4, 59), zone: zoneKiritimati, want: Date{2026, 12, 4}},
		{name: "far east after its midnight", now: utc(2026, 12, 4, 10, 0), zone: zoneKiritimati, want: Date{2026, 12, 5}},
		{name: "nil zone is utc", now: utc(2026, 12, 4, 4, 59), zone: nil, want: Date{2026, 12, 4}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClockAt(tc.zone, tc.now).Today(); got != tc.want {
				t.Errorf("Today() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestInstantsFormatInTheLocalZone(t *testing.T) {
	// 02:30 UTC on 4 December is the evening of 3 December in New York and
	// the afternoon of 4 December in Kiritimati.
	instant := utc(2026, 12, 4, 2, 30)
	now := utc(2026, 12, 3, 20, 0)
	tests := []struct {
		name        string
		zone        *time.Location
		wantTime    string
		wantInstant string
	}{
		{name: "new york", zone: zoneNewYork, wantTime: "21:30", wantInstant: "Today, 21:30"},
		{name: "utc", zone: time.UTC, wantTime: "02:30", wantInstant: "Tomorrow, 02:30"},
		{name: "kiritimati", zone: zoneKiritimati, wantTime: "16:30", wantInstant: "Today, 16:30"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clock := ClockAt(tc.zone, now)
			if got := clock.FormatTime(instant); got != tc.wantTime {
				t.Errorf("FormatTime = %q, want %q", got, tc.wantTime)
			}
			if got := clock.FormatInstant(instant); got != tc.wantInstant {
				t.Errorf("FormatInstant = %q, want %q", got, tc.wantInstant)
			}
		})
	}
}

func TestAllDayDatesNeverShiftWithTheZone(t *testing.T) {
	allDay := Date{Year: 2026, Month: time.December, Day: 3}
	now := utc(2026, 12, 20, 12, 0)
	for _, zone := range []*time.Location{time.UTC, zoneNewYork, zoneKiritimati} {
		clock := ClockAt(zone, now)
		if got := clock.FormatAllDay(allDay); got != "Thu 3 Dec" {
			t.Errorf("zone %v: FormatAllDay = %q, want Thu 3 Dec", zone, got)
		}
	}

	// The same calendar date is converted as an instant would be, for contrast:
	// midnight UTC on 3 December is still 2 December in New York.
	midnightUTC := utc(2026, 12, 3, 0, 0)
	if got := ClockAt(zoneNewYork, now).FormatInstant(midnightUTC); got != "Wed 2 Dec, 19:00" {
		t.Errorf("an instant shifts with the zone: %q", got)
	}
	if got := DateOf(midnightUTC.In(zoneNewYork)); got == allDay {
		t.Errorf("DateOf(instant in New York) = %+v should differ from the all-day date", got)
	}
}

func TestAllDayLabelsAreRelativeToTheClocksToday(t *testing.T) {
	// 02:30 UTC on 4 December: today is 3 December in New York, but 4
	// December in UTC, so the same all-day date reads differently by clock
	// while the date itself stays the same.
	now := utc(2026, 12, 4, 2, 30)
	dec3 := Date{2026, 12, 3}
	if got := ClockAt(zoneNewYork, now).FormatAllDay(dec3); got != "Today" {
		t.Errorf("new york: %q, want Today", got)
	}
	if got := ClockAt(time.UTC, now).FormatAllDay(dec3); got != "Yesterday" {
		t.Errorf("utc: %q, want Yesterday", got)
	}
	if got := ClockAt(zoneKiritimati, now).FormatAllDay(dec3); got != "Yesterday" {
		t.Errorf("kiritimati: %q, want Yesterday", got)
	}
}

func TestDayLabel(t *testing.T) {
	now := utc(2027, 1, 1, 12, 0)
	clock := ClockAt(time.UTC, now)
	tests := []struct {
		name string
		date Date
		want string
	}{
		{name: "today", date: Date{2027, 1, 1}, want: "Today"},
		{name: "yesterday across the year", date: Date{2026, 12, 31}, want: "Yesterday"},
		{name: "tomorrow", date: Date{2027, 1, 2}, want: "Tomorrow"},
		{name: "this year", date: Date{2027, 3, 14}, want: "Sun 14 Mar"},
		{name: "last year adds the year", date: Date{2026, 12, 25}, want: "Fri 25 Dec 2026"},
		{name: "leap day", date: Date{2028, 2, 29}, want: "Tue 29 Feb 2028"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := clock.DayLabel(tc.date); got != tc.want {
				t.Errorf("DayLabel(%+v) = %q, want %q", tc.date, got, tc.want)
			}
		})
	}
}

func TestDateAddDays(t *testing.T) {
	tests := []struct {
		name string
		from Date
		days int
		want Date
	}{
		{name: "within a month", from: Date{2026, 12, 3}, days: 5, want: Date{2026, 12, 8}},
		{name: "across the year", from: Date{2026, 12, 31}, days: 1, want: Date{2027, 1, 1}},
		{name: "backwards across the year", from: Date{2027, 1, 1}, days: -1, want: Date{2026, 12, 31}},
		{name: "leap day", from: Date{2028, 2, 28}, days: 1, want: Date{2028, 2, 29}},
		{name: "non-leap february", from: Date{2027, 2, 28}, days: 1, want: Date{2027, 3, 1}},
		{name: "zero", from: Date{2026, 12, 3}, days: 0, want: Date{2026, 12, 3}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.from.AddDays(tc.days); got != tc.want {
				t.Errorf("%+v.AddDays(%d) = %+v, want %+v", tc.from, tc.days, got, tc.want)
			}
		})
	}
}

func TestUntilNextDayCountsToLocalMidnight(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		zone *time.Location
		want time.Duration
	}{
		{name: "utc noon", now: utc(2026, 12, 3, 12, 0), zone: time.UTC, want: 12 * time.Hour},
		{name: "new york at 21:30 local", now: utc(2026, 12, 4, 2, 30), zone: zoneNewYork, want: 2*time.Hour + 30*time.Minute},
		{name: "one second to midnight", now: time.Date(2026, 12, 3, 23, 59, 59, 0, zoneKiritimati), zone: zoneKiritimati, want: time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClockAt(tc.zone, tc.now).UntilNextDay(); got != tc.want {
				t.Errorf("UntilNextDay = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSystemClockReadsTheCurrentTimeEachCall(t *testing.T) {
	clock := SystemClock()
	before := time.Now()
	got := clock.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Errorf("Now() = %v outside [%v, %v]", got, before, after)
	}
	if clock.Zone() != time.Local {
		t.Errorf("Zone() = %v, want the system zone", clock.Zone())
	}
	if clock.Today() != DateOf(got) && clock.Today() != DateOf(after.In(time.Local)) {
		t.Errorf("Today() = %+v", clock.Today())
	}
}

func TestZeroClockIsUTC(t *testing.T) {
	var clock LocalClock
	if clock.Zone() != time.UTC {
		t.Errorf("zero clock zone = %v, want UTC", clock.Zone())
	}
}

func TestDayLabelsFollowTheTesterClockPastMidnight(t *testing.T) {
	event := time.Date(2026, 12, 3, 20, 0, 0, 0, zoneNewYork)
	view := func() {
		c := ui.Current()
		clock := ClockOf(zoneNewYork)
		// TODO(mygo 1.0): c.After(d) asked for a frame later; c.After(d, fn) runs fn then (returning a cancel func): change state in fn
		c.After(clock.UntilNextDay())
		ui.Text(clock.FormatInstant(event))
	}
	start := time.Date(2026, 12, 3, 23, 0, 0, 0, zoneNewYork)
	tt := ui.NewTesterWith(view, 300, 100, ui.TesterOptions{Now: start})
	tt.SetRegion(i18n.Region{Locale: "de-DE", FirstWeekday: time.Monday, HourCycle: 24})
	if !tt.HasText("Today, 20:00") {
		t.Fatalf("texts %q", tt.Texts())
	}
	tt.Advance(59 * time.Minute)
	if !tt.HasText("Today, 20:00") {
		t.Errorf("texts %q a minute before midnight", tt.Texts())
	}
	tt.Advance(time.Minute)
	if !tt.HasText("Yesterday, 20:00") {
		t.Errorf("texts %q after midnight, want the label to flip to Yesterday", tt.Texts())
	}
	tt.Advance(24 * time.Hour)
	if !tt.HasText("Thu 3 Dec, 20:00") {
		t.Errorf("texts %q two days on", tt.Texts())
	}
}

func TestClockOfFollowsTheRegionsHourCycle(t *testing.T) {
	instant := time.Date(2026, 12, 3, 21, 5, 0, 0, time.UTC)
	view := func() {
		clock := ClockOf(time.UTC)
		ui.Text("time " + clock.FormatTime(instant)).Key("time")
		ui.Text("instant " + clock.FormatInstant(instant)).Key("instant")
	}
	tt := ui.NewTesterWith(view, 300, 100, ui.TesterOptions{Now: instant})
	tests := []struct {
		name        string
		region      i18n.Region
		wantTime    string
		wantInstant string
	}{
		{"12-hour", i18n.Region{Locale: "en-US", FirstWeekday: time.Sunday, HourCycle: 12}, "time 9:05 PM", "instant Today, 9:05 PM"},
		{"24-hour", i18n.Region{Locale: "de-DE", FirstWeekday: time.Monday, HourCycle: 24}, "time 21:05", "instant Today, 21:05"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt.SetRegion(tc.region)
			if !tt.HasText(tc.wantTime) || !tt.HasText(tc.wantInstant) {
				t.Errorf("texts %q, want %q and %q", tt.Texts(), tc.wantTime, tc.wantInstant)
			}
		})
	}
}
