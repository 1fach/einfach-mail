package calendar

import (
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/ui/components"
)

// openNewEvent opens the editor of a new event with what is typed in it.
func (h *harness) openNewEvent(typed string) {
	h.t.Helper()
	h.waitSynced()
	h.click("New event")
	h.waitFor("editor", func() bool { return h.cal.composer != nil && h.tt.HasText("Create event") })
	if typed != "" {
		h.tt.Type(typed)
		h.tt.Frame()
	}
}

func inside(inner, outer ui.Rect) bool {
	return inner.X >= outer.X && inner.Y >= outer.Y && inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

func TestTheEventEditorFloatsInTheCalendarAndLeavesTheSidebarClickable(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")

	panel := h.editorBounds()
	sidebar := h.mustHave(ui.RoleRegion, calendarNavigationLabel).Bounds
	if panel.X < sidebar.X+sidebar.W {
		t.Errorf("the editor at x=%v covers the sidebar, which ends at x=%v", panel.X, sidebar.X+sidebar.W)
	}
	if want := composerWidth; panel.W > want+2 {
		t.Errorf("the editor is %v px wide, want at most %v", panel.W, want)
	}
	for _, info := range h.tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "" {
			t.Errorf("an unnamed button at %v: the scrim announces itself as a control", info.Bounds)
		}
	}

	before := h.cal.miniMonth
	h.click("Next month")
	if h.cal.miniMonth == before {
		t.Error("the sidebar's month step does not answer beside an open editor")
	}
	if h.cal.composer == nil || h.cal.composer.subject != "Synthetic planning" {
		t.Errorf("the editor lost what was typed: %+v", h.cal.composer)
	}
}

func TestAPressOnTheScrimKeepsTheEventAndSkipsTheCalendarBehindIt(t *testing.T) {
	// A wide window leaves the Monday and Tuesday columns beside the editor.
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	h := newHarnessSized(t, regionDE, account, 2000, 900, ui.TesterOptions{}, func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	card := h.mustHave(ui.RoleButton, meetingRow).Bounds
	h.click("New event")
	h.waitFor("editor", func() bool { return h.cal.composer != nil && h.tt.HasText("Create event") })
	h.tt.Type("Synthetic planning")
	h.tt.Frame()

	middle := ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2}
	if inside(ui.Rect{X: middle.X, Y: middle.Y, W: 1, H: 1}, h.editorBounds()) {
		t.Fatalf("the event card at %v lies under the editor, so the press would not reach the scrim", middle)
	}
	if err := h.tt.Click(meetingRow); err == nil {
		t.Error("the event behind the scrim still takes a click")
	}
	h.tt.ClickAt(middle)
	h.tt.Frame()

	if h.cal.composer == nil || h.cal.composer.subject != "Synthetic planning" {
		t.Fatalf("a press on the scrim dropped the event: %+v", h.cal.composer)
	}
	if h.cal.selected.IsSome() || h.tt.HasText("Event details") {
		t.Error("a press on the scrim selected the event behind it")
	}
}

func TestEscapeLeavesTheEditorOpenWhileTheFocusIsInTheSidebar(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")

	if err := h.tt.Focus("Next month"); err != nil {
		t.Fatalf("focus the sidebar: %v", err)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer == nil {
		t.Fatal("Escape closed the editor while the focus was in the sidebar")
	}
}

func TestEscapeClosesTheEditorFromTheControlsInsideIt(t *testing.T) {
	for _, control := range []string{"Title", "Cancel"} {
		t.Run(control, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.openNewEvent("")
			if err := h.tt.Focus(control); err != nil {
				t.Fatalf("focus %s: %v", control, err)
			}
			h.tt.Key(0, ui.KeyEscape)
			h.tt.Frame()
			if h.cal.composer != nil || h.tt.HasText("Create event") {
				t.Fatalf("Escape did not close the editor from %s", control)
			}
		})
	}
}

func TestEscapeClosesAPopoverOfTheEditorBeforeTheEditor(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	h.openPicker("Starts date")
	h.mustHave(ui.RoleButton, "Next month")

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer == nil {
		t.Fatal("Escape closed the editor along with its date picker")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer != nil {
		t.Fatal("a second Escape did not close the editor")
	}
}

func TestTheEditorTakesTheFocusInThePhaseThatAsksWhichPart(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance) })
	h.openSeriesDialog()

	if !h.mustHave(ui.RoleDialog, h.cal.composerLabel(h.cal.composer)).Focused {
		t.Error("the focus is not in the editor that asks which part to change")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer != nil {
		t.Fatal("Escape did not close the question of which part to change")
	}
}

func TestTheSidebarLeavesThePeriodAloneWhileTheEditorIsOpen(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	period, request := h.cal.period, h.cal.requestID

	h.cal.ShowDate(period.Start().AddDays(21))
	h.cal.SetPeriod(PeriodMonth)
	h.cal.ChangePeriod(1)
	h.tt.Frame()
	if h.cal.period != period || h.cal.requestID != request || h.cal.writeReadiness != appshared.CalendarWriteReady {
		t.Errorf("the sidebar swapped the period under the editor: %v, request %d, readiness %v", h.cal.period.Start(), h.cal.requestID, h.cal.writeReadiness)
	}

	// Coming back from another destination syncs the same period.
	h.cal.Hide()
	h.cal.Show("")
	h.waitSynced()
	if h.cal.period != period || h.cal.composer == nil || h.cal.composer.subject != "Synthetic planning" {
		t.Errorf("Show moved the period or dropped the editor: %v, %+v", h.cal.period.Start(), h.cal.composer)
	}

	h.cal.CloseComposer()
	h.cal.ShowDate(period.Start().AddDays(21))
	if h.cal.period == period {
		t.Error("the sidebar cannot change the period once the editor is closed")
	}
}

func TestTheEditorStaysInsideACalendarThatIsNarrowOrShort(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	for _, tc := range []struct {
		name          string
		width, height int
	}{
		{"wide with the sidebar", 1400, 900},
		{"just wide enough for the sidebar", 1152, 700},
		{"rail only", 900, 700},
		{"narrow", 600, 700},
		{"short", 1400, 360},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessSized(t, regionDE, account, tc.width, tc.height, ui.TesterOptions{}, nil)
			h.waitSynced()
			// A window without the sidebar has no New event button in sight.
			h.cal.OpenCreateComposer()
			h.waitFor("editor", func() bool { return h.tt.HasText("Create event") })

			window := ui.Rect{W: float32(tc.width), H: float32(tc.height)}
			panel := h.editorBounds()
			if !inside(panel, window) {
				t.Errorf("the editor %v leaves the %dx%d window", panel, tc.width, tc.height)
			}
			// The harness has no rail, and shows the sidebar only where it fits. The
			// workspace tests cover the rail and the drawer.
			if sidebar, ok := h.tt.AccessByRole(ui.RoleRegion, calendarNavigationLabel); ok && sidebar.Bounds.W > 0 && panel.X < sidebar.Bounds.X+sidebar.Bounds.W {
				t.Errorf("the editor starts at x=%v, over the sidebar %v", panel.X, sidebar.Bounds)
			}
			if save := h.mustHave(ui.RoleButton, "Create event").Bounds; !inside(save, panel) {
				t.Errorf("Create event %v is clipped by the editor %v", save, panel)
			}
		})
	}
}

func TestTheCalendarListWaitsWhileTheEditorWrites(t *testing.T) {
	gate := make(chan struct{})
	h := newMultiCalendarHarness(t, nil, func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			<-gate
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitFor("editor", func() bool { return h.cal.composer != nil && h.tt.HasText("Create event") })
	h.tt.Type("Synthetic planning")
	h.click("Create event")
	h.waitFor("creating", func() bool { return h.tt.HasText("Creating event…") })

	if box := h.mustHave(ui.RoleCheckBox, "Show Team Releases"); !box.Disabled {
		t.Error("a calendar can be hidden while the editor writes")
	}
	h.cal.SetCalendarVisible(mustCalendarID(t, teamCalendarID), false)
	h.tt.Frame()
	if !h.cal.calendarVisible[mustCalendarID(t, teamCalendarID)] || h.cal.status.active() {
		t.Error("a calendar changed while the editor writes")
	}
	close(gate)
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
}

func TestEscapeStillClosesTheEditorAfterAPressOnTheScrimOrTheBarePanel(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	panel := h.editorBounds()

	for _, press := range []struct {
		name string
		at   ui.Point
	}{
		{"scrim", ui.Point{X: panel.X - 12, Y: panel.Y + 40}},
		{"bare panel", ui.Point{X: panel.X + 1, Y: panel.Y + panel.H/2}},
	} {
		name := press.name
		h.tt.ClickAt(press.at)
		h.tt.Frame()
		if h.cal.composer == nil || h.cal.composer.subject != "Synthetic planning" {
			t.Fatalf("a press on the %s dropped the event: %+v", name, h.cal.composer)
		}
		if !h.mustHave(ui.RoleDialog, h.cal.composerLabel(h.cal.composer)).Focused {
			t.Errorf("a press on the %s took the focus out of the editor", name)
		}
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer != nil {
		t.Fatal("Escape did not close the editor after a press on the scrim")
	}
}

func TestTheScrimTakesPressesWithoutShowingToAssistiveTechnology(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")

	for _, info := range h.tt.AccessAll() {
		// A pressable box without a role or a name is what the scrim would be.
		if info.Role == ui.AccessRole(0) && info.Name == "" {
			t.Errorf("an unnamed node of no role shows in the access tree at %v", info.Bounds)
		}
	}
	// It still takes the press: the Calendar behind it is not reached.
	panel := h.editorBounds()
	h.tt.ClickAt(ui.Point{X: panel.X - 12, Y: panel.Y + 40})
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer != nil {
		t.Error("Escape did not close the editor after a press on the scrim")
	}
}

func TestAChangeOfFirstWeekdayWaitsWhileTheEditorIsOpen(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	period := h.cal.period

	h.tt.SetRegion(regionUS)
	h.tt.Frame()
	if h.cal.period != period {
		t.Fatalf("a region change moved the period under the editor: %v", h.cal.period.Start())
	}
	if h.cal.hourCycle != regionUS.HourCycle {
		t.Errorf("the hour cycle did not follow the region: %d", h.cal.hourCycle)
	}

	h.cal.CloseComposer()
	h.tt.Frame()
	if got := h.cal.period.FirstWeekday(); got != time.Sunday {
		t.Errorf("the period still starts on %v once the editor closed, want Sunday", got)
	}
}

func TestAFirstWeekdayChangedAndRevertedWhileTheEditorIsOpenChangesNothing(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	period := h.cal.period

	h.tt.SetRegion(regionUS)
	h.tt.Frame()
	h.tt.SetRegion(regionDE)
	h.tt.Frame()
	h.cal.CloseComposer()
	h.tt.Frame()
	if h.cal.period != period {
		t.Errorf("a weekday that was changed and reverted moved the period to %v starting %v", h.cal.period.Start(), h.cal.period.FirstWeekday())
	}
}

func TestTheDayViewLeavesThePeriodAndTheAnchorAloneWhileTheEditorIsOpen(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.openNewEvent("Synthetic planning")
	period, anchor := h.cal.period, h.cal.anchor

	h.cal.showDay(period.Start().AddDays(3))
	h.tt.Frame()
	if h.cal.period != period || h.cal.anchor != anchor {
		t.Errorf("showDay moved the period to %v and the anchor to %v", h.cal.period.Start(), h.cal.anchor)
	}
}

func TestAnEventThatIsBeingWrittenCannotBeClosed(t *testing.T) {
	gate := make(chan struct{})
	var release sync.Once
	open := func() { release.Do(func() { close(gate) }) }
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			<-gate
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	// A failed assertion must not leave the write waiting. It runs before the
	// harness closes, which waits for the write.
	t.Cleanup(open)
	h.openNewEvent("Synthetic planning")
	h.click("Create event")
	h.waitFor("creating", func() bool { return h.tt.HasText("Creating event…") })

	h.cal.CloseComposer()
	if h.cal.composer == nil {
		t.Fatal("CloseComposer dropped the event while it is written")
	}
	// Create disables as the write starts, so the focus goes back to the panel.
	if err := h.tt.Focus(h.cal.composerLabel(h.cal.composer)); err != nil {
		t.Fatalf("focus the editor: %v", err)
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer == nil {
		t.Fatal("Escape in the editor dropped the event while it is written")
	}
	open()
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
}

func TestTheEditorLeavesRoomForTheRailInAWindowThatFits640ButNotTheRail(t *testing.T) {
	// 680 px holds the 640 px editor and the dialog margin, but not once the rail
	// and the scrim's padding are taken from it.
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	h := newHarnessSized(t, regionDE, account, 680, 700, ui.TesterOptions{}, nil)
	h.waitSynced()
	h.cal.OpenCreateComposer()
	h.waitFor("editor", func() bool { return h.tt.HasText("Create event") })

	// The panel's border adds 2 px to its body.
	limit := float32(680) - components.RailWidth - 2*composerBackdropPadding + 2
	if panel := h.editorBounds(); panel.W > limit {
		t.Errorf("the editor is %v px wide, want at most %v beside the rail", panel.W, limit)
	}
}
