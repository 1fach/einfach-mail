package calendar

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

const (
	wednesdayCell  = "Wednesday, January 9, today, 4 events"
	moreOnTheNinth = "2 more events on Wednesday, January 9"
)

// monthHarness syncs the week, then seeds the events of the month and shows
// it: four events on Wednesday the 9th, three on Wednesday the 16th, one on
// Monday the 7th and one on Monday the 21st.
func monthHarness(t *testing.T, region i18n.Region) *harness {
	t.Helper()
	h := newHarnessInRegion(t, region, domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(),
		domainaccount.FullCalendarCapabilities()).WithWritePermissionReview(), nil)
	h.waitSynced()
	day := 24 * time.Hour
	h.seedDelta(
		h.event("m1", "Monday review", 9*time.Hour),
		h.event("e1", "First", 2*day+9*time.Hour),
		h.event("e2", "Second", 2*day+10*time.Hour),
		h.event("e3", "Third", 2*day+11*time.Hour),
		h.event("e4", "Fourth", 2*day+12*time.Hour),
		h.event("t1", "Trio one", 9*day+9*time.Hour),
		h.event("t2", "Trio two", 9*day+10*time.Hour),
		h.event("t3", "Trio three", 9*day+11*time.Hour),
		h.event("late", "Late review", 14*day+9*time.Hour),
	)
	h.switchTo("Month", PeriodMonth)
	h.waitFor("month events", func() bool { return len(h.cal.events) == 9 })
	return h
}

func (h *harness) focusDay(day time.Time) {
	h.t.Helper()
	h.cal.dayFocus.Focus(date(day.Year(), day.Month(), day.Day()))
	h.tt.Frame()
}

func (h *harness) pressAndSettle(key ui.Key) {
	h.t.Helper()
	h.tt.Key(0, key)
	h.tt.Frame()
	h.waitSynced()
}

func (h *harness) requireAnchorFocused(want time.Time, label string) {
	h.t.Helper()
	if h.cal.anchor != date(want.Year(), want.Month(), want.Day()) {
		h.t.Fatalf("anchor = %v, want %v", h.cal.anchor, want)
	}
	if !h.mustHave(ui.RoleButton, label).Focused {
		h.t.Fatalf("%q does not have the focus", label)
	}
}

func TestMonthGridShowsWeekRowsDayHeadersChipsAndOverflow(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.mustHave(ui.RoleGrid, "Month grid")
	for _, name := range []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"} {
		h.mustHave(ui.RoleColumnHeader, name)
	}
	rows := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleRow {
			rows++
		}
	}
	if rows != 6 { // the weekday header and the five weeks of January 2030
		t.Fatalf("grid has %d rows, want the weekday header and five weeks", rows)
	}

	h.mustHave(ui.RoleButton, "Monday, December 31, outside the shown month")
	h.mustHave(ui.RoleButton, "Sunday, February 3, outside the shown month")
	h.mustHave(ui.RoleButton, "Monday, January 7, 1 event")
	h.mustHave(ui.RoleButton, "Tuesday, January 8")
	h.mustHave(ui.RoleButton, wednesdayCell)

	h.mustHave(ui.RoleButton, "Wednesday, January 9, 09:00 UTC–10:00 UTC, First")
	h.mustHave(ui.RoleButton, "Wednesday, January 9, 10:00 UTC–11:00 UTC, Second")
	for name, hidden := range map[string]string{"Third": "11:00 UTC–12:00 UTC", "Fourth": "12:00 UTC–13:00 UTC"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, "Wednesday, January 9, "+hidden+", "+name); ok {
			t.Fatalf("a day with four events draws a chip for the %s one", name)
		}
	}
	h.mustHave(ui.RoleButton, moreOnTheNinth)
	if !h.tt.HasText("+2 more") {
		t.Fatalf("missing +2 more; texts=%q", h.tt.Texts())
	}
	// Three events fit without an overflow control.
	h.mustHave(ui.RoleButton, "Wednesday, January 16, 3 events")
	for _, name := range []string{"Trio one", "Trio two", "Trio three"} {
		h.mustHave(ui.RoleButton, "Wednesday, January 16, "+map[string]string{
			"Trio one": "09:00 UTC–10:00 UTC", "Trio two": "10:00 UTC–11:00 UTC", "Trio three": "11:00 UTC–12:00 UTC",
		}[name]+", "+name)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "1 more events on Wednesday, January 16"); ok {
		t.Fatal("three events drew an overflow control")
	}
	h.mustHave(ui.RoleButton, "Monday, January 21, 1 event")
	h.mustHave(ui.RoleButton, "Monday, January 21, 09:00 UTC–10:00 UTC, Late review")
}

// Tab enters the grid at the anchor's day header and then walks that day's
// chips and its +N more control, not 42 day headers.
func TestMonthGridTabVisitsTheAnchorDayThenLeaves(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.focusDay(utcMidnight(2030, 1, 9))
	for _, name := range []string{
		"Wednesday, January 9, 09:00 UTC–10:00 UTC, First",
		"Wednesday, January 9, 10:00 UTC–11:00 UTC, Second",
		moreOnTheNinth,
	} {
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
		if !h.mustHave(ui.RoleButton, name).Focused {
			t.Fatalf("Tab did not reach %q", name)
		}
	}
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	h.requireNoGridControlFocused()
}

// monthDayHeaderName matches the name of a month grid day header, such as
// "Thursday, January 10" or "Wednesday, January 9, today, 4 events".
var monthDayHeaderName = regexp.MustCompile(`^[A-Z][a-z]+day, [A-Z][a-z]+ \d+(,|$)`)

// requireNoGridControlFocused fails when a day header, event chip or "+N more"
// control of the month grid has the focus. The mini month's day buttons carry a
// year, which the grid's do not.
func (h *harness) requireNoGridControlFocused() {
	h.t.Helper()
	for _, info := range h.tt.AccessAll() {
		if !info.Focused || info.Role != ui.RoleButton || strings.Contains(info.Name, ", 2030") {
			continue
		}
		if monthDayHeaderName.MatchString(info.Name) || strings.Contains(info.Name, "more events on") {
			h.t.Fatalf("Tab landed on %q, a control of the grid beyond the anchor's day", info.Name)
		}
	}
}

// The anchor's day is the grid's one tab stop, whichever other days overflow:
// Tab leaves the grid after the anchor's last control instead of visiting
// another day's "+N more".
func TestMonthGridTabSkipsTheMoreControlOfOtherDays(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.cal.ShowDate(date(2030, time.January, 7))
	h.focusDay(utcMidnight(2030, 1, 7))
	h.mustHave(ui.RoleButton, moreOnTheNinth)
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	if !h.mustHave(ui.RoleButton, "Monday, January 7, 09:00 UTC–10:00 UTC, Monday review").Focused {
		t.Fatal("Tab did not reach the anchor day's only chip")
	}
	h.tt.Key(0, ui.KeyTab)
	h.tt.Frame()
	h.requireNoGridControlFocused()
}

// Only the anchor's day header takes the movement keys: another day's header,
// given the focus, leaves the anchor where it is.
func TestMonthGridKeysMoveOnlyFromTheAnchorsDay(t *testing.T) {
	h := monthHarness(t, regionDE)
	before := h.cal.anchor
	h.focusDay(utcMidnight(2030, 1, 10))
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if h.cal.anchor != before {
		t.Fatalf("a key on a day that is not the anchor moved the anchor from %v to %v", before, h.cal.anchor)
	}
}

// A day that drops to three events or fewer needs no "+N more" list, and does
// not reopen one when it grows again.
func TestMonthDayClosesItsMoreListWhenItFits(t *testing.T) {
	h := monthHarness(t, regionDE)
	ninth := date(2030, time.January, 9)
	h.clickButton(moreOnTheNinth)
	if !h.cal.moreOpen(ninth).Peek() {
		t.Fatal("the list did not open")
	}
	all := slices.Clone(h.cal.events)
	h.change(func() {
		h.cal.events = slices.DeleteFunc(slices.Clone(all), func(event domaincalendar.Occurrence) bool {
			return event.ID().Value() == "event-e4"
		})
	})
	if h.cal.moreOpen(ninth).Peek() {
		t.Fatal("a day that fits kept its list open")
	}
	h.change(func() { h.cal.events = all })
	if h.cal.moreOpen(ninth).Peek() {
		t.Fatal("the list reopened when the day grew again")
	}
}

func TestMonthGridArrowsMoveTheFocusedDayByDaysAndWeeks(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.focusDay(utcMidnight(2030, 1, 9))

	h.pressAndSettle(ui.KeyRight)
	h.requireAnchorFocused(utcMidnight(2030, 1, 10), "Thursday, January 10")
	h.pressAndSettle(ui.KeyLeft)
	h.requireAnchorFocused(utcMidnight(2030, 1, 9), wednesdayCell)
	h.pressAndSettle(ui.KeyDown)
	h.requireAnchorFocused(utcMidnight(2030, 1, 16), "Wednesday, January 16, 3 events")
	h.pressAndSettle(ui.KeyUp)
	h.pressAndSettle(ui.KeyUp)
	// Up from the 9th is the 2nd, in the first week.
	h.requireAnchorFocused(utcMidnight(2030, 1, 2), "Wednesday, January 2")
	if h.cal.Period().Kind() != PeriodMonth || h.cal.Period().Start() != date(2030, time.January, 1) {
		t.Fatalf("moving inside the month changed the period to %v %v", h.cal.Period().Kind(), h.cal.Period().Start())
	}
}

func TestMonthGridHomeAndEndFollowTheRegionsFirstWeekday(t *testing.T) {
	cases := []struct {
		name   string
		region i18n.Region
		key    ui.Key
		want   time.Time
		label  string
	}{
		{"home, monday first", regionDE, ui.KeyHome, utcMidnight(2030, 1, 7), "Monday, January 7, 1 event"},
		{"end, monday first", regionDE, ui.KeyEnd, utcMidnight(2030, 1, 13), "Sunday, January 13"},
		{"home, sunday first", regionUS, ui.KeyHome, utcMidnight(2030, 1, 6), "Sunday, January 6"},
		{"end, sunday first", regionUS, ui.KeyEnd, utcMidnight(2030, 1, 12), "Saturday, January 12"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := monthHarness(t, tc.region)
			h.focusDay(utcMidnight(2030, 1, 9))
			h.pressAndSettle(tc.key)
			h.requireAnchorFocused(tc.want, tc.label)
		})
	}
}

func TestMonthGridPageKeysMoveByMonthsAndEdgesLoadTheNeighborMonth(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.focusDay(utcMidnight(2030, 1, 9))

	h.pressAndSettle(ui.KeyPageDown)
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 2, 1), utcMidnight(2030, 3, 1))
	h.requireAnchorFocused(utcMidnight(2030, 2, 9), "Saturday, February 9")
	h.pressAndSettle(ui.KeyPageUp)
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 1, 1), utcMidnight(2030, 2, 1))
	h.requireAnchorFocused(utcMidnight(2030, 1, 9), wednesdayCell)

	// A day padded in from the next month is one the focus can reach.
	h.cal.ShowDate(date(2030, time.January, 31))
	h.waitSynced()
	h.focusDay(utcMidnight(2030, 1, 31))
	h.pressAndSettle(ui.KeyRight)
	h.requirePeriod(PeriodMonth, utcMidnight(2030, 2, 1), utcMidnight(2030, 3, 1))
	h.requireAnchorFocused(utcMidnight(2030, 2, 1), "Friday, February 1")
}

func TestMonthGridEnterAndClickOpenTheDay(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.cal.SetLayout(LayoutGrid)
	h.focusDay(utcMidnight(2030, 1, 9))
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.requirePeriod(PeriodDay, utcMidnight(2030, 1, 9), utcMidnight(2030, 1, 10))
	h.waitSynced()

	h.switchTo("Month", PeriodMonth)
	h.clickButton("Monday, January 21, 1 event")
	h.requirePeriod(PeriodDay, utcMidnight(2030, 1, 21), utcMidnight(2030, 1, 22))
	if h.cal.anchor != date(2030, time.January, 21) {
		t.Fatalf("anchor = %v", h.cal.anchor)
	}
}

func TestMonthChipSelectsTheEventAndSecondClickOpensIt(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.clickButton("Monday, January 21, 09:00 UTC–10:00 UTC, Late review")
	key, ok := h.cal.selected.Get()
	if !ok || key.eventID.Value() != "event-late" || h.cal.anchor != date(2030, time.January, 21) {
		t.Fatalf("selected = %v %v, anchor %v", key, ok, h.cal.anchor)
	}
	h.mustHave(ui.RoleRegion, "Event details")
	h.clickButton("Monday, January 21, 09:00 UTC–10:00 UTC, Late review")
	h.waitFor("edit dialog", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
}

func TestMonthOverflowListSelectsHiddenEventsAndEscapeRestoresFocus(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.clickButton(moreOnTheNinth)
	if !h.cal.moreOpen(date(2030, time.January, 9)).Peek() {
		t.Fatal("the +N more control did not open the day's list")
	}
	h.mustHave(ui.RoleButton, "Wednesday, January 9, 12:00 UTC–13:00 UTC, Fourth")

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.moreOpen(date(2030, time.January, 9)).Peek() {
		t.Fatal("Escape did not close the list")
	}
	if !h.mustHave(ui.RoleButton, moreOnTheNinth).Focused {
		t.Fatal("closing the list did not return the focus to +N more")
	}

	h.clickButton(moreOnTheNinth)
	h.clickButton("Wednesday, January 9, 12:00 UTC–13:00 UTC, Fourth")
	key, ok := h.cal.selected.Get()
	if !ok || key.eventID.Value() != "event-e4" {
		t.Fatalf("selected = %v %v, want the hidden fourth event", key, ok)
	}
	h.mustHave(ui.RoleButton, "2 more events on Wednesday, January 9, including the selected event")
}

func TestMonthAgendaListsOnlyDaysWithEventsInOneListbox(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.cal.SetLayout(LayoutAgenda)
	h.tt.Frame()
	h.mustHaveSelectable(ui.RoleList, "Events this month")
	listboxes := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleList && info.Selectable {
			listboxes++
		}
	}
	if listboxes != 1 {
		t.Fatalf("%d listboxes, want one", listboxes)
	}
	options := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleListItem && info.Selectable {
			options++
		}
	}
	if options != 9 {
		t.Fatalf("%d options, want the month's nine events", options)
	}
	if hasExactText(h, "Tuesday, January 8") || hasExactText(h, "No events") {
		t.Fatalf("an empty day is listed; texts=%q", h.tt.Texts())
	}
	if !h.tt.HasText("Wednesday, January 9, today") || !h.tt.HasText("Monday, January 21") {
		t.Fatalf("days with events are not grouped; texts=%q", h.tt.Texts())
	}
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Monday review")
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	if key, _ := h.cal.selected.Get(); key.eventID.Value() != "event-e1" {
		t.Fatalf("Down selected %v, want the next event in the month's order", key.eventID.Value())
	}

	h.click("Next month view")
	h.waitSynced()
	if !h.tt.HasText("No events this month.") {
		t.Fatalf("an empty month does not say so; texts=%q", h.tt.Texts())
	}
}

// A creation saved while the week was shown stays recoverable after the
// person moves to a day and to the month, and its event shows in the month.
func TestSavedCreationIsRecoverableAfterSwitchingPeriods(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
		}
	})
	h.waitSynced()
	h.click("New event…")
	h.cal.composer.subject = "Synthetic retry"
	h.click("Create event")
	h.waitFor("unresolved", func() bool {
		return h.tt.HasText("The calendar server could not confirm whether this event exists. The saved draft remains unresolved.")
	})
	h.click("Cancel")
	notice := "Saved event draft: Synthetic retry. This event may already exist; check its status before creating another."

	for _, step := range []struct {
		label string
		kind  PeriodKind
	}{{"Day", PeriodDay}, {"Work week", PeriodWorkWeek}, {"Month", PeriodMonth}} {
		h.switchTo(step.label, step.kind)
		h.waitFor(step.label+" banner", func() bool { return h.tt.HasText(notice) })
		if _, ok := h.tt.AccessByRole(ui.RoleButton, "New event…"); ok {
			t.Fatalf("%s offers a second event while one is saved", step.label)
		}
	}

	h.click("Check event status…")
	h.clickButton("Check event status")
	h.waitFor("recovered", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if h.provider.Count("CreateEvent") != 1 || h.provider.Count("RecoverEventCreation") != 1 {
		t.Fatalf("CreateEvent=%d RecoverEventCreation=%d, want one each",
			h.provider.Count("CreateEvent"), h.provider.Count("RecoverEventCreation"))
	}
	h.click("Done")
	h.waitFor("banner cleared", func() bool { return !h.cal.pendingCreation.IsSome() })
	h.waitFor("created event in the month", func() bool { return len(h.cal.events) == 1 })
}

func TestNewEventStartsOnTheAnchorInEveryPeriodButTheWeek(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.ShowDate(date(2030, time.January, 10))
	h.waitSynced()
	for _, tc := range []struct {
		label string
		kind  PeriodKind
		want  time.Time
	}{
		{"Week", PeriodWeek, utcMidnight(2030, 1, 7).Add(9 * time.Hour)},
		{"Day", PeriodDay, utcMidnight(2030, 1, 10).Add(9 * time.Hour)},
		{"Work week", PeriodWorkWeek, utcMidnight(2030, 1, 10).Add(9 * time.Hour)},
		{"Month", PeriodMonth, utcMidnight(2030, 1, 10).Add(9 * time.Hour)},
	} {
		h.switchTo(tc.label, tc.kind)
		h.click("New event…")
		if got := h.cal.composer.start; !got.Equal(tc.want) {
			t.Fatalf("%s: new event starts %v, want %v", tc.label, got, tc.want)
		}
		h.click("Cancel")
	}
}

// hasExactText reports whether some text of the last frame is exactly s, which
// HasText, matching parts, cannot tell from the mini month's longer labels.
func hasExactText(h *harness, s string) bool {
	return slices.Contains(h.tt.Texts(), s)
}

// Only a day with a "+N more" control keeps an open/closed state; the days that
// fit have nothing to remember.
func TestMonthGridRemembersTheMoreListOfOverflowingDaysOnly(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.tt.Frame()
	if got := len(h.cal.moreListOpen); got != 1 {
		t.Fatalf("%d days hold a list state, want only the 9th: %v", got, h.cal.moreListOpen)
	}
}
