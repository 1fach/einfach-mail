package calendar

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appcalendar "einfach-mail/internal/application/calendar"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

const (
	wantDayHeaderHeight = 48
	wantHourHeight      = 64
	wantAllDayRowHeight = 32
	wantDetailsWidth    = 296
)

func TestDayHeadersAreOneLineAndFortyEightPixelsTall(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()

	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	for _, day := range []string{"Monday, January 7", "Tuesday, January 8", "Friday, January 11", "Wednesday, January 9, today"} {
		// "Mon 11" is one line, centered in the 48 px band at the grid's top.
		header := h.mustHave(ui.RoleHeading, day).Bounds
		if header.H >= wantDayHeaderHeight/2 {
			t.Errorf("%s header is %v px tall, want one line", day, header.H)
		}
		if centre, want := header.Y+header.H/2, grid.Y+wantDayHeaderHeight/2; centre < want-1 || centre > want+1 {
			t.Errorf("%s header is centered at y=%v, want %v", day, centre, want)
		}
	}
	// Only today's number sits on the accent pill.
	p := theme.Light()
	today := h.mustHave(ui.RoleHeading, "Wednesday, January 9, today").Bounds
	if !h.hasPixel(today, p.Primary) {
		t.Error("today's header has no accent pill")
	}
	if other := h.mustHave(ui.RoleHeading, "Monday, January 7").Bounds; h.hasPixel(other, p.Primary) {
		t.Error("another day's header has an accent pill")
	}
}

func TestHoursAreSixtyFourPixelsApartAndEightToSixFits(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		start := h.view.Range().Start()
		events := []domaincalendar.Occurrence{
			allDayOccurrence(t, h.view, "release", "Release Prep", start.Add(48*time.Hour), start.Add(72*time.Hour)),
			h.event("standup", "Standup", 9*time.Hour),
		}
		h.provider.Strategy = appcalendar.SyncBySnapshot
		h.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
			return appcalendar.SnapshotResponse{Occurrences: events}, nil
		}
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Standup") })

	at := func(label string) ui.Rect {
		r, ok := h.tt.Find(label)
		if !ok {
			t.Fatalf("no %s hour label; texts=%q", label, h.tt.Texts())
		}
		return r
	}
	twelve, thirteen := at("12:00"), at("13:00")
	if got := thirteen.Y - twelve.Y; got != wantHourHeight {
		t.Errorf("hour labels are %v px apart, want %v", got, wantHourHeight)
	}
	// The working day is on screen at once at the default window size.
	eight, six := at("08:00"), at("18:00")
	if got := six.Y - eight.Y; got != 10*wantHourHeight {
		t.Errorf("8 AM and 6 PM are %v px apart, want %v", got, 10*wantHourHeight)
	}
	if six.Y+six.H > 900 {
		t.Errorf("the 6 PM label ends at y=%v, below the 900 px window", six.Y+six.H)
	}

	// The all-day row is one chip tall under the day headers.
	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	chip := h.mustHave(ui.RoleButton, "Wednesday, January 9, All day, Release Prep").Bounds
	rowTop := grid.Y + wantDayHeaderHeight
	if chip.Y < rowTop || chip.Y+chip.H > rowTop+wantAllDayRowHeight {
		t.Errorf("the all-day chip %+v is not inside the %v px row starting at y=%v", chip, wantAllDayRowHeight, rowTop)
	}
	if axis, _ := h.tt.Find("All day"); axis.Y < rowTop || axis.Y+axis.H > rowTop+wantAllDayRowHeight {
		t.Errorf("the All day label %+v is not inside the row", axis)
	}
}

func TestDetailsPanelIsACardOfFixedWidthWithPinnedActions(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event := h.event("big", "Synthetic meeting", 9*time.Hour)
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-big": func(p *domaincalendar.OccurrencePatch) {
				p.SetIsOrganizer(domainshared.Some(true))
				var attendees []domaincalendar.Attendee
				for i := range 12 {
					attendees = append(attendees, syntheticAttendee(t, fmt.Sprintf("user%d@example.test", i),
						domaincalendar.AttendeeRequired, domaincalendar.ResponseNone))
				}
				p.SetAttendees(attendees)
			},
		}, event)
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic meeting") })
	if _, ok := h.tt.AccessByRole(ui.RoleRegion, "Event details"); ok {
		t.Fatal("details are shown with nothing selected")
	}
	h.click(mondayMeetingRow)
	h.waitFor("count", func() bool { return h.tt.HasText("Attendees (12)") })

	details := h.mustHave(ui.RoleRegion, "Event details").Bounds
	// The region is the padded column inside the panel's scroll: it is as wide
	// as the panel, less its hairline and a scrollbar.
	if details.W > wantDetailsWidth || details.W < wantDetailsWidth-24 {
		t.Errorf("the details region is %v px wide, want about the panel's %v", details.W, wantDetailsWidth)
	}
	p := theme.Light()
	panelLeft := float32(1400 - wantDetailsWidth)
	h.requirePixel("panel surface", panelLeft+wantDetailsWidth/2, details.Y+details.H-2, p.Card)
	if hairline, inside := h.pixelAt(panelLeft, 450), h.pixelAt(panelLeft+10, 450); hairline == inside {
		t.Errorf("no hairline on the panel's left edge: %v beside %v", hairline, inside)
	}

	edit, remove := h.mustHave(ui.RoleButton, "Edit…").Bounds, h.mustHave(ui.RoleButton, "Delete…").Bounds
	if edit.Y+edit.H > 900 || remove.Y+remove.H > 900 {
		t.Errorf("the actions are pushed below the window by 12 attendees: edit %+v, delete %+v", edit, remove)
	}
	if edit.Y != remove.Y {
		t.Errorf("Edit… (y=%v) and Delete… (y=%v) are not on one row", edit.Y, remove.Y)
	}
}

func TestSecondaryCalendarDetailsHaveNoActionsAndAReadOnlyNote(t *testing.T) {
	h := newMultiCalendarHarness(t, nil)
	h.waitSynced()
	h.click("Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic release, Team Releases")
	h.mustHave(ui.RoleRegion, "Event details")
	if !h.tt.HasText(secondaryReadOnlyNote) {
		t.Errorf("no read-only note; texts=%q", h.tt.Texts())
	}
	for _, name := range []string{"Edit…", "Delete…", "Accept", "Tentative", "Decline"} {
		if h.hasButton(name) {
			t.Errorf("a secondary calendar's event offers %q", name)
		}
	}
}

func TestMonthGridSitsOnTheCardSurface(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.switchTo("Month", PeriodMonth)
	grid := h.mustHave(ui.RoleGrid, "Month grid").Bounds
	if !h.hasPixel(ui.Rect{X: grid.X, Y: grid.Y + grid.H - 2, W: grid.W, H: 2}, theme.Light().Card) {
		t.Error("the month grid is not drawn on the card surface")
	}
}

func TestWeekGridSitsOnTheCardSurface(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	grid := h.mustHave(ui.RoleGroup, "Week grid").Bounds
	h.requirePixel("grid column", grid.X+grid.W-4, grid.Y+grid.H-4, theme.Light().Card)
}
