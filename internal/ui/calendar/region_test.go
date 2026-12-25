package calendar

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
)

// regionCase is what a region shows for a Monday 09:00 UTC standup in the week
// of 2030-01-09.
type regionCase struct {
	name   string
	region i18n.Region

	// The week that holds 2030-01-09 and the one that holds 2030-02-20.
	weekStart, februaryWeekStart components.Date
	weekRange                    string
	firstDay, lastDay            string // headings of the grid's first and last column

	// The mini month's weekday headers, and the two corner days that tell
	// its first column apart.
	headers                    []string
	miniFirstDay, miniLastDay  string
	hourLabel, otherHourLabel  string // an axis label the region writes, and one it does not
	standupTime, standupSpoken string
	detailsRange, nowLabel     string
	timeInputHasPeriod         bool
}

var regionCases = []regionCase{
	{
		name:   "en_US Sunday-first 12-hour",
		region: regionUS,

		weekStart:         date(2030, time.January, 6),
		februaryWeekStart: date(2030, time.February, 17),
		weekRange:         "January 6 – 12, 2030",
		firstDay:          "Sunday, January 6",
		lastDay:           "Saturday, January 12",

		headers:      []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"},
		miniFirstDay: "Sunday, December 30, 2029",
		miniLastDay:  "Saturday, February 9, 2030",

		hourLabel:          "1 PM",
		otherHourLabel:     "13:00",
		standupTime:        "9:00 – 10:00 AM",
		standupSpoken:      "Monday, January 7, 9:00 AM UTC–10:00 AM UTC, Synthetic standup",
		detailsRange:       "9:00 AM – 10:00 AM",
		nowLabel:           "Current time 10:00 AM",
		timeInputHasPeriod: true,
	},
	{
		name:   "de_DE Monday-first 24-hour",
		region: regionDE,

		weekStart:         date(2030, time.January, 7),
		februaryWeekStart: date(2030, time.February, 18),
		weekRange:         "January 7 – 13, 2030",
		firstDay:          "Monday, January 7",
		lastDay:           "Sunday, January 13",

		headers:      []string{"Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"},
		miniFirstDay: "Monday, December 31, 2029",
		miniLastDay:  "Sunday, February 10, 2030",

		hourLabel:          "13:00",
		otherHourLabel:     "1 PM",
		standupTime:        "09:00 – 10:00",
		standupSpoken:      "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup",
		detailsRange:       "09:00 – 10:00",
		nowLabel:           "Current time 10:00",
		timeInputHasPeriod: false,
	},
}

func regionHarness(t *testing.T, tc regionCase) *harness {
	t.Helper()
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	h := newHarnessInRegion(t, tc.region, account, func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("standup", func() bool { return h.tt.HasText("Synthetic standup") })
	return h
}

func (h *harness) hasLabel(s string) bool { return slices.Contains(h.tt.Texts(), s) }

// weekdayRuns returns the rows of weekday initials the frame shows, one for
// each calendar that has a header: the mini month, and an open date picker.
func (h *harness) weekdayRuns() [][]string {
	initials := []string{"Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"}
	var runs [][]string
	var run []string
	for _, text := range h.tt.Texts() {
		if slices.Contains(initials, text) {
			if run = append(run, text); len(run) == 7 {
				runs, run = append(runs, run), nil
			}
			continue
		}
		run = nil
	}
	return runs
}

func (h *harness) clickNamed(name string) {
	h.t.Helper()
	for _, info := range h.tt.AccessAll() {
		if info.Name == name && info.Role != ui.RoleGroup {
			h.tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
			h.tt.Frame()
			return
		}
	}
	h.t.Fatalf("missing %q; texts=%q", name, h.tt.Texts())
}

func (h *harness) leftOf(a, b string) bool {
	h.t.Helper()
	return h.mustHave(ui.RoleHeading, a).Bounds.X < h.mustHave(ui.RoleHeading, b).Bounds.X
}

func TestWeekGridAndRangeStartOnTheRegionsFirstWeekday(t *testing.T) {
	for _, tc := range regionCases {
		t.Run(tc.name, func(t *testing.T) {
			h := regionHarness(t, tc)
			if got := h.cal.Period().Start(); got != tc.weekStart {
				t.Fatalf("week start = %v, want %v", got, tc.weekStart)
			}
			if got, want := len(h.cal.Period().Days()), 7; got != want {
				t.Fatalf("week has %d days, want %d", got, want)
			}
			title := h.mustHave(ui.RoleHeading, tc.weekRange)
			if title.Description != "Times in UTC" {
				t.Errorf("week range %q describes %q, want the zone its times are in", tc.weekRange, title.Description)
			}
			if !h.leftOf(tc.firstDay, tc.lastDay) {
				t.Errorf("grid does not run from %q to %q", tc.firstDay, tc.lastDay)
			}
			if view := h.cal.Period().View().Range(); view.End().Sub(view.Start()) != 7*24*time.Hour {
				t.Errorf("week window is %v long, want 7 days", view.End().Sub(view.Start()))
			}
		})
	}
}

func TestMiniMonthFollowsTheRegionsFirstWeekday(t *testing.T) {
	for _, tc := range regionCases {
		t.Run(tc.name, func(t *testing.T) {
			h := regionHarness(t, tc)
			if runs := h.weekdayRuns(); len(runs) != 1 || !slices.Equal(runs[0], tc.headers) {
				t.Errorf("mini month headers = %q, want %q", runs, tc.headers)
			}
			h.mustHave(ui.RoleButton, tc.miniFirstDay)
			h.mustHave(ui.RoleButton, tc.miniLastDay)
			if tc.miniFirstDay == "Monday, December 31, 2029" && h.hasButton("Sunday, December 30, 2029") {
				t.Error("a Monday-first month starts on Monday, not on the Sunday before it")
			}
			if tc.miniLastDay == "Saturday, February 9, 2030" && h.hasButton("Sunday, February 10, 2030") {
				t.Error("a Sunday-first month ends on Saturday, not on the Sunday after it")
			}
		})
	}
}

func TestShowWeekAndGoToTodayFollowTheRegion(t *testing.T) {
	for _, tc := range regionCases {
		t.Run(tc.name, func(t *testing.T) {
			h := regionHarness(t, tc)
			h.click("Next month")
			h.click("Wednesday, February 20, 2030")
			if got := h.cal.Period().Start(); got != tc.februaryWeekStart {
				t.Fatalf("Show week start = %v, want %v", got, tc.februaryWeekStart)
			}
			h.waitSynced()
			h.click("Go to today")
			if got := h.cal.Period().Start(); got != tc.weekStart {
				t.Fatalf("Go to today week start = %v, want %v", got, tc.weekStart)
			}
			h.waitSynced()
			h.click("Next week")
			if got, want := h.cal.Period().Start(), tc.weekStart.AddDays(7); got != want {
				t.Fatalf("Next week start = %v, want %v", got, want)
			}
		})
	}
}

func TestClockLabelsFollowTheRegionsHourCycle(t *testing.T) {
	for _, tc := range regionCases {
		t.Run(tc.name, func(t *testing.T) {
			h := regionHarness(t, tc)
			h.mustHave(ui.RoleButton, tc.standupSpoken)
			h.mustHave(ui.RoleSeparator, tc.nowLabel)
			if !h.hasLabel(tc.standupTime) {
				t.Errorf("grid card has no %q; texts=%q", tc.standupTime, h.tt.Texts())
			}
			if !h.hasLabel(tc.hourLabel) || h.hasLabel(tc.otherHourLabel) {
				t.Errorf("hour axis should show %q and not %q; texts=%q", tc.hourLabel, tc.otherHourLabel, h.tt.Texts())
			}

			h.click(tc.standupSpoken)
			if !h.hasLabel(tc.detailsRange) {
				t.Errorf("event details have no %q; texts=%q", tc.detailsRange, h.tt.Texts())
			}

			h.click("Agenda")
			h.mustHaveSelectable(ui.RoleListItem, tc.standupSpoken)
			if !h.hasLabel(tc.standupTime) {
				t.Errorf("agenda row has no %q; texts=%q", tc.standupTime, h.tt.Texts())
			}
		})
	}
}

func TestComposerPickersAgreeWithTheGrid(t *testing.T) {
	for _, tc := range regionCases {
		t.Run(tc.name, func(t *testing.T) {
			h := regionHarness(t, tc)
			h.click("New event")
			if got := h.hasLabel("AM/PM"); got != tc.timeInputHasPeriod {
				t.Errorf("time input shows AM/PM = %v, but the grid writes %q", got, tc.hourLabel)
			}
			h.clickNamed("Starts date")
			runs := h.weekdayRuns()
			if len(runs) != 2 || !slices.Equal(runs[0], runs[1]) || !slices.Equal(runs[0], tc.headers) {
				t.Errorf("mini month and date picker headers = %q, want both %q", runs, tc.headers)
			}
		})
	}
}

func TestRegionChangeRealignsTheShownWeekAndClock(t *testing.T) {
	h := regionHarness(t, regionCases[1])
	h.click("Sunday, January 13, 2030, in the shown week")
	h.waitSynced()
	if got := h.cal.Period().Start(); got != date(2030, time.January, 7) {
		t.Fatalf("week start = %v, want Monday January 7", got)
	}

	h.tt.SetRegion(regionUS)
	h.tt.Frame()
	if got, want := h.cal.Period().Start(), date(2030, time.January, 13); got != want {
		t.Fatalf("after the region changed week start = %v, want %v, the week of the selected date", got, want)
	}
	h.waitSynced()
	if !h.hasLabel("1 PM") || h.hasLabel("13:00") {
		t.Errorf("hour axis did not follow the new hour cycle; texts=%q", h.tt.Texts())
	}
	h.click("Next week")
	if got, want := h.cal.Period().Start(), date(2030, time.January, 20); got != want {
		t.Fatalf("Next week start = %v, want %v", got, want)
	}
}

// Only the hour cycle changes here, so the week keeps its start and the month
// is not shown again. Its event labels must still take the new clock.
func TestHourCycleChangeAloneRedrawsTheMonthsEventLabels(t *testing.T) {
	h := monthHarness(t, regionDE)
	const old, now = "Monday, January 7, 09:00 UTC–10:00 UTC, Monday review", "Monday, January 7, 9:00 AM UTC–10:00 AM UTC, Monday review"
	h.mustHave(ui.RoleButton, old)

	h.tt.SetRegion(i18n.Region{Locale: "en-GB", FirstWeekday: time.Monday, HourCycle: 12})
	h.tt.Frame()
	if _, stale := h.tt.AccessByRole(ui.RoleButton, old); stale {
		t.Errorf("the event label keeps the 24-hour clock after the region moved to 12 hours")
	}
	h.mustHave(ui.RoleButton, now)
}
