package calendar

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func syntheticReminder(t *testing.T, minutes int) domaincalendar.Reminder {
	t.Helper()
	return applicationtest.Must(domaincalendar.NewReminder(minutes))
}

func (h *harness) seedDeltaWithDetails(id, subject string, minutes int, provider domaincalendar.OnlineMeetingProvider) domaincalendar.Occurrence {
	h.t.Helper()
	event := h.event(id, subject, 9*time.Hour)
	start, end, _ := event.Time().Timed()
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(false)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(event.Subject())
	patch.SetTime(timePatch)
	if minutes != noReminder {
		patch.SetReminder(domainshared.Some(syntheticReminder(h.t, minutes)))
	}
	if provider.Valid() {
		patch.SetOnlineMeeting(true)
		patch.SetOnlineMeetingProvider(domainshared.Some(provider))
	}
	link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
	page := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{domaincalendar.NewUpsertChange(event.ID(), patch)},
		domaincalendar.CompletedDeltaRound(link))
	h.provider.Deltas = append(h.provider.Deltas, applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(page, 64),
	})
	return event
}

func (h *harness) waitMeetingSupport(want meetingAvailability) {
	h.t.Helper()
	h.waitFor("online meeting support", func() bool {
		return h.cal.composer != nil && h.cal.composer.meetingSupport == want && h.provider.Count("CalendarOnlineMeetingSupport") == 1
	})
}

func (h *harness) openEditor(label string) {
	h.t.Helper()
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText(label) })
	h.click("Monday, January 7, 09:00 UTC–10:00 UTC, " + label)
	h.click("Edit…")
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
}

func TestComposerSendsTheReminderAndOnlineMeetingTheFormSpecifies(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare      func(h *harness)
		wantReminder domaincalendar.ReminderSetting
		wantMeeting  domaincalendar.OnlineMeetingSettingKind
	}{
		"untouched form specifies nothing": {
			prepare: func(*harness) {},
		},
		"reminder chosen": {
			prepare: func(h *harness) {
				h.cal.composer.reminderChoice = reminderLeadLabel(15)
			},
			wantReminder: domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(15))),
		},
		"reminder at the start": {
			prepare: func(h *harness) {
				h.cal.composer.reminderChoice = reminderLeadLabel(0)
			},
			wantReminder: domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(0))),
		},
		"reminder cleared": {
			prepare: func(h *harness) {
				h.cal.composer.reminderChoice = reminderNoneLabel
			},
			wantReminder: domaincalendar.ClearReminder(),
		},
		"online meeting": {
			prepare: func(h *harness) {
				h.waitMeetingSupport(meetingSupportAllowed)
				h.clickSwitch("Online meeting")
			},
			wantMeeting: domaincalendar.OnlineMeetingOn,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []domaincalendar.EventCreation
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
					sent = append(sent, creation)
					return applicationtest.CreatedOccurrence(creation, "created"), nil
				}
			})
			h.waitSynced()
			h.click("New event")
			h.waitMeetingSupport(meetingSupportAllowed)
			tc.prepare(h)
			h.cal.composer.subject = "Synthetic planning"
			h.click("Create event")
			h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
			if len(sent) != 1 {
				t.Fatalf("CreateEvent calls = %d, want 1", len(sent))
			}
			draft := sent[0].Draft()
			if draft.Reminder() != tc.wantReminder {
				t.Errorf("reminder = %v, want %v", draft.Reminder(), tc.wantReminder)
			}
			if got := draft.OnlineMeeting().Kind(); got != tc.wantMeeting {
				t.Errorf("online meeting = %v, want %v", got, tc.wantMeeting)
			}
		})
	}
}

func TestComposerSaysWhyOnlineMeetingsAreUnavailable(t *testing.T) {
	for name, tc := range map[string]struct {
		caps    domainaccount.CalendarCapabilities
		prepare func(h *harness)
		want    meetingAvailability
		note    string
	}{
		"organization does not allow them": {
			caps:    domainaccount.FullCalendarCapabilities(),
			prepare: func(h *harness) { h.provider.OnlineMeetingSupport = domaincalendar.UnsupportedOnlineMeetings() },
			want:    meetingSupportDenied,
			note:    meetingDeniedNote,
		},
		"the check failed": {
			caps:    domainaccount.FullCalendarCapabilities(),
			prepare: func(h *harness) { h.provider.OnlineMeetingSupportErr = appshared.ErrServiceUnavailable },
			want:    meetingSupportFailed,
			note:    meetingCheckFailedNote,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.caps, tc.prepare)
			h.waitSynced()
			h.click("New event")
			h.waitMeetingSupport(tc.want)
			h.waitFor("note", func() bool { return h.tt.HasText(tc.note) })
			if info := h.mustHave(ui.RoleSwitch, "Online meeting"); !info.Disabled {
				t.Error("the Online meeting box can be changed while meetings are unavailable")
			}
			h.cal.composer.subject = "Synthetic planning"
			h.click("Create event")
			h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
			if got := h.provider.Count("CreateEvent"); got != 1 {
				t.Fatalf("CreateEvent calls = %d, want 1", got)
			}
		})
	}
}

func TestComposerOffersRemindersAndOnlineMeetingsOnlyWithTheirCapabilities(t *testing.T) {
	for name, tc := range map[string]struct {
		caps          domainaccount.CalendarCapabilities
		wantPicker    bool
		wantMeeting   bool
		wantSupportRq int
	}{
		"graph":                 {domainaccount.FullCalendarCapabilities(), true, true, 1},
		"timed-only (ews-like)": {domainaccount.TimedCalendarCapabilities(), false, false, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.caps, nil)
			h.waitSynced()
			h.click("New event")
			h.mustHave(ui.RoleDialog, "")
			if _, found := h.tt.AccessByRole(ui.RoleSwitch, "Online meeting"); found != tc.wantMeeting {
				t.Errorf("Online meeting box present = %v, want %v", found, tc.wantMeeting)
			}
			if got := h.tt.HasText(reminderDefaultLabel); got != tc.wantPicker {
				t.Errorf("reminder picker present = %v, want %v", got, tc.wantPicker)
			}
			if !tc.wantPicker && !h.tt.HasText(remindersUnavailableNote) {
				t.Error("an account without reminders does not say so")
			}
			if !tc.wantMeeting && !h.tt.HasText(meetingsUnavailableNote) {
				t.Error("an account without online meetings does not say so")
			}
			if tc.wantMeeting {
				h.waitMeetingSupport(meetingSupportAllowed)
			}
			if got := h.provider.Count("CalendarOnlineMeetingSupport"); got != tc.wantSupportRq {
				t.Errorf("support checks = %d, want %d", got, tc.wantSupportRq)
			}
			h.cal.workers.Wait()
			h.tt.Frame()
			if tc.wantSupportRq == 0 && h.cal.composer.meetingSupport != meetingSupportChecking {
				t.Error("an account that cannot write online meetings started a support check")
			}
		})
	}
}

func TestPolicyRefusalOfAnOnlineMeetingIsExplainedAndLeavesNothingPending(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, fmt.Errorf("%w: %w", appcalendar.ErrEventCreationRejected, appcalendar.ErrOnlineMeetingRejected)
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.clickSwitch("Online meeting")
	h.cal.composer.subject = "Synthetic planning"
	h.click("Create event")
	h.waitFor("explained", func() bool { return h.tt.HasText(meetingRefusedCreation) })
	h.click("Done")
	h.waitFor("closed", func() bool { return h.cal.composer == nil })
	if h.cal.pendingCreation.IsSome() {
		t.Fatal("a refused creation left a recovery marker that blocks the next event")
	}
	if !h.cal.canCreate() {
		t.Fatal("a refused online meeting wedged event creation")
	}
	if got := h.provider.Count("CreateEvent"); got != 1 {
		t.Fatalf("CreateEvent calls = %d, want exactly 1", got)
	}
}

func TestTheServersRefusalStripIsInViewInAShortWindow(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	h := newHarnessSized(t, regionDE, account, 1400, 400, ui.TesterOptions{}, func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, fmt.Errorf("%w: %w", appcalendar.ErrEventCreationRejected, appcalendar.ErrOnlineMeetingRejected)
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.clickSwitch("Online meeting")
	h.cal.composer.subject = "Synthetic planning"
	h.click("Create event")
	h.waitFor("explained", func() bool { return h.tt.HasText(meetingRefusedCreation) })
	h.tt.Advance(time.Second)
	h.tt.Frame()
	strip := h.mustHave(ui.RoleText, meetingRefusedCreation).Bounds
	if strip.H == 0 || strip.Y < 0 || strip.Y+strip.H > 400 {
		t.Errorf("the refusal strip %+v is outside the 400 px window", strip)
	}
}

// refusedInAShortWindow edits an event in a window too short for the whole
// form, has the server refuse the change and waits for the strip. An edit
// stays open for another try, where a refused new event does not.
func refusedInAShortWindow(t *testing.T) *harness {
	t.Helper()
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
	h := newHarnessSized(t, regionDE, account, 1400, 400, ui.TesterOptions{}, func(h *harness) {
		h.seedDeltaWithDetails("e", "Synthetic review", 15, domaincalendar.OnlineMeetingProviderTeamsForBusiness)
		h.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrEventUpdateRejected
		}
	})
	h.openEditor("Synthetic review")
	h.typeInto(ui.RoleTextField, "Title", "Synthetic review moved")
	h.click("Save changes")
	h.waitRefusal()
	h.settle()
	return h
}

// waitRefusal returns in the frame the refusal shows in, before the form
// finished scrolling to it.
func (h *harness) waitRefusal() {
	h.t.Helper()
	h.waitFor("refused", func() bool { return h.cal.composer.phase == phaseUpdateFailed })
}

func (h *harness) settle() {
	h.tt.Advance(time.Second)
	h.tt.Frame()
}

func (h *harness) refusalNote() string { return h.cal.composer.statusText() }

// refusalStripInView reports whether the strip shows above the dialog's
// buttons, which stay where they are as the form scrolls.
func (h *harness) refusalStripInView() bool {
	strip := h.mustHave(ui.RoleText, h.refusalNote()).Bounds
	buttons := h.mustHave(ui.RoleButton, "Save changes").Bounds
	return strip.H > 0 && strip.Y >= 0 && strip.Y+strip.H <= buttons.Y
}

// scrollFormUp scrolls the composer back to its first row and returns where
// the Reminder picker sits, which only the scroll position moves.
func (h *harness) scrollFormUp() float32 {
	h.t.Helper()
	dialog := h.mustHave(ui.RoleDialog, "").Bounds
	h.tt.Scroll(ui.Point{X: dialog.X + dialog.W/2, Y: dialog.Y + dialog.H/2}, 0, -5000)
	h.settle()
	return h.mustHave(ui.RolePopUpButton, "Reminder").Bounds.Y
}

func TestTheRefusalStripDoesNotPullTheFormBackWhileSomeoneEdits(t *testing.T) {
	for name, edit := range map[string]func(h *harness){
		"turning off the online meeting": func(h *harness) { h.clickSwitch("Online meeting") },
		// The form grows without the focus moving, which would scroll by itself.
		"adding an attendee": func(h *harness) {
			h.change(func() {
				h.cal.composer.attendees.input = "ada@example.test"
				h.cal.composer.attendees.add(nil)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := refusedInAShortWindow(t)
			if !h.refusalStripInView() {
				t.Fatal("the refusal strip is not in view")
			}
			top := h.scrollFormUp()
			edit(h)
			h.settle()
			if got := h.mustHave(ui.RolePopUpButton, "Reminder").Bounds.Y; got != top {
				t.Errorf("Reminder picker moved from %v to %v: the form scrolled away from the person editing", top, got)
			}
		})
	}
}

func TestTheFormStaysPutOnceTheRefusalStripCameIntoView(t *testing.T) {
	h := refusedInAShortWindow(t)
	anchor := h.mustHave(ui.RolePopUpButton, "Reminder").Bounds.Y
	h.change(func() {
		h.cal.composer.attendees.input = "ada@example.test"
		h.cal.composer.attendees.add(nil)
	})
	h.settle()
	if got := h.mustHave(ui.RolePopUpButton, "Reminder").Bounds.Y; got != anchor {
		t.Errorf("Reminder picker moved from %v to %v: the form kept following its end", anchor, got)
	}
}

// A form that fits shows the strip without scrolling, so the follow has not
// reached the end when the person takes over.
func TestTheSameRefusalComesIntoViewAgain(t *testing.T) {
	h := refusedInAShortWindow(t)
	h.scrollFormUp()
	if h.refusalStripInView() {
		t.Fatal("the strip is still in view after scrolling to the top")
	}
	h.click("Save changes")
	h.waitRefusal()
	h.settle()
	if !h.refusalStripInView() {
		t.Error("a second, identical refusal did not bring the strip into view")
	}
}

func TestServerThatDeclinesTheOnlineMeetingStillCreatesTheEventAndSaysSo(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return applicationtest.WithoutOnlineMeeting(applicationtest.CreatedOccurrence(creation, "created")), nil
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.clickSwitch("Online meeting")
	h.cal.composer.subject = "Synthetic planning"
	h.click("Create event")
	h.waitFor("created without the meeting", func() bool { return h.tt.HasText(meetingNotEnabledNote) })
	if h.cal.composer.statusTone() == 0 || h.cal.pendingCreation.IsSome() {
		t.Fatalf("tone = %v, pending = %v", h.cal.composer.statusTone(), h.cal.pendingCreation)
	}
	h.click("Done")
	h.waitFor("event shown", func() bool { return h.tt.HasText("Synthetic planning") })
}

func TestEditingAReminderAndOnlineMeetingSendsOnlyWhatChanged(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare      func(h *harness)
		wantReminder domaincalendar.ReminderSetting
		wantMeeting  domaincalendar.OnlineMeetingSettingKind
	}{
		"change the reminder": {
			prepare:      func(h *harness) { h.cal.composer.reminderChoice = reminderLeadLabel(60) },
			wantReminder: domaincalendar.SetReminder(applicationtest.Must(domaincalendar.NewReminder(60))),
		},
		"clear the reminder": {
			prepare:      func(h *harness) { h.cal.composer.reminderChoice = reminderNoneLabel },
			wantReminder: domaincalendar.ClearReminder(),
		},
		"turn the meeting off": {
			prepare:     func(h *harness) { h.clickSwitch("Online meeting") },
			wantMeeting: domaincalendar.OnlineMeetingOff,
		},
		"rename leaves both alone": {
			prepare: func(h *harness) { h.cal.composer.subject = "Synthetic review (moved)" },
		},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []domaincalendar.EventUpdate
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.seedDeltaWithDetails("e", "Synthetic review", 15, domaincalendar.OnlineMeetingProviderTeamsForBusiness)
				h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
					sent = append(sent, update)
					return applicationtest.UpdatedOccurrence(update), nil
				}
			})
			h.openEditor("Synthetic review")
			if got := h.cal.composer.reminderChoice; got != reminderLeadLabel(15) {
				t.Fatalf("picker starts at %q, want the event's 15 minute reminder", got)
			}
			if !h.cal.composer.meetingOn {
				t.Fatal("the Online meeting box does not start checked for an event with a meeting")
			}
			tc.prepare(h)
			h.click("Save changes")
			h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
			if len(sent) != 1 {
				t.Fatalf("UpdateEvent calls = %d, want 1", len(sent))
			}
			draft := sent[0].Draft()
			if draft.Reminder() != tc.wantReminder || draft.OnlineMeeting().Kind() != tc.wantMeeting {
				t.Errorf("update asks (%v, %v), want (%v, %v)", draft.Reminder(), draft.OnlineMeeting().Kind(), tc.wantReminder, tc.wantMeeting)
			}
		})
	}
}

func TestEditingKeepsAnUnusualReminderSelectable(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDeltaWithDetails("e", "Synthetic review", 45, 0)
	})
	h.openEditor("Synthetic review")
	if got := h.cal.composer.reminderChoice; got != reminderLeadLabel(45) {
		t.Fatalf("picker starts at %q, want 45 minutes before", got)
	}
	found := false
	for _, option := range h.cal.composer.reminderOptions() {
		found = found || option == reminderLeadLabel(45)
	}
	if !found {
		t.Fatal("the event's own lead time is not among the picker's options")
	}
	for _, option := range h.cal.composer.reminderOptions() {
		if option == reminderDefaultLabel {
			t.Error("an existing event offers the calendar default, which it no longer has")
		}
	}
}

func TestEditPolicyRefusalIsExplainedAndTheEventStaysEditable(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedDeltaWithDetails("e", "Synthetic review", noReminder, 0)
		h.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, fmt.Errorf("%w: %w", appcalendar.ErrEventUpdateRejected, appcalendar.ErrOnlineMeetingRejected)
		}
	})
	h.openEditor("Synthetic review")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.clickSwitch("Online meeting")
	h.click("Save changes")
	h.waitFor("explained", func() bool { return h.tt.HasText(meetingRefusedUpdate) })
	if !h.cal.composer.editReady() {
		t.Fatal("a refused online meeting left the event uneditable")
	}
	if h.cal.writeReadiness != appshared.CalendarWriteReady {
		t.Fatalf("writeReadiness = %v; a clear refusal needs no account sync", h.cal.writeReadiness)
	}
	h.clickSwitch("Online meeting")
	h.cal.composer.subject = "Synthetic review (moved)"
	h.provider.UpdateFn = nil
	h.click("Save changes")
	h.waitFor("saved without the meeting", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
}

func TestEventDetailsShowTheReminderAndOnlineMeeting(t *testing.T) {
	for name, tc := range map[string]struct {
		minutes  int
		provider domaincalendar.OnlineMeetingProvider
		want     []string
		absent   []string
	}{
		"both": {minutes: 15, provider: domaincalendar.OnlineMeetingProviderTeamsForBusiness,
			want: []string{"15 minutes before", "Online meeting", "Microsoft Teams"}},
		"reminder only": {minutes: 1440, want: []string{"1 day before"}, absent: []string{"Online meeting"}},
		"neither":       {minutes: noReminder, absent: []string{"before", "Online meeting"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.seedDeltaWithDetails("e", "Synthetic review", tc.minutes, tc.provider)
			})
			h.waitSynced()
			h.waitFor("event", func() bool { return h.tt.HasText("Synthetic review") })
			h.click("Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic review")
			h.waitFor("details", func() bool { return h.tt.HasText("Event details") })
			for _, text := range tc.want {
				if !h.tt.HasText(text) {
					t.Errorf("details lack %q; texts=%q", text, h.tt.Texts())
				}
			}
			for _, text := range tc.absent {
				if h.tt.HasText(text) {
					t.Errorf("details show %q for an event without it", text)
				}
			}
		})
	}
}

func TestReminderLeadLabels(t *testing.T) {
	for minutes, want := range map[int]string{
		0: "At the start", 1: "1 minute before", 5: "5 minutes before", 45: "45 minutes before",
		60: "1 hour before", 120: "2 hours before", 90: "90 minutes before",
		1440: "1 day before", 2880: "2 days before", 10080: "1 week before",
	} {
		if got := reminderLeadLabel(minutes); got != want {
			t.Errorf("reminderLeadLabel(%d) = %q, want %q", minutes, got, want)
		}
	}
}

func TestMeetingSupportCheckIsReadOnlyAndNeverWritesOrRetries(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.OnlineMeetingSupportErr = errors.New("synthetic failure")
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportFailed)
	h.tt.Frame()
	if got := h.provider.Count("CalendarOnlineMeetingSupport"); got != 1 {
		t.Errorf("support checks = %d, want exactly 1", got)
	}
	if h.provider.Count("CreateEvent") != 0 {
		t.Error("checking support created an event")
	}
}

func TestComposerFitsTheWindowAtLargeTextSizes(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2} {
		t.Run(fmt.Sprintf("%vx", scale), func(t *testing.T) {
			account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities())
			const width, height = 900, 640
			h := newHarnessSized(t, regionDE, account, width, height, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}}, nil)
			h.waitSynced()
			h.cal.OpenCreateComposer()
			h.tt.Frame()
			h.waitMeetingSupport(meetingSupportAllowed)
			h.waitFor("hosted note", func() bool { return h.tt.HasText("Hosted on Microsoft Teams.") })
			for _, name := range []string{"Online meeting", "All day"} {
				b := h.mustHave(ui.RoleSwitch, name).Bounds
				// The form scrolls, so at the largest text size the Repeat
				// controls push a field below the window. It stays reachable.
				fitsVertically := scale >= 2 || (b.Y >= 0 && b.Y+b.H <= height)
				if b.X < 0 || b.X+b.W > width || !fitsVertically {
					t.Errorf("%q at %+v leaves the %dx%d window", name, b, width, height)
				}
			}
			b := h.mustHave(ui.RoleButton, "Create event").Bounds
			if b.X < 0 || b.Y < 0 || b.X+b.W > width || b.Y+b.H > height {
				t.Errorf("Create event at %+v leaves the %dx%d window; the primary action must stay reachable", b, width, height)
			}
		})
	}
}

func TestAllDayCreationOffersAndSendsTheReminderAndOnlineMeeting(t *testing.T) {
	var sent []domaincalendar.EventCreation
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			sent = append(sent, creation)
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event")
	h.waitMeetingSupport(meetingSupportAllowed)
	h.clickSwitch("All day")
	if !h.cal.composer.allDay {
		t.Fatal("the All day box did not turn all-day on")
	}
	h.mustHave(ui.RoleSwitch, "Online meeting")
	if !h.tt.HasText(reminderDefaultLabel) {
		t.Fatal("an all-day event does not offer the reminder picker")
	}
	h.clickSwitch("Online meeting")
	h.cal.composer.reminderChoice = reminderLeadLabel(1440)
	h.cal.composer.subject = "Synthetic offsite"
	h.click("Create event")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if len(sent) != 1 {
		t.Fatalf("CreateEvent calls = %d, want 1", len(sent))
	}
	draft := sent[0].Draft()
	if !draft.Time().IsAllDay() {
		t.Error("the creation is not all-day")
	}
	if draft.Reminder() != domaincalendar.SetReminder(syntheticReminder(t, 1440)) {
		t.Errorf("reminder = %v, want 1 day before", draft.Reminder())
	}
	if draft.OnlineMeeting().Kind() != domaincalendar.OnlineMeetingOn {
		t.Errorf("online meeting = %v, want On", draft.OnlineMeeting().Kind())
	}
}

func TestAllDayEditOffersAndSendsTheReminderAndOnlineMeeting(t *testing.T) {
	var updates []domaincalendar.EventUpdate
	var event domaincalendar.Occurrence
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event = h.seedAllDayDelta("all-day", "Synthetic offsite", domainDateOf(t, 2030, time.January, 8), domainDateOf(t, 2030, time.January, 9))
		h.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			updates = append(updates, update)
			return applicationtest.UpdatedOccurrence(update), nil
		}
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic offsite") })
	h.cal.OpenEventComposer(event)
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.waitMeetingSupport(meetingSupportAllowed)
	if !h.cal.composer.allDay {
		t.Fatal("an all-day event opened with the All day box off")
	}
	h.mustHave(ui.RoleSwitch, "Online meeting")
	if !h.tt.HasText(reminderNoneLabel) {
		t.Fatal("an all-day event does not offer the reminder picker")
	}
	h.clickSwitch("Online meeting")
	h.cal.composer.reminderChoice = reminderLeadLabel(60)
	h.click("Save changes")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if len(updates) != 1 {
		t.Fatalf("UpdateEvent calls = %d, want 1", len(updates))
	}
	draft := updates[0].Draft()
	if draft.Reminder() != domaincalendar.SetReminder(syntheticReminder(t, 60)) {
		t.Errorf("reminder = %v, want 1 hour before", draft.Reminder())
	}
	if draft.OnlineMeeting().Kind() != domaincalendar.OnlineMeetingOn {
		t.Errorf("online meeting = %v, want On", draft.OnlineMeeting().Kind())
	}
}
