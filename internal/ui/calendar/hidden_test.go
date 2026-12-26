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

	// A permission review hands the hidden view its account, after a load that
	// was denied. The view loads when it shows again, not now.
	h.cal.commit(func() { h.cal.status, h.cal.statusErr = statusFailed, appshared.ErrAccessDenied })
	h.cal.SetAccount(h.cal.account)
	h.tt.Frame()
	if h.cal.status != statusFailed {
		t.Fatalf("a hidden view started a load: status = %v", h.cal.status)
	}

	h.cal.Show("")
	h.waitSynced()
	if h.cal.composer == nil || h.cal.composer.subject != "Half typed" || !h.cal.HasUnsavedComposer() {
		t.Fatalf("the editor did not come back with what was typed: %+v", h.cal.composer)
	}
}

func TestAPermissionReviewReloadsACalendarThatShowsAgain(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.cal.Hide()
	h.cal.Show("")
	h.waitSynced()

	h.cal.commit(func() { h.cal.status, h.cal.statusErr = statusFailed, appshared.ErrAccessDenied })
	h.cal.SetAccount(h.cal.account)
	if h.cal.status == statusFailed {
		t.Fatal("a review that reached the Calendar after Show did not reload: it still counts as hidden")
	}
}

// openSlotEvent opens the editor from a grid slot, as its menu does.
func (h *harness) openSlotEvent(allDay bool) {
	h.t.Helper()
	h.waitSynced()
	h.cal.openCreateComposerAt(h.cal.period.Start(), 10*60, allDay)
	h.waitFor("editor", func() bool { return h.cal.composer != nil && h.tt.HasText("Create event") })
}

func TestAnEventOpenedFromAGridSlotHoldsUnsavedInputOnlyOnceEdited(t *testing.T) {
	for name, allDay := range map[string]bool{"timed": false, "all day": true} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.openSlotEvent(allDay)
			if h.cal.HasUnsavedComposer() {
				t.Fatal("a slot's new event with nothing typed holds unsaved input")
			}
			h.change(func() { h.cal.composer.subject = "Synthetic planning" })
			if !h.cal.HasUnsavedComposer() {
				t.Fatal("a typed subject is not held as unsaved input")
			}
		})
	}
}

func TestASentOrSettledEventHoldsNoUnsavedInput(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
		h.waitSynced()
		h.click("New event")
		h.tt.Type("Synthetic planning")
		h.click("Create event")
		h.waitFor("created", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseCreated })
		if h.cal.HasUnsavedComposer() {
			t.Fatal("an event that was created still holds unsaved input")
		}
	})
	t.Run("updated", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
		})
		h.openEditor("Synthetic standup")
		h.change(func() { h.cal.composer.subject = "Synthetic standup moved" })
		h.click("Save changes")
		h.waitFor("updated", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseUpdated })
		if h.cal.HasUnsavedComposer() {
			t.Fatal("an event that was updated still holds unsaved input")
		}
	})
	t.Run("deleted after edits", func(t *testing.T) {
		h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
			h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
		})
		h.openEditor("Synthetic standup")
		h.change(func() { h.cal.composer.subject = "Synthetic standup moved" })
		h.clickEditorButton("Delete…")
		h.waitFor("question", func() bool { return h.cal.composer != nil && h.cal.composer.confirmDelete })
		h.clickButton("Delete")
		h.waitFor("deleted", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseDeleted })
		if h.cal.HasUnsavedComposer() {
			t.Fatal("an event that was deleted still holds unsaved input")
		}
	})
	for name, phase := range map[string]composerPhase{"still unresolved": phaseStillUnresolved, "rejected": phaseRejected} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
			h.openNewEvent("Synthetic planning")
			if !h.cal.HasUnsavedComposer() {
				t.Fatal("a typed subject is not held as unsaved input")
			}
			h.change(func() { h.cal.composer.phase = phase })
			if h.cal.HasUnsavedComposer() {
				t.Fatalf("an event in phase %d still holds unsaved input", phase)
			}
		})
	}
}

func TestAnEditedFormThatFailedOrIsInvalidStillHoldsUnsavedInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  bool
		phase composerPhase
	}{
		{"new event invalid", false, phaseInvalidDraft},
		{"new event refused", false, phaseDraftFailed},
		{"loaded event invalid", true, phaseEditInvalid},
		{"loaded event update failed", true, phaseUpdateFailed},
		{"loaded event delete failed", true, phaseDeleteFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.seedDelta(h.event("standup", "Synthetic standup", 9*time.Hour))
			})
			if tc.edit {
				h.openEditor("Synthetic standup")
				h.change(func() { h.cal.composer.subject = "Synthetic standup moved" })
			} else {
				h.openNewEvent("Synthetic planning")
			}
			h.change(func() { h.cal.composer.phase = tc.phase })
			if !h.cal.HasUnsavedComposer() {
				t.Fatal("an edited form that failed or is invalid does not hold unsaved input")
			}
		})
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
