package calendar

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// headerControls is in left to right order.
var headerControls = []struct {
	role ui.AccessRole
	name string
}{
	{ui.RoleButton, "Hide sidebar"},
	{ui.RoleButton, "Go to today"},
	{ui.RoleButton, "Previous week"},
	{ui.RoleButton, "Next week"},
	{ui.RoleHeading, "January 7 – 13, 2030"},
	{ui.RoleRadioGroup, "Calendar period"},
	{ui.RoleToggleButton, "Grid"},
	{ui.RoleToggleButton, "Agenda"},
	{ui.RoleButton, "Sync"},
}

func TestHeaderIsOneStripOfToggleTodayStepRangeSwitchersAndSync(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	// The strip starts at the top of the pane and ends in a 1 px line.
	center := (theme.PaneHeaderHeight - 1) / 2
	previous := float32(-1)
	for _, control := range headerControls {
		info := h.mustHave(control.role, control.name)
		if mid := info.Bounds.Y + info.Bounds.H/2; mid < center-1 || mid > center+1 {
			t.Errorf("%q is centered at y=%v, want %v in the header strip", control.name, mid, center)
		}
		if info.Bounds.X < previous {
			t.Errorf("%q starts at x=%v, left of the control before it (x=%v)", control.name, info.Bounds.X, previous)
		}
		previous = info.Bounds.X
	}
	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	if grid.Y < theme.PaneHeaderHeight {
		t.Errorf("the week grid starts at y=%v, inside the %v px header strip", grid.Y, theme.PaneHeaderHeight)
	}
	for _, gone := range []string{"calendar-toolbar", "calendar-switchers", "Calendar commands", "Refresh"} {
		if _, ok := h.tt.AccessByRole(ui.RoleToolbar, gone); ok {
			t.Errorf("the old %q row is still drawn", gone)
		}
		if _, ok := h.tt.AccessByRole(ui.RoleButton, gone); ok {
			t.Errorf("the old %q button is still drawn", gone)
		}
	}
}

func TestHeaderRangeNamesThePeriodOnceWithItsZoneAsTheDescription(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	title := h.mustHave(ui.RoleHeading, "January 7 – 13, 2030")
	if title.Description != "Times in UTC" {
		t.Errorf("the range describes %q, want the zone its times are in", title.Description)
	}
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "Times in") && text != "Times in UTC" {
			t.Errorf("a line of chrome repeats the zone: %q", text)
		}
	}

	h.chooseRadio("Month")
	h.waitSynced()
	h.mustHave(ui.RoleHeading, "January 2030")
	h.chooseRadio("Day")
	h.waitSynced()
	h.mustHave(ui.RoleHeading, "Wednesday, January 9, 2030")
}

func TestSidebarKeepsOnlyNewEventTheMonthAndTheCalendarList(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()

	for name, want := range map[string]int{"Go to today": 1, "Sync": 1, "Sync calendar": 0} {
		if got := h.countButtons(name); got != want {
			t.Errorf("%d buttons named %q, want %d", got, name, want)
		}
	}
	for _, text := range h.tt.Texts() {
		if strings.HasPrefix(text, "Updated") {
			t.Errorf("the sidebar repeats the sync age: %q", text)
		}
	}
	if got := h.countRoles(ui.RoleRadioGroup, "Calendar layout"); got != 0 {
		t.Errorf("%d layout radio groups, want none: the header toggles the layout", got)
	}
	h.mustHave(ui.RoleButton, "New event")
	h.mustHave(ui.RoleGroup, "Mini calendar")
	h.mustHave(ui.RoleGroup, "Calendars")
	if got := countTexts(h.tt.Texts(), "Read-only"); got != 2 {
		t.Errorf("%d Read-only tags, want one for each of the two secondary calendars", got)
	}
}

func TestTodayStaysEnabledAndBringsBackTheWeekThatHoldsIt(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	if h.mustHave(ui.RoleButton, "Go to today").Disabled {
		t.Fatal("Today is disabled in the week that holds today")
	}
	h.click("Next week")
	h.waitSynced()
	h.mustHave(ui.RoleHeading, "January 14 – 20, 2030")
	h.click("Go to today")
	h.waitSynced()
	h.mustHave(ui.RoleHeading, "January 7 – 13, 2030")
}

func countTexts(texts []string, want string) int {
	n := 0
	for _, text := range texts {
		if text == want {
			n++
		}
	}
	return n
}

func (h *harness) countRoles(role ui.AccessRole, name string) int {
	n := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == role && info.Name == name && !info.Offscreen {
			n++
		}
	}
	return n
}

func TestCalendarOwnsTheSidebarToggleAndItWorksInACompactWindow(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height int
	}{{"wide", 1280, 800}, {"compact", 640, 720}} {
		t.Run(size.name, func(t *testing.T) {
			h := newHarnessSized(t, regionDE, domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(),
				domainaccount.FullCalendarCapabilities()), size.width, size.height, ui.TesterOptions{}, nil)
			if !h.cal.OwnsSidebarToggle() {
				t.Fatal("the calendar must build the sidebar toggle in its own header strip")
			}
			if got := h.countButtons("Hide sidebar"); got != 1 {
				t.Fatalf("%d sidebar toggles in the pane, want one", got)
			}
			toggle := h.mustHave(ui.RoleButton, "Hide sidebar")
			if toggle.Bounds.Y+toggle.Bounds.H/2 > theme.PaneHeaderHeight {
				t.Errorf("the toggle sits at y=%v, below the header strip", toggle.Bounds.Y)
			}
			h.clickButton("Hide sidebar")
			if h.toggles != 1 {
				t.Errorf("the toggle ran %d times, want once", h.toggles)
			}
		})
	}
}

func TestPeriodSwitcherIsAPillSegmentedControlOfFourPeriods(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	h.mustHave(ui.RoleRadioGroup, "Calendar period")
	for _, label := range periodLabels {
		h.mustHave(ui.RoleRadio, label)
	}
	if got := h.mustHave(ui.RoleRadio, "Week"); !got.Checked {
		t.Error("the week is not the chosen segment")
	}
	h.chooseRadio("Work week")
	if h.cal.Period().Kind() != PeriodWorkWeek {
		t.Fatalf("period = %v after choosing Work week", h.cal.Period().Kind())
	}
	if !h.mustHave(ui.RoleRadio, "Work week").Checked || h.mustHave(ui.RoleRadio, "Week").Checked {
		t.Error("the chosen segment did not follow the period")
	}
	h.mustHave(ui.RoleButton, "Previous work week")
	h.mustHave(ui.RoleButton, "Next work week")
}

func TestGridAndAgendaAreAnIconOnlyToggle(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	grid, agenda := h.mustHave(ui.RoleToggleButton, "Grid"), h.mustHave(ui.RoleToggleButton, "Agenda")
	if !grid.Checked || agenda.Checked {
		t.Fatalf("grid pressed = %v, agenda pressed = %v; want the grid", grid.Checked, agenda.Checked)
	}
	if grid.Description != "Grid" || agenda.Description != "Agenda" {
		t.Errorf("tooltips = %q and %q, want the names", grid.Description, agenda.Description)
	}
	if agenda.Bounds.W > 48 {
		t.Errorf("the Agenda segment is %v px wide, not an icon", agenda.Bounds.W)
	}

	h.click("Agenda")
	if h.cal.Layout() != LayoutAgenda {
		t.Fatalf("layout = %v after Agenda", h.cal.Layout())
	}
	if !h.mustHave(ui.RoleToggleButton, "Agenda").Checked || h.mustHave(ui.RoleToggleButton, "Grid").Checked {
		t.Error("the toggle did not follow the layout")
	}
	h.mustHaveSelectable(ui.RoleList, "Events this week")
	h.click("Grid")
	if h.cal.Layout() != LayoutGrid {
		t.Fatalf("layout = %v after Grid", h.cal.Layout())
	}
}

func TestSyncButtonTurnsAndIsDisabledWhileLoading(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	sync := h.mustHave(ui.RoleButton, "Sync")
	if sync.Disabled || sync.Description != "Sync" {
		t.Fatalf("idle sync = disabled %v, tooltip %q", sync.Disabled, sync.Description)
	}
	h.change(func() { h.cal.status = statusSyncing })
	h.tt.Frame()
	syncing := h.mustHave(ui.RoleButton, "Sync")
	if !syncing.Disabled || syncing.Description != "Syncing…" {
		t.Errorf("syncing = disabled %v, tooltip %q; want disabled with the Syncing… tooltip", syncing.Disabled, syncing.Description)
	}
	first := h.pixelsOf(sync.Bounds)
	h.tt.Advance(250 * time.Millisecond)
	if slices.Equal(first, h.pixelsOf(sync.Bounds)) {
		t.Error("the Sync glyph does not turn while the calendar syncs")
	}
	h.change(func() { h.cal.status = statusUpToDate })
}

func (h *harness) pixelsOf(r ui.Rect) []byte {
	var out []byte
	img := h.tt.Image()
	for y := r.Y; y < r.Y+r.H; y += 2 {
		for x := r.X; x < r.X+r.W; x += 2 {
			p := pixelOf(img, x, y)
			out = append(out, p.R, p.G, p.B)
		}
	}
	return out
}

func TestHeaderControlsStayWholeAndApartWhenTheWindowIsNarrowOrTheTextLarge(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, size := range []struct{ width, height int }{{1280, 800}, {640, 720}} {
		for _, scale := range []float32{1, 1.25, 1.5} {
			h := newHarnessSized(t, regionDE, account, size.width, size.height,
				ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}}, nil)
			h.waitSynced()
			var boxes []ui.Rect
			for _, control := range headerControls {
				info := h.mustHave(control.role, control.name)
				b := info.Bounds
				if b.W <= 0 || b.H <= 0 || b.X < 0 || b.X+b.W > float32(size.width)+0.5 {
					t.Errorf("%dx%d at %vx: %q is cut: %+v", size.width, size.height, scale, control.name, b)
				}
				for i, other := range boxes {
					if overlap(b, other) > 1 && control.name != "Hide sidebar" {
						t.Errorf("%dx%d at %vx: %q overlaps %q", size.width, size.height, scale, control.name, headerControls[i].name)
					}
				}
				boxes = append(boxes, b)
			}
		}
	}
}

func overlap(a, b ui.Rect) float32 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	height := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || height <= 0 {
		return 0
	}
	return w * height
}

func TestRangeTitleShortensMonthsAcrossMonthsAndNamesTheYearOnBothEndsAcrossYears(t *testing.T) {
	account := applicationtest.AccountID("calendar")
	for _, tc := range []struct {
		kind  PeriodKind
		start components.Date
		want  string
	}{
		{PeriodWeek, date(2029, time.December, 31), "Dec 31, 2029 – Jan 6, 2030"},
		{PeriodWeek, date(2030, time.January, 28), "Jan 28 – Feb 3, 2030"},
		{PeriodWeek, date(2030, time.January, 7), "January 7 – 13, 2030"},
		{PeriodWeek, date(2026, time.November, 30), "Nov 30 – Dec 6, 2026"},
		{PeriodWeek, date(2026, time.December, 28), "Dec 28, 2026 – Jan 3, 2027"},
		{PeriodDay, date(2030, time.January, 9), "January 9, 2030"},
	} {
		got := periodRangeLabel(periodForZone(tc.kind, account, tc.start, time.UTC, time.Monday))
		if got != tc.want {
			t.Errorf("%v from %v reads %q, want %q", tc.kind, tc.start, got, tc.want)
		}
	}
}

// A week across two months has the longer title. With the details open it must
// still fit the strip beside the rest of the controls, on one row.
func TestAWeekAcrossMonthsKeepsTheHeaderOnOneRowBesideOpenDetails(t *testing.T) {
	const offsite = "Synthetic offsite"
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.seedAllDayDelta("offsite", offsite, domainDateOf(t, 2030, time.January, 30), domainDateOf(t, 2030, time.January, 31))
	h.cal.ChangePeriod(3)
	h.waitSynced()
	h.waitFor("the event", func() bool { return h.tt.HasText(offsite) })
	h.click(offsite)
	h.mustHave(ui.RoleRegion, "Event details")

	title := h.mustHave(ui.RoleHeading, h.cal.headerTitle())
	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	sync := h.mustHave(ui.RoleButton, "Sync").Bounds
	if sync.Y+sync.H > theme.PaneHeaderHeight || title.Bounds.Y+title.Bounds.H > theme.PaneHeaderHeight {
		t.Errorf("the strip wraps: Sync %+v, title %+v, in a %v px strip", sync, title.Bounds, theme.PaneHeaderHeight)
	}
	if grid.Y > theme.PaneHeaderHeight+1 {
		t.Errorf("the grid starts at y=%v, below the %v px strip", grid.Y, theme.PaneHeaderHeight)
	}
}
