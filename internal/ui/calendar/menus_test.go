package calendar

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

// rightClick opens the context menu of the element named name.
func (h *harness) rightClick(name string) {
	h.t.Helper()
	b := h.mustHave(ui.RoleButton, name).Bounds
	h.tt.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	h.tt.Frame()
}

// menu returns the labels of the items of the menu shown, "-" for a
// separator, or nil while none shows. The window draws its menus.
func (h *harness) menu() []string {
	var labels []string
	for _, item := range h.menuEntries() {
		if item.Role == ui.RoleSeparator {
			labels = append(labels, "-")
		} else {
			labels = append(labels, item.Name)
		}
	}
	return labels
}

func (h *harness) menuEntries() []ui.AccessInfo {
	var panel ui.Rect
	var entries []ui.AccessInfo
	open := false
	for _, info := range h.tt.AccessAll() {
		switch {
		case info.Role == ui.RoleMenu:
			panel, open = info.Bounds, true
		case !open:
		case info.Role == ui.RoleMenuItem:
			entries = append(entries, info)
		case info.Role == ui.RoleSeparator && info.Bounds.Y >= panel.Y && info.Bounds.Y < panel.Y+panel.H &&
			info.Bounds.X >= panel.X && info.Bounds.X < panel.X+panel.W:
			entries = append(entries, info)
		}
	}
	return entries
}

// menuItem returns the item of the menu shown that is labeled label.
func (h *harness) menuItem(label string) (ui.AccessInfo, bool) {
	for _, item := range h.menuEntries() {
		if item.Role == ui.RoleMenuItem && item.Name == label {
			return item, true
		}
	}
	return ui.AccessInfo{}, false
}

func (h *harness) closeMenu() {
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
}

// requireMenu fails unless the menu shown lists exactly want.
func (h *harness) requireMenu(want ...string) {
	h.t.Helper()
	if got := h.menu(); !slices.Equal(got, want) {
		h.t.Fatalf("menu = %q, want %q", got, want)
	}
}

// requireDisabledItem fails unless the item of the menu shown exists and cannot
// be chosen.
func (h *harness) requireDisabledItem(label string) {
	h.t.Helper()
	item, ok := h.menuItem(label)
	if !ok {
		h.t.Fatalf("menu %q has no %q", h.menu(), label)
	}
	if !item.Disabled {
		h.t.Fatalf("%q can be chosen although it must be disabled", label)
	}
}

func (h *harness) chooseItem(label string) {
	h.t.Helper()
	item, ok := h.menuItem(label)
	if !ok || item.Disabled {
		h.t.Fatalf("cannot choose %q; menu=%q", label, h.menu())
	}
	h.tt.ClickAt(ui.Point{X: item.Bounds.X + item.Bounds.W/2, Y: item.Bounds.Y + item.Bounds.H/2})
	h.tt.Frame()
}

// slotPoint is a point inside the hour that starts at hour of the day column of
// day, which the grid draws with its hours scrolled to the working day.
func (h *harness) slotPoint(day string, hour int) (x, y float32) {
	h.t.Helper()
	header := h.mustHave(ui.RoleHeading, day).Bounds
	axis, ok := h.tt.Find(hourLabel(hour, 24))
	if !ok {
		h.t.Fatalf("hour %d is not shown; texts=%q", hour, h.tt.Texts())
	}
	return header.X + header.W/2, axis.Y + axis.H/2 + 12
}

func TestOwnPrimaryEventMenuOffersOpenEditAndDelete(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("own", "Synthetic own", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic own") })

	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic own")
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
	if _, ok := h.cal.selected.Get(); ok {
		t.Fatal("opening the menu must not select the event")
	}

	h.chooseItem("Open details")
	if key, ok := h.cal.selected.Get(); !ok || key.eventID.Value() != "event-own" {
		t.Fatalf("selected = %v, %v", key, ok)
	}
	h.mustHave(ui.RoleRegion, "Event details")

	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic own")
	h.chooseItem("Edit event…")
	if h.cal.composer == nil || !h.cal.composer.edit {
		t.Fatal("Edit event… did not open the event")
	}
}

func TestEmptySlotMenuStartsAnEventAtTheClickedDayAndHour(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	x, y := h.slotPoint("Tuesday, January 8", 14)
	h.tt.RightClickAt(ui.Point{X: x, Y: y})
	h.tt.Frame()
	h.requireMenu("New event…", "New all-day event…", "-", "Go to Today", "Sync calendars")
	h.chooseItem("New event…")

	comp := h.cal.composer
	if comp == nil || comp.edit || comp.allDay {
		t.Fatalf("composer = %+v", comp)
	}
	if want := time.Date(2030, time.January, 8, 14, 0, 0, 0, time.UTC); !comp.start.Equal(want) {
		t.Fatalf("starts %v, want %v", comp.start, want)
	}
	if want := time.Date(2030, time.January, 8, 14, 30, 0, 0, time.UTC); !comp.end.Equal(want) {
		t.Fatalf("ends %v, want %v", comp.end, want)
	}
}

// rightClickSlot opens the menu of the empty hour of a day column.
func (h *harness) rightClickSlot(day string, hour int) {
	h.t.Helper()
	x, y := h.slotPoint(day, hour)
	h.tt.RightClickAt(ui.Point{X: x, Y: y})
	h.tt.Frame()
}

func TestInvitationMenuAnswersByOpeningTheDialogAndSendsNothing(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.rightClick(invitationRow)
	h.requireMenu("Open details", "-", "Accept", "Tentative", "Decline")
	h.chooseItem("Tentative")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	if h.cal.responder.action != 1 {
		t.Errorf("the dialog opened with answer %d, want Tentative (1)", h.cal.responder.action)
	}
	if h.provider.Count("RespondToInvitation") != 0 {
		t.Fatal("choosing an answer from the menu sent it before the person confirmed")
	}
}

func TestMenuOffersOnlyWhatTheEventAndAccountAllow(t *testing.T) {
	t.Run("a cancelled invitation can only be opened", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
				"event-gone": func(p *domaincalendar.OccurrencePatch) {
					p.SetIsOrganizer(domainshared.Some(false))
					p.SetMyResponse(domainshared.Some(domaincalendar.ResponseNotResponded))
					p.SetIsCancelled(true)
				},
			}, h.event("gone", "Synthetic meeting", 9*time.Hour))
		})
		h.waitSynced()
		h.waitFor("event", func() bool { return h.tt.HasText("Synthetic meeting") })
		h.rightClick(mondayMeetingRow)
		h.requireMenu("Open details")
	})
	t.Run("an account that cannot answer invitations sees no answers", func(t *testing.T) {
		h := newHarness(t, domainaccount.TimedCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
		h.waitSynced()
		h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
		h.rightClick(invitationRow)
		h.requireMenu("Open details")
		h.closeMenu()
		h.rightClick(meetingRow)
		h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
		h.requireDisabledItem("Edit event…")
		h.requireDisabledItem("Delete event…")
	})
	t.Run("an event of a secondary calendar can only be opened", func(t *testing.T) {
		h := newMultiCalendarHarness(t, nil)
		h.waitSynced()
		h.rightClick("Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
		h.requireMenu("Open details")
	})
	t.Run("a view-only account can only open its events", func(t *testing.T) {
		h := newHarness(t, domainaccount.ViewOnlyCalendarCapabilities(), func(h *harness) {
			h.seedDelta(h.event("v", "Synthetic readonly", 9*time.Hour))
		})
		h.waitSynced()
		h.waitFor("event", func() bool { return h.tt.HasText("Synthetic readonly") })
		h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic readonly")
		h.requireMenu("Open details")
	})
}

func TestEditAndDeleteAreDisabledUntilTheViewMayWrite(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("own", "Synthetic own", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic own") })
	h.change(func() { h.cal.writeReadiness = appshared.CalendarAccountSyncRequired })
	h.tt.Frame()

	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic own")
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
	h.requireDisabledItem("Edit event…")
	h.requireDisabledItem("Delete event…")
	h.closeMenu()

	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireDisabledItem("New event…")
	h.requireDisabledItem("New all-day event…")
	if h.cal.composer != nil {
		t.Fatal("a disabled item opened the composer")
	}
}

func TestDeletingARepeatingEventFromTheMenuAsksWhichPartFirst(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance)
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
	h.rightClick(seriesLabel)
	h.chooseItem("Delete event…")
	h.waitFor("scope choice", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseChooseScope })
	if h.provider.Count("DeleteEvent") != 0 || h.provider.Count("DeleteSeriesMaster") != 0 {
		t.Fatal("the menu deleted a repeating event before the person chose a part and confirmed")
	}
}

func TestDeletingFromTheMenuStillAsksForConfirmation(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("d", "Synthetic obsolete", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic obsolete") })
	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic obsolete")
	h.chooseItem("Delete event…")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Delete “Synthetic obsolete”?") })
	if h.provider.Count("DeleteEvent") != 0 {
		t.Fatal("the menu deleted the event without a confirmation")
	}
	h.click("Delete")
	h.waitFor("deleted", func() bool { return h.provider.Count("DeleteEvent") == 1 })
}

func TestSlotMenuDisablesWhatDoesNotApply(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	// The week shows today, so Go to Today has nothing to do.
	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireDisabledItem("Go to Today")
	h.closeMenu()

	h.click("Next week")
	h.waitSynced()
	h.rightClickSlot("Tuesday, January 15", 14)
	h.chooseItem("Go to Today")
	if !h.cal.showsToday() {
		t.Fatal("Go to Today did not return to the current week")
	}

	// A running sync disables Sync calendars until it ends.
	h.change(func() { h.cal.status = statusSyncing })
	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireDisabledItem("Sync calendars")
}

func TestViewOnlyAccountCannotStartAnEventFromASlot(t *testing.T) {
	h := newHarness(t, domainaccount.ViewOnlyCalendarCapabilities(), nil)
	h.waitSynced()
	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireDisabledItem("New event…")
	if h.cal.composer != nil {
		t.Fatal("a view-only account opened the composer from a slot")
	}
}

func TestAccountWithoutAllDayEventsHasNoAllDayItem(t *testing.T) {
	h := newHarness(t, domainaccount.TimedCalendarCapabilities(), nil)
	h.waitSynced()
	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireMenu("New event…", "-", "Go to Today", "Sync calendars")
}

func TestSlotMenuOfASavedCreationResolvesItInsteadOfStartingAnother(t *testing.T) {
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
		return h.tt.HasText("The saved draft remains unresolved.") || h.cal.composer.phase == phaseStillUnresolved || h.cal.composer.phase == phasePendingUnresolved
	})
	h.click("Cancel")
	h.waitFor("pending", func() bool { return h.cal.pendingCreation.IsSome() })

	h.rightClickSlot("Tuesday, January 8", 14)
	h.requireMenu("Check event status…", "-", "Go to Today", "Sync calendars")
	h.chooseItem("Check event status…")
	h.mustHave(ui.RoleDialog, "")
	if h.provider.Count("CreateEvent") != 1 {
		t.Fatalf("CreateEvent calls = %d, want the one that was never repeated", h.provider.Count("CreateEvent"))
	}
}

func TestAllDayRowAndMonthDaysOpenTheMenuOfTheirDay(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	thursday := h.mustHave(ui.RoleHeading, "Thursday, January 10").Bounds
	h.tt.RightClickAt(ui.Point{X: thursday.X + thursday.W/2, Y: grid.Y + wantDayHeaderHeight + wantAllDayRowHeight/2})
	h.tt.Frame()
	h.chooseItem("New all-day event…")
	if comp := h.cal.composer; comp == nil || !comp.allDay || comp.start.Format(time.DateOnly) != "2030-01-10" {
		t.Fatal("the all-day row's menu did not open an all-day event on Thursday, January 10")
	}
	h.cal.CloseComposer()
	h.tt.Frame()

	h.switchTo("Month", PeriodMonth)
	number := h.mustHave(ui.RoleButton, "Tuesday, January 15").Bounds
	h.tt.RightClickAt(ui.Point{X: number.X + number.W + 40, Y: number.Y + number.H/2})
	h.tt.Frame()
	h.requireMenu("New event…", "New all-day event…", "-", "Go to Today", "Sync calendars")
	h.chooseItem("New event…")
	comp := h.cal.composer
	if comp == nil || comp.allDay || !comp.start.Equal(time.Date(2030, time.January, 15, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("a month day's menu opened %+v, want a timed event on January 15 at 09:00", comp)
	}
}

func TestMonthPaddingDaysHaveNoMenu(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.switchTo("Month", PeriodMonth)
	number := h.mustHave(ui.RoleButton, "Monday, December 31, outside the shown month").Bounds
	h.tt.RightClickAt(ui.Point{X: number.X + number.W + 40, Y: number.Y + number.H/2})
	h.tt.Frame()
	if got := h.menu(); len(got) != 0 {
		t.Fatalf("a day outside the shown month offers %q", got)
	}
}

func TestEveryEventSurfaceHasTheEventMenu(t *testing.T) {
	h := newOverflowHarness(t)
	h.rightClick("Monday, January 7, All day, Mon one")
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
	h.closeMenu()

	h.click("Agenda")
	row, ok := h.tt.AccessByRole(ui.RoleListItem, "Tuesday, January 8, 09:00 UTC–10:00 UTC, Standup")
	if !ok {
		t.Fatalf("no agenda row; texts=%q", h.tt.Texts())
	}
	h.tt.RightClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
	h.tt.Frame()
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
}

func TestMonthChipHasTheEventMenu(t *testing.T) {
	h := monthHarness(t, regionDE)
	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Monday review")
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
}

func TestKeyboardOpensAndDrivesTheEventMenu(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("own", "Synthetic own", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic own") })
	const name = "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic own"
	h.tabTo(name)

	h.tt.Key(0, ui.KeyContextMenu)
	h.tt.Frame()
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")
	// Rebuilding the menu on later frames must not move the focus the menu has.
	h.tt.Frame()
	h.tt.Frame()
	h.requireMenu("Open details", "Edit event…", "-", "Delete event…")

	h.tt.Key(0, ui.KeyDown)
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	// The first item has the focus when the menu opens, so Down reaches Edit event….
	if h.cal.composer == nil || !h.cal.composer.edit {
		t.Fatalf("Down and Enter did not choose Edit event…; menu=%q", h.menu())
	}
	if got := h.menu(); len(got) != 0 {
		t.Errorf("the menu stays open after choosing: %q", got)
	}
}

func TestDeleteEventIsTheOnlyRedItemOfTheMenu(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("own", "Synthetic own", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic own") })
	// Monday's column holds no red of its own: the current-time line is Wednesday's.
	red := func() int {
		img := h.tt.Image()
		n := 0
		for y := 0; y < 900; y++ {
			for x := 304; x < 600; x++ {
				if near(img.RGBAAt(x, y), theme.Light().Danger.Base) {
					n++
				}
			}
		}
		return n
	}
	if got := red(); got != 0 {
		t.Fatalf("%d red pixels before the menu opens", got)
	}
	h.rightClick("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic own")
	if got := red(); got == 0 {
		t.Error("Delete event… is not drawn in the danger color")
	}
}

func TestInvitationAnswersAreDisabledUntilTheViewMayWrite(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.cal.writeReadiness = appshared.CalendarAccountSyncRequired
	h.tt.Frame()

	h.rightClick(invitationRow)
	h.requireMenu("Open details", "-", "Accept", "Tentative", "Decline")
	for _, answer := range []string{"Accept", "Tentative", "Decline"} {
		h.requireDisabledItem(answer)
	}
}

func TestTheCurrentTimeLineAndDotLetARightClickReachTheSlotUnderThem(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	line := h.mustHave(ui.RoleSeparator, "Current time 10:00").Bounds
	for name, point := range map[string][2]float32{
		"line": {line.X + line.W/2, line.Y + line.H/2},
		"dot":  {line.X + 3, line.Y + line.H + 2},
	} {
		h.tt.RightClickAt(ui.Point{X: point[0], Y: point[1]})
		h.tt.Frame()
		if got := h.menu(); len(got) == 0 || got[0] != "New event…" {
			t.Errorf("a right-click on the now %s opens %q, want the slot menu", name, got)
		}
		h.closeMenu()
	}
}
