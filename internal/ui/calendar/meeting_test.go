package calendar

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	meetingRow    = "Tuesday, January 8, 09:00 UTC–10:00 UTC, Synthetic meeting"
	invitationRow = "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic invitation"
	// mondayMeetingRow is a meeting seeded on its own, on the week's first day.
	mondayMeetingRow = "Monday, January 7, 09:00 UTC–10:00 UTC, Synthetic meeting"
)

func syntheticAttendee(t *testing.T, address string, kind domaincalendar.AttendeeType, status domaincalendar.ResponseStatus) domaincalendar.Attendee {
	t.Helper()
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	attendee, err := domaincalendar.NewAttendee(recipient, domainshared.Some("Synthetic "+strings.Split(address, "@")[0]), kind,
		domainshared.Some(status))
	if err != nil {
		t.Fatal(err)
	}
	return attendee
}

// seedMeetings makes the first sync return events with the meeting fields apply sets.
func (h *harness) seedMeetings(events map[string]func(*domaincalendar.OccurrencePatch), order ...domaincalendar.Occurrence) {
	changes := make([]domaincalendar.DeltaChange, 0, len(order))
	for _, event := range order {
		start, end, _ := event.Time().Timed()
		var timePatch domaincalendar.OccurrenceTimePatch
		timePatch.SetStart(start)
		timePatch.SetEnd(end)
		timePatch.SetIsAllDay(false)
		var patch domaincalendar.OccurrencePatch
		patch.SetSubject(event.Subject())
		patch.SetTime(timePatch)
		if apply := events[event.ID().Value()]; apply != nil {
			apply(&patch)
		}
		changes = append(changes, domaincalendar.NewUpsertChange(event.ID(), patch))
	}
	link := domaincalendar.NewDeltaLink("https://example.test/calendar/delta")
	page := domaincalendar.NewDeltaPage(changes, domaincalendar.CompletedDeltaRound(link))
	h.provider.Deltas = append(h.provider.Deltas, applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(page, 64),
	})
}

// seedInvitation seeds one invitation from somebody else, and one meeting the
// user organizes with two attendees.
func (h *harness) seedInvitationAndMeeting(t *testing.T) {
	t.Helper()
	organizer := domaincalendar.NewParticipant(
		applicationtest.Must(domainmail.ParseRecipient("organizer@example.test")), domainshared.Some("Synthetic Organizer"))
	invitation := h.event("invite", "Synthetic invitation", 9*time.Hour)
	meeting := h.event("meeting", "Synthetic meeting", 33*time.Hour)
	h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
		"event-invite": func(p *domaincalendar.OccurrencePatch) {
			p.SetIsOrganizer(domainshared.Some(false))
			p.SetOrganizer(domainshared.Some(organizer))
			p.SetMyResponse(domainshared.Some(domaincalendar.ResponseNotResponded))
			p.SetAttendees([]domaincalendar.Attendee{
				syntheticAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
			})
		},
		"event-meeting": func(p *domaincalendar.OccurrencePatch) {
			p.SetIsOrganizer(domainshared.Some(true))
			p.SetAttendees([]domaincalendar.Attendee{
				syntheticAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
				syntheticAttendee(t, "grace@example.test", domaincalendar.AttendeeOptional, domaincalendar.ResponseNotResponded),
			})
		},
	}, invitation, meeting)
}

func TestDetailsShowOrganizerResponseAndAttendees(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	h.waitFor("organizer", func() bool { return h.tt.HasText("Organizer: Synthetic Organizer (organizer@example.test)") })
	for _, want := range []string{"Your response: Not answered", "Attendees (1)", "Synthetic ada (ada@example.test) · Required · Accepted"} {
		if !h.tt.HasText(want) {
			t.Errorf("details lack %q", want)
		}
	}
	for _, name := range []string{"Accept", "Tentative", "Decline"} {
		h.mustHave(ui.RoleButton, name)
	}
	for _, name := range []string{"Edit…", "Delete…"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); ok {
			t.Errorf("an invitation offers %q", name)
		}
	}

	h.click(meetingRow)
	h.waitFor("own meeting", func() bool { return h.tt.HasText("You are the organizer") })
	h.mustHave(ui.RoleButton, "Edit…")
	h.mustHave(ui.RoleButton, "Delete…")
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Accept"); ok {
		t.Error("a meeting the user organizes offers an answer")
	}
}

func TestDetailsCountAttendeesBeyondTheShownEight(t *testing.T) {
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
	h.click(mondayMeetingRow)
	h.waitFor("count", func() bool { return h.tt.HasText("Attendees (12)") })
	if !h.tt.HasText("+4 more") || h.tt.HasText("user8@example.test") && strings.Contains(strings.Join(h.tt.Texts(), "|"), "user8@example.test · ") {
		t.Fatalf("attendees are not capped at 8: %q", h.tt.Texts())
	}
}

func TestCancelledEventIsMarkedAndNotEditable(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event := h.event("gone", "Synthetic meeting", 9*time.Hour)
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-gone": func(p *domaincalendar.OccurrencePatch) {
				p.SetIsOrganizer(domainshared.Some(false))
				p.SetIsCancelled(true)
			},
		}, event)
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(mondayMeetingRow)
	h.waitFor("cancelled", func() bool { return h.tt.HasText("Cancelled by the organizer") })
	for _, name := range []string{"Accept", "Tentative", "Decline", "Edit…", "Delete…"} {
		if _, ok := h.tt.AccessByRole(ui.RoleButton, name); ok {
			t.Errorf("a cancelled event offers %q", name)
		}
	}
}

func TestAccountWithoutMeetingCapabilityCannotAnswerOrEditMeetings(t *testing.T) {
	h := newHarness(t, domainaccount.TimedCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.waitFor("note", func() bool { return h.tt.HasText(invitationUnsupportedNote) })
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Accept"); ok {
		t.Fatal("an account without the capability offers an answer")
	}
	h.click(meetingRow)
	h.waitFor("own meeting", func() bool { return h.tt.HasText("Attendees (2)") })
	if !h.tt.HasText(meetingEventUnsupported) {
		t.Error("the pane does not say why the meeting cannot be changed")
	}
	if edit := h.mustHave(ui.RoleButton, "Edit…"); !edit.Disabled {
		t.Fatal("a meeting with attendees is editable without the capability")
	}
	h.cal.OpenEventComposer(h.cal.events[1])
	if h.cal.composer != nil {
		t.Fatal("the composer opened for a meeting the account cannot change")
	}
}

func TestAnsweringAnInvitationSendsOneResponseAndSyncs(t *testing.T) {
	gate := make(chan struct{})
	var request domaincalendar.MeetingResponseRequest
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(r domaincalendar.MeetingResponseRequest) error {
			<-gate
			request = r
			return nil
		}
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Tentative")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	h.mustHave(ui.RoleDialog, "")
	if !h.tt.HasText(sendResponseNote) || h.cal.responder.action != 1 {
		t.Fatalf("send note shown = %v, action = %d", h.tt.HasText(sendResponseNote), h.cal.responder.action)
	}
	if h.provider.Count("RespondToInvitation") != 0 {
		t.Fatal("choosing an answer sent it before the person confirmed")
	}

	h.change(func() { h.cal.responder.comment = "Synthetic note" })
	h.click("Send response")
	h.waitFor("sending", func() bool { return h.cal.responder.phase == responseSending })
	if h.cal.CanNavigateAway() {
		t.Fatal("must not navigate away while the response is in flight")
	}
	h.tt.Key(0, ui.KeyEscape)
	h.tt.Frame()
	if h.cal.responder == nil {
		t.Fatal("Escape closed the dialog during a response")
	}
	if cancel, ok := h.tt.AccessByRole(ui.RoleButton, "Cancel"); ok && !cancel.Disabled {
		t.Fatal("the dialog can be cancelled while the response is in flight")
	}
	h.cal.CloseResponder()
	if h.cal.responder == nil {
		t.Fatal("CloseResponder closed the dialog during a response")
	}
	h.cal.SubmitResponse()
	// A second send that reached the workflow would be refused at once and
	// replace the sending state before the first answer returns.
	for deadline := time.Now().Add(150 * time.Millisecond); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		h.tt.Frame()
		if h.cal.responder.phase != responseSending {
			t.Fatalf("phase = %d while the first response is still in flight", h.cal.responder.phase)
		}
	}
	close(gate)
	h.waitFor("sent", func() bool { return h.tt.HasText("Your response was accepted. The calendar is syncing to show it.") })
	if request.Action() != domaincalendar.MeetingResponseTentativelyAccept || !request.SendResponse() ||
		request.Comment().Value() != "Synthetic note" || h.provider.Count("RespondToInvitation") != 1 {
		t.Fatalf("request action=%v send=%t comment=%q calls=%d", request.Action(), request.SendResponse(),
			request.Comment().Value(), h.provider.Count("RespondToInvitation"))
	}
	h.waitFor("synced after the response", func() bool { return h.cal.status == statusUpToDate && !h.cache.Marked(h.view) })
	if h.cal.responder.phase != responseSent || h.provider.Count("RespondToInvitation") != 1 {
		t.Fatalf("phase = %d, calls = %d: a second Send response must not reach the provider",
			h.cal.responder.phase, h.provider.Count("RespondToInvitation"))
	}
	h.click("Done")
	if h.cal.responder != nil {
		t.Fatal("Done left the dialog open")
	}
}

func TestResponseCanBeSentWithoutTellingTheOrganizer(t *testing.T) {
	var request domaincalendar.MeetingResponseRequest
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(r domaincalendar.MeetingResponseRequest) error { request = r; return nil }
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Decline")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	if !h.tt.HasText(declineNote) {
		t.Fatal("declining does not warn that the event is removed")
	}
	h.change(func() { h.cal.responder.send = false })
	h.tt.Frame()
	h.waitFor("silent note", func() bool { return h.tt.HasText(silentResponseNote) })
	if h.tt.HasText("Response comment") {
		t.Fatal("the comment is enabled while the response is not sent")
	}
	h.click("Send response")
	h.waitFor("sent", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseSent })
	if request.Action() != domaincalendar.MeetingResponseDecline || request.SendResponse() || !request.Comment().IsEmpty() {
		t.Fatalf("request action=%v send=%t", request.Action(), request.SendResponse())
	}
}

func TestUncertainResponseWarnsAndIsNeverResent(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrResponseOutcomeUnknown }
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	h.click("Send response")
	h.waitFor("warning", func() bool { return h.cal.responder.phase == responseUnknown })
	if !h.tt.HasText("The calendar server may have applied your response. It will not be sent again. " +
		"Sync every calendar view already synced for this account, then check your response.") {
		t.Fatalf("no replay warning; texts=%q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Send response"); ok {
		t.Fatal("an uncertain response can be sent again")
	}
	if h.cal.writeReadiness != appshared.CalendarAccountSyncRequired || !h.cache.Marked(h.view) {
		t.Fatalf("writeReadiness = %v, marker kept = %t", h.cal.writeReadiness, h.cache.Marked(h.view))
	}
	h.click("Done")
	if h.provider.Count("RespondToInvitation") != 1 {
		t.Fatalf("RespondToInvitation calls = %d, want 1", h.provider.Count("RespondToInvitation"))
	}
}

func TestChangedInvitationSendsNothingAndAsksForASync(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrEventChanged }
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	h.click("Send response")
	h.waitFor("changed", func() bool { return h.cal.responder.phase == responseChanged })
	if h.cal.writeReadiness != appshared.CalendarAccountSyncRequired {
		t.Fatalf("writeReadiness = %v", h.cal.writeReadiness)
	}
}

func TestRefusedResponseCanBeRetriedAfterReading(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.RespondFn = func(domaincalendar.MeetingResponseRequest) error { return appcalendar.ErrEventResponseRejected }
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChoosing })
	h.click("Send response")
	h.waitFor("refused", func() bool { return h.tt.HasText("The calendar server rejected this response. Nothing was sent.") })
	if h.cache.Marked(h.view) {
		t.Fatal("a definite rejection kept its marker")
	}
}

func TestRecurringInvitationAsksWhichPartToAnswer(t *testing.T) {
	var askedSeries []bool
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.LoadInvitationFn = func(view domaincalendar.ViewReference, id domainshared.EventID, series bool) (domaincalendar.VersionedInvitation, error) {
			askedSeries = append(askedSeries, series)
			return applicationtest.Invitation(view, id, series), nil
		}
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	// Make the cached invitation an instance of a series.
	masterID := applicationtest.Must(domainshared.NewEventID("series-1"))
	for i, event := range h.cal.events {
		if event.ID().Value() == "event-invite" {
			h.change(func() {
				h.cal.events[i] = applicationtest.Must(event.WithSeriesMembership(domaincalendar.OccurrenceSeriesInstance, domainshared.Some(masterID)))
			})
		}
	}
	h.tt.Frame()
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("scope", func() bool { return h.cal.responder != nil && h.cal.responder.phase == responseChooseScope })
	h.click("Entire series")
	h.waitFor("loaded", func() bool { return h.cal.responder.phase == responseChoosing })
	if len(askedSeries) != 1 || !askedSeries[0] || !h.tt.HasText("Your answer applies to every occurrence of the series.") {
		t.Fatalf("whole-series load asked = %v", askedSeries)
	}
}

func TestResponseAndComposerAreMutuallyExclusive(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow)
	h.click("Accept")
	h.waitFor("dialog", func() bool { return h.cal.responder != nil })
	if h.cal.canCreate() {
		t.Fatal("a new event can open over the response dialog")
	}
	h.cal.OpenCreateComposer()
	if h.cal.composer != nil {
		t.Fatal("the composer opened over the response dialog")
	}
	h.click("Cancel")
	h.click("New event…")
	if h.cal.composer == nil {
		t.Fatal("the composer did not open after the response dialog closed")
	}
	h.cal.OpenResponder(h.cal.events[0], domaincalendar.MeetingResponseAccept)
	if h.cal.responder != nil {
		t.Fatal("the response dialog opened over the composer")
	}
}

func TestComposerValidatesAttendees(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event…")
	form := &h.cal.composer.attendees
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"", "Enter an email address to invite."},
		{"not an address", "Enter a valid email address."},
		{"user@example.test", "You are the organizer, so you cannot invite yourself."},
		{"USER@example.test", "You are the organizer, so you cannot invite yourself."},
	} {
		form.input = tc.input
		h.clickButton("Add attendee")
		if !h.tt.HasText(tc.want) || len(form.list) != 0 {
			t.Fatalf("input %q: want %q, attendees = %d", tc.input, tc.want, len(form.list))
		}
	}
	form.input = "ada@example.test"
	h.clickButton("Add attendee")
	form.input = "ADA@example.test"
	h.clickButton("Add attendee")
	if !h.tt.HasText("This person is already invited.") || len(form.list) != 1 {
		t.Fatalf("a repeated address was added: %d attendees", len(form.list))
	}
	if !h.tt.HasText(attendeeEmailNote) {
		t.Error("the email notice is missing")
	}
	h.clickButton("Remove ada@example.test")
	if len(form.list) != 0 {
		t.Fatal("Remove did not drop the attendee")
	}
}

func TestComposerRefusesATooLongListAndUnaddedText(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event…")
	comp := h.cal.composer
	for i := range domaincalendar.MaxEventAttendees {
		comp.attendees.input = fmt.Sprintf("user%d@example.test", i)
		if !comp.attendees.add(nil) {
			t.Fatalf("attendee %d was refused: %v", i, comp.attendees.err)
		}
	}
	comp.attendees.input = "extra@example.test"
	if comp.attendees.add(nil) || comp.attendees.err != attendeeTooMany {
		t.Fatalf("the 501st attendee was accepted: %v", comp.attendees.err)
	}
	comp.attendees = attendeeForm{}
	comp.subject = "Synthetic planning"
	comp.attendees.input = "typed@example.test"
	h.click("Create event")
	h.waitFor("unadded text", func() bool { return h.tt.HasText(draftErrorText(draftAttendeeNotAdded)) })
	if h.provider.Count("CreateEvent") != 0 {
		t.Fatal("an unadded address was dropped and the event created")
	}
}

func TestCreatingWithAttendeesAsksBeforeSendingInvitations(t *testing.T) {
	var created domaincalendar.EventCreation
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			created = creation
			return applicationtest.CreatedOccurrence(creation, "created"), nil
		}
	})
	h.waitSynced()
	h.click("New event…")
	comp := h.cal.composer
	comp.subject = "Synthetic planning"
	comp.attendees.input = "ada@example.test"
	h.clickButton("Add attendee")

	h.click("Create event")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Send invitations?") })
	for _, text := range h.tt.Texts() {
		if text == "Send invitations?" && strings.Contains(text, "@") {
			t.Fatal("the confirmation title names an address")
		}
	}
	if h.provider.Count("CreateEvent") != 0 {
		t.Fatal("the event was created before the person confirmed")
	}
	h.click("Cancel")
	if h.provider.Count("CreateEvent") != 0 || h.cal.composer == nil || h.cal.composer.phase == phaseCreating {
		t.Fatal("cancelling the confirmation created the event")
	}

	h.click("Create event")
	h.waitFor("confirmation again", func() bool { return h.tt.HasText("Send invitations?") })
	h.click("Send invitations")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	attendees := created.Draft().Attendees()
	if h.provider.Count("CreateEvent") != 1 || len(attendees) != 1 || attendees[0].Address().Value() != "ada@example.test" {
		t.Fatalf("CreateEvent calls = %d, attendees = %v", h.provider.Count("CreateEvent"), len(attendees))
	}
}

func TestConfirmationIsAskedAgainAfterACreationThatWasNotDispatched(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
		}
	})
	h.waitSynced()
	h.click("New event…")
	h.cal.composer.subject = "Synthetic planning"
	h.cal.composer.attendees.input = "ada@example.test"
	h.clickButton("Add attendee")
	h.click("Create event")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Send invitations?") })
	h.click("Send invitations")
	h.waitFor("refusal", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseDraftFailed })
	h.click("Create event")
	h.waitFor("confirmation again", func() bool { return h.tt.HasText("Send invitations?") })
	if got := h.provider.Count("CreateEvent"); got != 1 {
		t.Fatalf("CreateEvent calls = %d, want 1: the earlier confirmation covered one send", got)
	}
}

func TestRemovingEveryAttendeeAsksBeforeCancelling(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Edit…")
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	h.change(func() { h.cal.composer.attendees.list = nil })
	h.tt.Frame()
	h.click("Save changes")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Send updates to attendees?") })
	if h.provider.Count("UpdateEvent") != 0 {
		t.Fatal("the attendees were removed before the person confirmed")
	}
}

func TestCreatingWithoutAttendeesDoesNotAsk(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event…")
	h.cal.composer.subject = "Synthetic planning"
	h.click("Create event")
	h.waitFor("created", func() bool { return h.tt.HasText("Event created and saved to the calendar.") })
	if h.tt.HasText("Send invitations?") {
		t.Fatal("an event without attendees asked about invitations")
	}
}

func TestEditingAMeetingAsksBeforeSendingUpdatesAndKeepsUnchangedAttendeesOut(t *testing.T) {
	var update domaincalendar.EventUpdate
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedInvitationAndMeeting(t)
		h.provider.UpdateFn = func(u domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
			update = u
			return applicationtest.UpdatedOccurrence(u), nil
		}
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Edit…")
	h.waitFor("loaded", func() bool { return h.cal.composer != nil && h.cal.composer.phase == phaseEditing })
	if got := len(h.cal.composer.attendees.list); got != 2 {
		t.Fatalf("loaded attendees = %d, want 2", got)
	}
	h.cal.composer.subject = "Synthetic meeting (moved)"
	h.click("Save changes")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Send updates to attendees?") })
	if h.provider.Count("UpdateEvent") != 0 {
		t.Fatal("the update was sent before the person confirmed")
	}
	h.click("Send updates")
	h.waitFor("updated", func() bool { return h.tt.HasText("Event changes were saved to the calendar.") })
	if h.provider.Count("UpdateEvent") != 1 || update.ChangesAttendees() {
		t.Fatalf("UpdateEvent calls = %d, changes attendees = %t", h.provider.Count("UpdateEvent"), update.ChangesAttendees())
	}
}

func TestDeletingAMeetingWarnsAboutCancellationEmails(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic meeting") })
	h.click(meetingRow)
	h.click("Delete…")
	h.waitFor("confirmation", func() bool { return h.tt.HasText("Delete “Synthetic meeting”?") })
	if !h.tt.HasText("This removes the appointment from your calendar. This cannot be undone. " +
		"Attendees are sent a cancellation by email.") {
		t.Fatalf("no cancellation warning; texts=%q", h.tt.Texts())
	}
}

func TestComposerOfAnAccountWithoutMeetingsOffersNoAttendees(t *testing.T) {
	h := newHarness(t, domainaccount.TimedCalendarCapabilities(), nil)
	h.waitSynced()
	h.click("New event…")
	if !h.tt.HasText(attendeesUnavailableNote) {
		t.Fatal("the account is not told it cannot invite")
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Add attendee"); ok {
		t.Fatal("an account without the capability can add attendees")
	}
}

func TestRemovingAnAttendeeKeepsRoomsAndEquipment(t *testing.T) {
	var form attendeeForm
	form.load([]domaincalendar.Attendee{
		syntheticAttendee(t, "ada@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
		syntheticAttendee(t, "room-1@example.test", domaincalendar.AttendeeResource, domaincalendar.ResponseAccepted),
	})
	form.remove("ADA@example.test")
	form.remove("room-1@example.test")
	if len(form.list) != 1 || form.list[0].Address().Value() != "room-1@example.test" {
		t.Fatalf("attendees after removing both = %d, want only the room", len(form.list))
	}
}

func TestInvitationsAndCancelledMeetingsDoNotOpenTheComposer(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		invitation := h.event("invite", "Synthetic invitation", 9*time.Hour)
		cancelled := h.event("gone", "Synthetic cancelled meeting", 33*time.Hour)
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-invite": func(p *domaincalendar.OccurrencePatch) { p.SetIsOrganizer(domainshared.Some(false)) },
			"event-gone": func(p *domaincalendar.OccurrencePatch) {
				p.SetIsOrganizer(domainshared.Some(true))
				p.SetIsCancelled(true)
			},
		}, invitation, cancelled)
	})
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic cancelled meeting") })
	if len(h.cal.events) != 2 {
		t.Fatalf("events = %d, want 2", len(h.cal.events))
	}
	for _, event := range h.cal.events {
		h.cal.OpenEventComposer(event)
		if h.cal.composer != nil {
			t.Fatalf("the composer opened for %q", event.ID().Value())
		}
	}
}
