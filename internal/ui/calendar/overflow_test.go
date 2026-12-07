package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

const (
	tuesdayMore = "3 more all-day events on Tuesday, January 8"
	tuesdayAll  = "Tuesday, January 8, All day, "
)

var (
	tuesdayShown  = []string{"Alpha", "Bravo"}
	tuesdayHidden = []string{"Charlie", "Delta", "Echo"}
)

// newOverflowHarness syncs a week with five all-day events on Tuesday, three
// on Monday, which exactly fills the cap, and one timed event on Tuesday.
func newOverflowHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		start := h.view.Range().Start()
		var events []domaincalendar.Occurrence
		for _, subject := range []string{"Mon one", "Mon two", "Mon three"} {
			id := strings.ReplaceAll(strings.ToLower(subject), " ", "-")
			events = append(events, allDayOccurrence(t, h.view, id, subject, start, start.Add(24*time.Hour)))
		}
		for _, subject := range append(append([]string{}, tuesdayShown...), tuesdayHidden...) {
			events = append(events, allDayOccurrence(t, h.view, strings.ToLower(subject), subject,
				start.Add(24*time.Hour), start.Add(48*time.Hour)))
		}
		events = append(events, h.event("standup", "Standup", 33*time.Hour))
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			return appcalendar.SnapshotResponse{Occurrences: events}, nil
		}
	})
	h.waitSynced()
	return h
}

func (h *harness) hasButton(name string) bool {
	_, ok := h.tt.AccessByRole(ui.RoleButton, name)
	return ok
}

func (h *harness) countButtons(name string) int {
	n := 0
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name {
			n++
		}
	}
	return n
}

// tabTo presses Tab until the control named name has the keyboard focus.
func (h *harness) tabTo(name string) {
	h.t.Helper()
	for range 80 {
		if h.tt.Focused(name) {
			return
		}
		h.tt.Key(0, ui.KeyTab)
		h.tt.Frame()
	}
	h.t.Fatalf("Tab never reached %q", name)
}

func TestAllDayRowShowsAtMostThreeRowsAndCollapsesTheRestIntoMore(t *testing.T) {
	h := newOverflowHarness(t)

	for _, subject := range []string{"Mon one", "Mon two", "Mon three"} {
		h.mustHave(ui.RoleButton, "Monday, January 7, All day, "+subject)
	}
	for _, subject := range tuesdayShown {
		h.mustHave(ui.RoleButton, tuesdayAll+subject)
	}
	for _, subject := range tuesdayHidden {
		if h.hasButton(tuesdayAll + subject) {
			t.Errorf("%s is drawn in the all-day row, want it behind the +N more control", subject)
		}
	}
	more := h.mustHave(ui.RoleButton, tuesdayMore)
	if h.hasButton("2 more all-day events on Monday, January 7") {
		t.Error("Monday holds exactly the cap, want no +N more control")
	}

	top, bottom := float32(1e9), float32(0)
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleButton && (strings.Contains(info.Name, ", All day, ") || info.Name == tuesdayMore) {
			top, bottom = min(top, info.Bounds.Y), max(bottom, info.Bounds.Y+info.Bounds.H)
		}
	}
	if rows := (bottom - top) / allDayChipHeight; rows > 3 {
		t.Errorf("all-day row spans %.1f chip heights, want at most 3", rows)
	}
	if more.Bounds.H > allDayChipHeight {
		t.Errorf("+N more control is %v tall, want one chip row of %v", more.Bounds.H, allDayChipHeight)
	}
}

func TestMoreControlOpensEveryAllDayEventOfTheDay(t *testing.T) {
	h := newOverflowHarness(t)

	h.clickButton(tuesdayMore)

	for _, subject := range tuesdayHidden {
		if got := h.countButtons(tuesdayAll + subject); got != 1 {
			t.Errorf("%s listed %d times after opening, want once", subject, got)
		}
	}
	for _, subject := range tuesdayShown {
		if got := h.countButtons(tuesdayAll + subject); got != 2 {
			t.Errorf("%s shown %d times after opening, want its chip and one list entry", subject, got)
		}
	}
	if got := h.countButtons("Tuesday, January 8, 09:00 UTC–10:00 UTC, Standup"); got != 1 {
		t.Errorf("Standup listed %d times, want its hour card only", got)
	}
}

func TestEscapeClosesMoreAndReturnsFocusToTheControl(t *testing.T) {
	h := newOverflowHarness(t)
	h.tabTo(tuesdayMore)

	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if !h.hasButton(tuesdayAll + tuesdayHidden[0]) {
		t.Fatalf("Enter did not open the list; texts=%q", h.tt.Texts())
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.hasButton(tuesdayAll + tuesdayHidden[0]) {
		t.Error("Escape left the list open")
	}
	if !h.tt.Focused(tuesdayMore) {
		t.Errorf("focus after Escape is not on %q", tuesdayMore)
	}
}

func TestKeyboardReachesAndSelectsHiddenAllDayEvents(t *testing.T) {
	h := newOverflowHarness(t)
	h.tabTo(tuesdayMore)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()

	hidden := tuesdayAll + tuesdayHidden[1]
	h.tabTo(hidden)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()

	key, ok := h.cal.selected.Get()
	if !ok || key.eventID.Value() != strings.ToLower(tuesdayHidden[1]) {
		t.Fatalf("selected = %v, want the hidden %s", key.eventID.Value(), tuesdayHidden[1])
	}
	h.mustHave(ui.RoleRegion, "Event details")
	if h.hasButton(hidden) {
		t.Error("choosing an event left the list open")
	}
	if !h.tt.Focused(tuesdayMore + ", including the selected event") {
		t.Errorf("focus after choosing is not on the +N more control")
	}
}

func TestFlatOrderAndAgendaKeepHiddenAllDayEvents(t *testing.T) {
	h := newOverflowHarness(t)

	agenda := buildPeriodAgenda(h.cal.events, h.cal.period, h.cal.today(), 24)
	tuesday := agenda.dayEvents(agenda.days[1])
	var order []string
	for _, event := range tuesday {
		order = append(order, eventSubject(event.event))
	}
	want := "Alpha,Bravo,Charlie,Delta,Echo,Standup"
	if got := strings.Join(order, ","); got != want {
		t.Fatalf("Tuesday flat order = %s, want %s", got, want)
	}

	h.cal.SetLayout(LayoutAgenda)
	h.tt.Frame()
	for _, subject := range append(append([]string{}, tuesdayShown...), tuesdayHidden...) {
		if !h.tt.HasText(subject) {
			t.Errorf("agenda lacks %s; texts=%q", subject, h.tt.Texts())
		}
	}
	if h.hasButton(tuesdayMore) {
		t.Error("the agenda shows a +N more control, want every event listed")
	}
}

func TestFirstAllDayChipSitsOnTheSameLineInEveryDay(t *testing.T) {
	h := newOverflowHarness(t)

	// Monday has three chips, Tuesday two chips and a +N more control, and
	// the other days none: the first control of each busy day shares one top.
	monday := h.mustHave(ui.RoleButton, "Monday, January 7, All day, Mon one")
	tuesday := h.mustHave(ui.RoleButton, tuesdayAll+tuesdayShown[0])
	if monday.Bounds.Y != tuesday.Bounds.Y {
		t.Errorf("first chip tops = Monday %v, Tuesday %v, want one line", monday.Bounds.Y, tuesday.Bounds.Y)
	}
}

func TestLoneAllDayChipAndMoreControlShareTheTopLine(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		start := h.view.Range().Start()
		events := []domaincalendar.Occurrence{
			allDayOccurrence(t, h.view, "lone", "Lone", start, start.Add(24*time.Hour)),
		}
		for _, subject := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
			events = append(events, allDayOccurrence(t, h.view, strings.ToLower(subject), subject,
				start.Add(24*time.Hour), start.Add(48*time.Hour)))
		}
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			return appcalendar.SnapshotResponse{Occurrences: events}, nil
		}
	})
	h.waitSynced()

	lone := h.mustHave(ui.RoleButton, "Monday, January 7, All day, Lone")
	first := h.mustHave(ui.RoleButton, tuesdayAll+"Alpha")
	if lone.Bounds.Y != first.Bounds.Y {
		t.Errorf("lone chip top %v, busy day's first chip top %v, want one line", lone.Bounds.Y, first.Bounds.Y)
	}
	label, ok := h.tt.AccessByRole(ui.RoleText, "All day")
	if !ok {
		t.Fatal("missing the All day label")
	}
	if got, want := label.Bounds.Y+label.Bounds.H/2, lone.Bounds.Y+lone.Bounds.H/2; got < want-1 || got > want+1 {
		t.Errorf("All day label centre %v, first chip centre %v, want one line", got, want)
	}
}

func TestMoreControlShowsSelectionWhenTheSelectedEventIsHidden(t *testing.T) {
	h := newOverflowHarness(t)
	selectedMore := tuesdayMore + ", including the selected event"

	if h.hasButton(selectedMore) {
		t.Fatal("+N more claims a selected event before any is selected")
	}
	h.clickButton(tuesdayMore)
	h.clickButton(tuesdayAll + tuesdayHidden[0])

	h.mustHave(ui.RoleButton, selectedMore)

	// Selecting a visible chip moves the selection away and clears the state.
	h.clickButton(tuesdayAll + tuesdayShown[0])
	h.mustHave(ui.RoleButton, tuesdayMore)
	if h.hasButton(selectedMore) {
		t.Error("+N more still claims the selected event after the selection moved to a visible chip")
	}
}
