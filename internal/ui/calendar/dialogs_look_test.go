package calendar

import (
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

func TestDeleteQuestionStartsOnCancelAndEscapeKeepsTheEvent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Edit…")
	h.waitFor("editor", func() bool { return h.tt.HasText("Save changes") })
	h.clickButton("Delete…")
	h.waitFor("question", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })

	if !h.tt.Focused("Cancel") {
		t.Fatal("Enter on the delete question would not cancel")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.tt.HasText("Delete “Synthetic meeting”?") || h.provider.Count("DeleteEvent") != 0 {
		t.Fatalf("Escape did not close the question without deleting; deletes = %d", h.provider.Count("DeleteEvent"))
	}
}

func TestInvitationQuestionStartsOnItsConfirmButton(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	h.cal.composer.subject = "Synthetic planning"
	h.cal.composer.attendees.input = "ada@example.test"
	h.clickButton("Add attendee")
	h.click("Create event")
	h.waitFor("question", func() bool { return h.tt.HasText("Send invitations?") })

	if !h.tt.Focused("Send invitations") {
		t.Fatal("Enter on the invitation question would not send the invitations")
	}
}

func TestScopeQuestionOrdersCancelBeforeTheTwoChoices(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance) })
	h.openSeriesDialog()

	var order []string
	for _, info := range h.tt.AccessAll() {
		switch info.Name {
		case "Cancel", "This occurrence", "Entire series":
			if info.Role == ui.RoleButton {
				order = append(order, info.Name)
			}
		}
	}
	want := []string{"Cancel", "This occurrence", "Entire series"}
	if len(order) != len(want) {
		t.Fatalf("buttons = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("buttons = %v, want %v", order, want)
		}
	}
}
