package calendar

import (
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestDeleteQuestionStartsOnCancelAndEscapeKeepsTheEvent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Edit…")
	h.waitFor("editor", func() bool { return h.tt.HasText("Save changes") })
	h.clickEditorButton("Delete…")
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

func TestDeleteFromTheDetailsShowsTheQuestionAloneWithTheFocusOnCancel(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Delete…")
	h.waitFor("question", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })

	if h.tt.HasText("Save changes") || h.tt.HasText("All day") {
		t.Fatalf("the editor shows under the question; texts=%q", h.tt.Texts())
	}
	if !h.tt.Focused("Cancel") {
		t.Fatal("Enter on the delete question would not cancel")
	}
	h.tt.Type("ZZ")
	if h.cal.composer.subject != "Synthetic meeting" {
		t.Fatalf("typing changed the title to %q", h.cal.composer.subject)
	}
	if !h.tt.HasText("Delete “Synthetic meeting”?") {
		t.Fatal("typing closed the question")
	}

	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.composer != nil || h.tt.HasText("Delete “Synthetic meeting”?") || h.provider.Count("DeleteEvent") != 0 {
		t.Fatalf("Escape left the dialog open or deleted; deletes = %d", h.provider.Count("DeleteEvent"))
	}
	if !h.mustHave(ui.RoleButton, "Delete…").Focused {
		t.Error("after Escape the focus is not back on the Delete… that asked")
	}
}

func TestCancellingTheDeleteQuestionFromTheDetailsReturnsTheFocusToDelete(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Delete…")
	h.waitFor("question", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })
	h.clickButton("Cancel")
	h.tt.Frame()
	if h.cal.composer != nil || h.tt.HasText("Delete “Synthetic meeting”?") {
		t.Fatalf("Cancel left the dialog open; texts=%q", h.tt.Texts())
	}
	if !h.mustHave(ui.RoleButton, "Delete…").Focused {
		t.Error("after Cancel the focus is not back on the Delete… that asked")
	}
}

// The focus is given back in a posted call, so the details may have closed or
// shown another event by the time it runs.
func TestTheFocusGivenBackToDeleteIsHarmlessOnceTheDetailsChanged(t *testing.T) {
	for name, change := range map[string]func(h *harness){
		"details closed":      func(h *harness) { h.change(func() { h.cal.selected = domainshared.None[agendaKey]() }) },
		"another event shown": func(h *harness) { h.click(invitationRow) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
			h.waitSynced()
			h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
			h.click(meetingRow)
			h.click("Delete…")
			h.waitFor("question", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })
			h.clickButton("Cancel")
			h.tt.Frame()
			change(h)
			h.cal.deleteButton.Focus()
			h.tt.Frame()
			if h.provider.Count("DeleteEvent") != 0 || h.cal.composer != nil {
				t.Errorf("giving the focus back deleted or asked again; deletes = %d", h.provider.Count("DeleteEvent"))
			}
			if name == "details closed" && h.tt.Focused("Delete…") {
				t.Error("the focus went to a Delete… button that is gone")
			}
		})
	}
}

func TestDeleteFromTheDetailsDeletesOnceOnConfirm(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Delete…")
	h.waitFor("question", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })
	h.clickButton("Delete")
	h.waitFor("deleted", func() bool { return h.provider.Count("DeleteEvent") == 1 })
}

func TestDeleteOfARepeatingEventAsksWhichPartToDelete(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedSeriesEvent(domaincalendar.OccurrenceSeriesInstance) })
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic standup") })
	h.click(seriesLabel)
	h.click("Delete…")
	h.waitFor("scope", func() bool { return h.tt.HasText("Delete repeating event") })
	if !h.tt.HasText("This is a repeating event. Which part do you want to delete?") || h.tt.HasText("Edit repeating event") {
		t.Fatalf("texts=%q", h.tt.Texts())
	}
}
