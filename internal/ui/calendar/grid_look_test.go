package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

func TestAllDayBandIsAsTallAsTheRowsItDraws(t *testing.T) {
	for _, tc := range []struct{ chips, rows int }{{0, 0}, {1, 1}, {3, 3}, {4, 3}, {9, 3}} {
		spans := make([]eventSpan, tc.chips)
		for i := range spans {
			spans[i] = eventSpan{allDay: true}
		}
		layout := newTimeLayout(spans, []dayColumn{{start: 0, end: len(spans)}})
		drawn, hidden := 0, 0
		for _, placed := range layout.placements {
			if placed.hidden {
				hidden++
			} else {
				drawn++
			}
		}
		if hidden > 0 {
			drawn++ // the "+N more" control takes a row
		}
		if layout.allDayRows != tc.rows || drawn != tc.rows {
			t.Errorf("%d all-day events: band of %d rows with %d drawn, want %d of each", tc.chips, layout.allDayRows, drawn, tc.rows)
		}
	}
}

func TestClockRangeNamesTheHalfOfTheDayOnce(t *testing.T) {
	at := func(hour, minute int) time.Time { return time.Date(2030, 1, 7, hour, minute, 0, 0, time.UTC) }
	for _, tc := range []struct {
		start, end time.Time
		layout     string
		want       string
	}{
		{at(10, 0), at(11, 30), "3:04 PM", "10:00 – 11:30 AM"},
		{at(14, 0), at(15, 0), "3:04 PM", "2:00 – 3:00 PM"},
		{at(11, 0), at(13, 0), "3:04 PM", "11:00 AM – 1:00 PM"},
		{at(22, 0), at(23, 59), "3:04 PM", "10:00 – 11:59 PM"},
		{at(9, 0), at(10, 0), "15:04", "09:00 – 10:00"},
	} {
		if got := clockRange(tc.start, tc.end, tc.layout); got != tc.want {
			t.Errorf("clockRange(%s, %s, %q) = %q, want %q", tc.start.Format("15:04"), tc.end.Format("15:04"), tc.layout, got, tc.want)
		}
	}
}

func TestTodayColumnIsTintedAndTheNowLineIsTheAccent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	p := theme.Light()

	now := h.mustHave(ui.RoleSeparator, "Current time 10:00").Bounds
	h.requirePixel("now line", now.X+now.W/2, now.Y+now.H/2, p.Primary)

	today := h.mustHave(ui.RoleHeading, "Wednesday, January 9, today").Bounds
	other := h.mustHave(ui.RoleHeading, "Thursday, January 10").Bounds
	// Both columns are empty twenty minutes below the line of 10:00.
	y := now.Y + wantHourHeight/3
	h.requirePixel("today's column", today.X+today.W-4, y, p.Primary.Alpha(todayTint).Over(p.Content))
	h.requirePixel("another day's column", other.X+other.W-4, y, p.Content)
}
