package calendar

import (
	"testing"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

func TestANewEventHoldsUnsavedInputOnlyOnceSomethingIsTyped(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	if h.cal.HasUnsavedComposer() {
		t.Fatal("a new event with nothing typed holds unsaved input")
	}

	h.tt.Type("Synthetic planning")
	h.tt.Frame()
	if !h.cal.HasUnsavedComposer() {
		t.Fatal("a typed subject is not held as unsaved input")
	}
}

func TestAnEditedEventHoldsUnsavedInputUntilItsValuesAreLoadedAgain(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
	})
	h.openEditor("Synthetic standup")
	if h.cal.HasUnsavedComposer() {
		t.Fatal("a loaded event that nobody edited holds unsaved input")
	}

	loaded := h.cal.composer.subject
	h.change(func() { h.cal.composer.subject = "Synthetic standup moved" })
	if !h.cal.HasUnsavedComposer() {
		t.Fatal("an edited subject is not held as unsaved input")
	}

	h.change(func() { h.cal.composer.subject = loaded })
	if h.cal.HasUnsavedComposer() {
		t.Fatal("an edit undone to the loaded value still holds unsaved input")
	}
}

func TestAHiddenCalendarStartsNoLoadAndShowsItsEditorAgain(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.tt.Type("Half typed")
	h.tt.Frame()

	h.cal.Hide()
	h.tt.Frame()
	loads := h.provider.Count("CalendarDeltaPage")

	// A permission review hands the hidden view its account, after a load that
	// was denied. The view loads when it shows again, not now.
	h.cal.commit(func() { h.cal.status, h.cal.statusErr = statusFailed, appshared.ErrAccessDenied })
	h.cal.SetAccount(h.cal.account)
	h.tt.Frame()
	if got := h.provider.Count("CalendarDeltaPage"); got != loads {
		t.Fatalf("a hidden view loaded %d times while hidden", got-loads)
	}

	h.cal.Show("")
	h.waitSynced()
	if got := h.provider.Count("CalendarDeltaPage"); got == loads {
		t.Fatal("the view did not load when it showed again")
	}
	if h.cal.composer == nil || h.cal.composer.subject != "Half typed" || !h.cal.HasUnsavedComposer() {
		t.Fatalf("the editor did not come back with what was typed: %+v", h.cal.composer)
	}
}

func TestRemovingAndReplacingAnAttendeeOfALoadedEventStillHoldsUnsavedInput(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event := h.event("standup", "Synthetic standup", 9*time.Hour)
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-standup": func(p *domaincalendar.OccurrencePatch) {
				p.SetAttendees([]domaincalendar.Attendee{
					syntheticAttendee(h.t, "ada@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
					syntheticAttendee(h.t, "grace@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
				})
			},
		}, event)
	})
	h.openEditor("Synthetic standup")
	h.waitMeetingSupport(meetingSupportAllowed)
	form := &h.cal.composer.attendees
	if len(form.list) != 2 || h.cal.HasUnsavedComposer() {
		t.Fatalf("loaded attendees = %d, unsaved = %t: want two and none", len(form.list), h.cal.HasUnsavedComposer())
	}

	h.clickButton("Remove ada@example.test")
	form.input = "lin@example.test"
	h.clickButton("Add attendee")
	if len(form.list) != 2 || form.list[1].Address().Value() != "lin@example.test" {
		t.Fatalf("the replacement was not added: %d attendees", len(form.list))
	}
	if !h.cal.HasUnsavedComposer() {
		t.Fatal("a removed and replaced attendee is not held as unsaved input")
	}
	want := []string{"ada@example.test", "grace@example.test"}
	for i, attendee := range h.cal.composer.baseline.attendees {
		if i >= len(want) || attendee.Address().Value() != want[i] {
			t.Fatalf("the baseline changed: attendee %d is %q", i, attendee.Address().Value())
		}
	}
}
