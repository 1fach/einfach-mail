package calendar

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

func TestAgendaNamesTodayInWordsBesideItsDate(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 2*24*time.Hour+9*time.Hour))
	})
	h.waitSynced()
	h.click("Agenda")
	h.waitFor("the event", func() bool { return h.tt.HasText("Synthetic standup") })

	h.mustHave(ui.RoleHeading, "Wednesday, January 9, Today")
	h.mustHave(ui.RoleHeading, "Monday, January 7")
	if !h.tt.HasText("Wednesday, January 9") || !h.tt.HasText("Today") {
		t.Errorf("today's heading does not show its date and Today; texts=%q", h.tt.Texts())
	}
}

func TestEmptyAgendaSaysWhyOnceInTheMiddleOfThePane(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("Agenda")

	message := h.mustHave(ui.RoleStatus, "No events this week.").Bounds
	if hasExactText(h, "No events") {
		t.Errorf("each empty day repeats what the pane already says; texts=%q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleHeading, "Monday, January 7"); ok {
		t.Error("an empty period lists its days")
	}
	// The pane runs from the sidebar toggle to Sync under the header strip.
	left, sync := h.mustHave(ui.RoleButton, "Hide sidebar").Bounds, h.mustHave(ui.RoleButton, "Sync").Bounds
	paneLeft, paneRight, paneTop, paneBottom := left.X, sync.X+sync.W, sync.Y+sync.H, float32(h.tt.Image().Bounds().Dy())
	centerX, centerY := message.X+message.W/2, message.Y+message.H/2
	if math.Abs(float64(centerX-(paneLeft+paneRight)/2)) > 12 || math.Abs(float64(centerY-(paneTop+paneBottom)/2)) > 60 {
		t.Errorf("the message is centered at (%.0f, %.0f), want the middle of the pane (%.0f, %.0f)",
			centerX, centerY, (paneLeft+paneRight)/2, (paneTop+paneBottom)/2)
	}
}
