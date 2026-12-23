package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

const standupCard = "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic standup"

func TestSelectionAndSyncKeepTheGridItsScrollAndFocus(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
	card := h.mustHave(ui.RoleButton, standupCard).Bounds
	h.tt.Scroll(ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2}, 0, 100)
	h.tt.Frame()
	scrolled := h.mustHave(ui.RoleButton, standupCard).Bounds
	if scrolled.Y >= card.Y {
		t.Fatalf("the hours did not scroll: card at %v, was %v", scrolled.Y, card.Y)
	}
	seen := len(h.tt.Remakes())

	h.clickButton(standupCard)
	h.click("Sync")
	h.waitSynced()
	h.tt.Frame()

	if got := h.mustHave(ui.RoleButton, standupCard).Bounds.Y; got != scrolled.Y {
		t.Errorf("card moved from %v to %v: the scroll was lost", scrolled.Y, got)
	}
	h.change(func() { h.cal.eventFocus.Focus(h.cal.drawnOf(h.cal.periodAgenda().events[0].key)) })
	h.change(func() { h.cal.status = statusSyncing })
	h.change(func() { h.cal.status = statusUpToDate })
	if !h.tt.Focused(standupCard) {
		t.Error("the card lost the focus while the view changed around it")
	}
	for _, remake := range h.tt.Remakes()[seen:] {
		if remake.Remade() {
			t.Errorf("%s made %d nodes anew (%s)", remake.At, remake.Made, remake.Cause)
		}
	}
}

func TestNowLineAndTodayMoveWhileTheWindowIsIdle(t *testing.T) {
	start := time.Date(2030, time.January, 9, 23, 58, 0, 0, time.Local)
	h := newHarnessSized(t, regionDE, domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()),
		1400, 900, ui.TesterOptions{Now: start}, func(h *harness) { h.windowTime = true })
	// The view starts on the machine's day, before it has a window.
	h.cal.ShowDate(date(2030, time.January, 9))
	h.waitSynced()
	h.mustHave(ui.RoleSeparator, "Current time 23:58")
	h.mustHave(ui.RoleHeading, "Wednesday, January 9, today")

	h.tt.Advance(time.Minute)
	h.mustHave(ui.RoleSeparator, "Current time 23:59")

	h.tt.Advance(2 * time.Minute)
	h.mustHave(ui.RoleHeading, "Thursday, January 10, today")
	h.mustHave(ui.RoleSeparator, "Current time 00:01")
}

func TestABackgroundResultLeavesTheTypedTitleAlone(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event…")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.tt.Type("Half typed")
	h.tt.Frame()

	h.cal.postUI(func() { h.cal.status = statusSyncing })
	h.waitFor("result", func() bool { return h.cal.status == statusSyncing })
	h.tt.Type(" title")
	h.tt.Frame()

	if h.cal.composer.subject != "Half typed title" {
		t.Fatalf("subject = %q", h.cal.composer.subject)
	}
}

func TestEscapeClosesTheDeleteAlertButNotItsDialog(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.openEditor("Synthetic standup")
	for range 2 {
		h.click("Delete…")
		if !h.cal.composer.confirmDelete {
			t.Fatal("Delete… did not ask")
		}
		h.tt.Key(0, ui.KeyEscape)
		h.tt.Frame()
		if h.cal.composer == nil || h.cal.composer.confirmDelete {
			t.Fatal("Escape should close only the alert")
		}
	}
	if h.provider.Count("DeleteEvent") != 0 {
		t.Fatal("Escape deleted the event")
	}
}
