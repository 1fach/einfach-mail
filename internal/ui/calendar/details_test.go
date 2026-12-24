package calendar

import (
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

func TestCloseButtonClearsTheSelectionAndReturnsTheFocusToTheEvent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	h.mustHave(ui.RoleRegion, "Event details")
	h.clickButton("Close details")

	h.waitFor("details closed", func() bool {
		_, shown := h.tt.AccessByRole(ui.RoleRegion, "Event details")
		return !shown
	})
	if h.hasButton("Close details") || h.hasButton("Accept") {
		t.Errorf("the panel's buttons stay after it is closed; texts=%q", h.tt.Texts())
	}
	if !h.mustHave(ui.RoleButton, invitationRow).Focused {
		t.Error("the focus is not on the event whose details were closed")
	}
}

func TestDetailsSitBesideTheHeaderStripNotUnderIt(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	panel := h.mustHave(ui.RoleRegion, "Event details").Bounds
	sync := h.mustHave(ui.RoleButton, "Sync").Bounds
	if sync.X+sync.W > panel.X {
		t.Errorf("the Sync button (%+v) reaches over the details panel (%+v)", sync, panel)
	}
}

func TestInvitationDetailsListEachAttendeeWithTheirAnswer(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	h.waitFor("attendee", func() bool { return h.hasLabel("Accepted") })
	if h.hasLabel("Attendees (1)") {
		t.Error("the attendee list keeps a heading the design leaves out")
	}
}
