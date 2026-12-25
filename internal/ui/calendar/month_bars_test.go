package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/theme"
)

// monthBarHarness shows January 2030 with a three-day event that stays in its
// week, a five-day one across a week border and a one-day event.
func monthBarHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	day := 24 * time.Hour
	start := h.view.Range().Start()
	h.seedDelta(
		applicationtest.Occurrence(h.view, "offsite", "Synthetic offsite", start.Add(2*day+9*time.Hour), start.Add(4*day+17*time.Hour)),
		applicationtest.Occurrence(h.view, "retreat", "Synthetic retreat", start.Add(4*day+15*time.Hour), start.Add(8*day+12*time.Hour)),
		h.event("standup", "Synthetic standup", 3*day+9*time.Hour),
	)
	h.switchTo("Month", PeriodMonth)
	h.waitFor("month events", func() bool { return len(h.cal.events) == 3 })
	return h
}

// buttonsNamed are the buttons whose name holds text, by name.
func (h *harness) buttonsNamed(text string) []ui.AccessInfo {
	var found []ui.AccessInfo
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleButton && strings.Contains(info.Name, text) {
			found = append(found, info)
		}
	}
	return found
}

func TestMonthDrawsAnEventOverSeveralDaysAsOneBarPerWeek(t *testing.T) {
	h := monthBarHarness(t)
	grid := h.mustHave(ui.RoleGrid, "Month grid").Bounds
	cell := grid.W / 7

	offsite := h.buttonsNamed("Synthetic offsite")
	if len(offsite) != 1 {
		t.Fatalf("an event over three days of one week has %d bars, want 1", len(offsite))
	}
	if want := 3*cell - 2*theme.SpaceXS; offsite[0].Bounds.W < want-2 || offsite[0].Bounds.W > want+2 {
		t.Errorf("the bar is %.0f wide, want %.0f for three days", offsite[0].Bounds.W, want)
	}
	if !strings.HasPrefix(offsite[0].Name, "Wednesday, January 9") {
		t.Errorf("the bar is named %q, want it to start on its first day", offsite[0].Name)
	}

	retreat := h.buttonsNamed("Synthetic retreat")
	if len(retreat) != 2 {
		t.Fatalf("an event across a week border has %d bars, want one in each week", len(retreat))
	}
	if retreat[0].Bounds.Y >= retreat[1].Bounds.Y {
		t.Errorf("the rows of the retreat bars are %.0f then %.0f, want the first week above the second", retreat[0].Bounds.Y, retreat[1].Bounds.Y)
	}
	if !strings.HasPrefix(retreat[1].Name, "Monday, January 14") {
		t.Errorf("the second bar is named %q, want it to start on the border's Monday", retreat[1].Name)
	}
	if len(h.buttonsNamed("Synthetic standup")) != 1 {
		t.Error("an event of one day is not one chip")
	}
	if standup := h.buttonsNamed("Synthetic standup")[0].Bounds; standup.W > cell {
		t.Errorf("the one-day chip is %.0f wide, wider than a day (%.0f)", standup.W, cell)
	}
}

func TestMonthBarSelectsOnClickAndHasNoShadow(t *testing.T) {
	h := monthBarHarness(t)
	h.clickButton(h.buttonsNamed("Synthetic offsite")[0].Name)
	h.mustHave(ui.RoleRegion, "Event details")
	bar := h.buttonsNamed("Synthetic offsite")[0]
	if !bar.Selected {
		t.Fatal("the clicked bar is not selected")
	}
	// A shadow would gray the cell under the bar's lower edge.
	below := h.pixelAt(bar.Bounds.X+bar.Bounds.W/2, bar.Bounds.Y+bar.Bounds.H+1)
	if !near(below, theme.Light().Card) {
		t.Errorf("the pixel under the selected bar is %v, want the card's, since a month chip has no shadow", below)
	}
	for _, retreat := range h.buttonsNamed("Synthetic retreat") {
		if retreat.Selected {
			t.Error("selecting one event selects another")
		}
	}
	h.clickButton(bar.Name)
	h.waitFor("the editor", func() bool { _, ok := h.tt.AccessByRole(ui.RoleButton, "Save changes"); return ok })
}

func TestMonthBarSelectionShowsOnEveryBarOfTheEvent(t *testing.T) {
	h := monthBarHarness(t)
	h.clickButton(h.buttonsNamed("Synthetic retreat")[0].Name)
	for _, bar := range h.buttonsNamed("Synthetic retreat") {
		if !bar.Selected {
			t.Errorf("%q is not selected, though it is a week of the open event", bar.Name)
		}
	}
}

func TestMonthTabReachesABarFromEveryDayItCovers(t *testing.T) {
	h := monthBarHarness(t)
	bar := h.buttonsNamed("Synthetic offsite")[0].Name
	tests := []struct {
		day     time.Time
		reached bool
	}{
		{utcMidnight(2030, 1, 9), true},
		{utcMidnight(2030, 1, 10), true},
		{utcMidnight(2030, 1, 11), true},
		{utcMidnight(2030, 1, 8), false},
		{utcMidnight(2030, 1, 12), false},
	}
	for _, tc := range tests {
		h.cal.moveToDay(date(tc.day.Year(), tc.day.Month(), tc.day.Day()))
		h.tt.Frame()
		reached := false
		for range 4 {
			h.tt.Key(0, ui.KeyTab)
			h.tt.Frame()
			reached = reached || h.mustHave(ui.RoleButton, bar).Focused
		}
		if reached != tc.reached {
			t.Errorf("Tab from %s reaches the bar = %v, want %v", tc.day.Format("Jan 2"), reached, tc.reached)
		}
	}
}

func TestMonthMoreCountsBarsAndListsEveryEventOfTheDay(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	day := 24 * time.Hour
	start := h.view.Range().Start()
	h.seedDelta(
		applicationtest.Occurrence(h.view, "offsite", "Synthetic offsite", start.Add(day+9*time.Hour), start.Add(3*day+17*time.Hour)),
		h.event("a", "Synthetic first", 2*day+9*time.Hour),
		h.event("b", "Synthetic second", 2*day+10*time.Hour),
		h.event("c", "Synthetic third", 2*day+11*time.Hour),
	)
	h.switchTo("Month", PeriodMonth)
	h.waitFor("month events", func() bool { return len(h.cal.events) == 4 })

	h.mustHave(ui.RoleButton, "Wednesday, January 9, today, 4 events")
	// The bar and one chip fill two slots, and "+N more" the third.
	h.clickButton("2 more events on Wednesday, January 9")
	// The bar is named for its first day, Tuesday. On Wednesday the list's four
	// rows and the one chip that is drawn carry its date.
	var names []string
	for _, info := range h.buttonsNamed("Wednesday, January 9, ") {
		if strings.Contains(info.Name, "Synthetic") {
			names = append(names, info.Name)
		}
	}
	if len(names) != 5 {
		t.Errorf("%d buttons name an event on Wednesday, want the 4 of the list and the 1 chip drawn: %q", len(names), names)
	}
	for _, subject := range []string{"Synthetic offsite", "Synthetic first", "Synthetic second", "Synthetic third"} {
		if len(h.buttonsNamed(", "+subject)) == 0 {
			t.Errorf("%s is neither drawn nor listed", subject)
		}
	}
}

func TestMonthHidesTheBarsOfAHiddenCalendar(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		day := 24 * time.Hour
		start := h.view.Range().Start()
		h.seedCalendars(nil, map[string][]domaincalendar.Occurrence{
			"": {h.event("standup", "Synthetic standup", 9*time.Hour)},
			teamCalendarID: {
				applicationtest.Occurrence(h.view, "trip", "Synthetic trip", start.Add(2*day+9*time.Hour), start.Add(4*day+17*time.Hour)),
			},
		})
	})
	h.waitSynced()
	h.switchTo("Month", PeriodMonth)
	h.waitFor("the team trip", func() bool { return len(h.buttonsNamed("Synthetic trip")) == 1 })

	h.clickCheckbox("Show Team Releases")
	h.waitFor("the trip to go", func() bool { return len(h.buttonsNamed("Synthetic trip")) == 0 })
	if len(h.buttonsNamed("Synthetic standup")) != 1 {
		t.Error("hiding a calendar hides another one's events")
	}
	h.clickCheckbox("Show Team Releases")
	h.waitFor("the trip to return", func() bool { return len(h.buttonsNamed("Synthetic trip")) == 1 })
}

func TestMonthSelectionStaysOnTheCalendarOfTheClickedEventWhenIDsAreShared(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		day := 24 * time.Hour
		start := h.view.Range().Start()
		bar := func(subject string) domaincalendar.Occurrence {
			return applicationtest.Occurrence(h.view, "same", subject, start.Add(2*day+9*time.Hour), start.Add(4*day+17*time.Hour))
		}
		h.seedCalendars(nil, map[string][]domaincalendar.Occurrence{
			"":             {bar("Synthetic alpha")},
			teamCalendarID: {bar("Synthetic beta")},
		})
	})
	h.waitSynced()
	h.waitFor("both events", func() bool { return len(h.cal.events) == 2 })
	h.switchTo("Month", PeriodMonth)
	h.waitFor("month bars", func() bool {
		return len(h.buttonsNamed("Synthetic alpha")) == 1 && len(h.buttonsNamed("Synthetic beta")) == 1
	})

	h.clickButton(h.buttonsNamed("Synthetic alpha")[0].Name)
	if !h.buttonsNamed("Synthetic alpha")[0].Selected {
		t.Fatal("the clicked event is not selected")
	}
	if h.buttonsNamed("Synthetic beta")[0].Selected {
		t.Fatal("an event of another calendar with the same ID is selected too")
	}
}
