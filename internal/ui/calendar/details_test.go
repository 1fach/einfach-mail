package calendar

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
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

func TestAcceptIsTheOneFilledAnswerOfAnInvitation(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	p := theme.Light()
	if accept := h.mustHave(ui.RoleButton, "Accept").Bounds; !h.hasPixel(accept, p.Primary) {
		t.Error("Accept is not drawn as the primary button")
	}
	if tentative := h.mustHave(ui.RoleButton, "Tentative").Bounds; h.hasPixel(tentative, p.Primary) {
		t.Error("Tentative is drawn as the primary button too")
	}
}

func TestDetailsGoUnderTheHeaderStripInANarrowWindow(t *testing.T) {
	account := domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()).WithWritePermissionReview()
	h := newHarnessSized(t, regionDE, account, 640, 720, ui.TesterOptions{}, func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	panel := h.mustHave(ui.RoleRegion, "Event details").Bounds
	for _, name := range []string{"Sync", "Next week"} {
		b := h.mustHave(ui.RoleButton, name).Bounds
		if b.Y+b.H > panel.Y {
			t.Errorf("%s (%+v) is not above the details panel (%+v)", name, b, panel)
		}
	}
}

func TestTheOrganizerIsNamedOnceAndLeftOutOfTheAttendees(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event := h.event("big", "Synthetic meeting", 9*time.Hour)
		organizer := domaincalendar.NewParticipant(
			applicationtest.Must(domainmail.ParseRecipient("organizer@example.test")), domainshared.Some("Synthetic Organizer"))
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-big": func(p *domaincalendar.OccurrencePatch) {
				p.SetIsOrganizer(domainshared.Some(false))
				p.SetOrganizer(domainshared.Some(organizer))
				p.SetMyResponse(domainshared.Some(domaincalendar.ResponseNotResponded))
				attendees := []domaincalendar.Attendee{
					syntheticAttendee(t, "Organizer@Example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
				}
				for i := range 9 {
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
	h.waitFor("organizer", func() bool { return h.tt.HasText("Invitation from Synthetic Organizer") })
	if !h.tt.HasText("+1 more") {
		t.Errorf("nine other attendees show eight rows and +1 more; texts=%q", h.tt.Texts())
	}
	if _, listed := h.tt.AccessByRole(ui.RoleGroup, "Synthetic Organizer (Organizer@Example.test) · Required · Accepted"); listed {
		t.Error("the organizer is listed among the attendees again")
	}
	if _, listed := h.tt.AccessByRole(ui.RoleGroup, "Synthetic user0 (user0@example.test) · Required"); !listed {
		t.Error("another attendee is missing, so the absence above proves nothing")
	}
}

func TestAnOrganizerWhoseMeetingIsNotKnownIsNamedOnce(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		event := h.event("big", "Synthetic meeting", 9*time.Hour)
		organizer := domaincalendar.NewParticipant(
			applicationtest.Must(domainmail.ParseRecipient("organizer@example.test")), domainshared.Some("Synthetic Organizer"))
		h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
			"event-big": func(p *domaincalendar.OccurrencePatch) {
				p.SetOrganizer(domainshared.Some(organizer))
				p.SetAttendees([]domaincalendar.Attendee{
					syntheticAttendee(t, "organizer@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
					syntheticAttendee(t, "guest@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseNone),
				})
			},
		}, event)
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic meeting") })

	h.click(mondayMeetingRow)
	h.waitFor("organizer", func() bool { return h.tt.HasText("Organized by Synthetic Organizer") })
	if _, listed := h.tt.AccessByRole(ui.RoleGroup, "Synthetic organizer (organizer@example.test) · Required · Accepted"); listed {
		t.Error("the organizer is listed among the attendees as well")
	}
	if _, listed := h.tt.AccessByRole(ui.RoleGroup, "Synthetic guest (guest@example.test) · Required"); !listed {
		t.Error("the other attendee is missing")
	}
}

func TestDetailsDateLineNamesTheDaysAnEventCovers(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), nil)
	h.waitSynced()
	week := h.view.Range().Start()
	allDay := func(first, endExclusive int) domaincalendar.Occurrence {
		return applicationtest.AllDayOccurrence(h.view, "all-day", "Synthetic day",
			domaincalendar.DateOf(week.AddDate(0, 0, first)), domaincalendar.DateOf(week.AddDate(0, 0, endExclusive)))
	}
	timed := func(from, to time.Duration) domaincalendar.Occurrence {
		return applicationtest.Occurrence(h.view, "timed", "Synthetic call", week.Add(from), week.Add(to))
	}
	for _, tc := range []struct {
		name        string
		event       domaincalendar.Occurrence
		date, clock string
	}{
		{"a timed event of one day", timed(9*time.Hour, 10*time.Hour), "Monday, January 7", "09:00 – 10:00"},
		{"a timed event across midnight", timed(22*time.Hour, 26*time.Hour), "Monday, January 7 – Tuesday, January 8", "22:00 – 02:00"},
		{"an all-day event of one day", allDay(1, 2), "Tuesday, January 8", "All day"},
		{"an all-day event of two days", allDay(2, 4), "Wednesday, January 9 – Thursday, January 10", "All day"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date, clock := h.cal.eventWhen(displayEvent{event: tc.event})
			if date != tc.date || clock != tc.clock {
				t.Errorf("got %q and %q, want %q and %q", date, clock, tc.date, tc.clock)
			}
		})
	}
}

func TestTheThreeAnswersFitOneRowOfTheDetailsPanel(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) { h.seedInvitationAndMeeting(t) })
	h.waitSynced()
	h.waitFor("events", func() bool { return h.tt.HasText("Synthetic invitation") })

	h.click(invitationRow)
	panel := h.mustHave(ui.RoleRegion, "Event details").Bounds
	accept := h.mustHave(ui.RoleButton, "Accept").Bounds
	for _, name := range []string{"Tentative", "Decline"} {
		b := h.mustHave(ui.RoleButton, name).Bounds
		if b.Y != accept.Y {
			t.Errorf("%s (y=%v) is not on the row of Accept (y=%v)", name, b.Y, accept.Y)
		}
		if b.X+b.W > panel.X+panel.W {
			t.Errorf("%s (%+v) runs past the panel (%+v)", name, b, panel)
		}
	}
}
