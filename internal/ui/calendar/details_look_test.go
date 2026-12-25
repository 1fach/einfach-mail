package calendar

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

func (h *harness) seedAnsweredInvitation(t *testing.T, response domaincalendar.ResponseStatus, location string) {
	t.Helper()
	organizer := domaincalendar.NewParticipant(syntheticAttendee(t, "organizer@example.test", domaincalendar.AttendeeRequired, domaincalendar.ResponseOrganizer).Address(), domainshared.Some("Synthetic Organizer"))
	h.seedMeetings(map[string]func(*domaincalendar.OccurrencePatch){
		"event-invite": func(p *domaincalendar.OccurrencePatch) {
			p.SetIsOrganizer(domainshared.Some(false))
			p.SetOrganizer(domainshared.Some(organizer))
			p.SetMyResponse(domainshared.Some(response))
			if location != "" {
				p.SetLocation(domainshared.Some(location))
			}
		},
	}, h.event("invite", "Synthetic invitation", 9*time.Hour))
}

func TestDetailsNameTheAnswerAndDropAcceptsPrimaryLookAfterwards(t *testing.T) {
	for name, tc := range map[string]struct {
		response    domaincalendar.ResponseStatus
		want        string
		wantPrimary bool
	}{
		"not answered": {domaincalendar.ResponseNotResponded, "", true},
		"accepted":     {domaincalendar.ResponseAccepted, "You accepted", false},
		"tentative":    {domaincalendar.ResponseTentativelyAccepted, "You answered Tentative", false},
		"declined":     {domaincalendar.ResponseDeclined, "You declined", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
				h.seedAnsweredInvitation(t, tc.response, "")
			})
			h.waitSynced()
			h.waitFor("event", func() bool { return h.tt.HasText("Synthetic invitation") })
			h.click(invitationRow)
			h.waitFor("details", func() bool { return h.tt.HasText("Invitation from Synthetic Organizer") })

			for _, answer := range []string{"You accepted", "You answered Tentative", "You declined"} {
				if got := h.tt.HasText(answer); got != (answer == tc.want) {
					t.Errorf("%q shown = %v, want %v", answer, got, answer == tc.want)
				}
			}
			if h.tt.HasText("Your response") {
				t.Error("the answer is said in the organizer row as well")
			}
			// Every answer stays available. Only before one is Accept the primary action.
			for _, button := range []string{"Accept", "Tentative", "Decline"} {
				h.mustHave(ui.RoleButton, button)
			}
			accept := h.mustHave(ui.RoleButton, "Accept").Bounds
			edge := h.pixelAt(accept.X+3, accept.Y+accept.H/2)
			if got := near(edge, theme.Of().Primary); got != tc.wantPrimary {
				t.Errorf("Accept drawn as primary = %v, want %v", got, tc.wantPrimary)
			}
		})
	}
}

func TestDetailsShowTheLocationUnderTheTitleWithoutALabel(t *testing.T) {
	h := newHarness(t, domainaccount.FullCalendarCapabilities(), func(h *harness) {
		h.seedAnsweredInvitation(t, domaincalendar.ResponseNotResponded, "Room 4A")
	})
	h.waitSynced()
	h.waitFor("event", func() bool { return h.tt.HasText("Synthetic invitation") })
	h.click(invitationRow + ", Room 4A")
	h.waitFor("location", func() bool { return h.tt.HasText("Room 4A") })

	if h.tt.HasText("Location") {
		t.Errorf("the location carries a label; texts=%q", h.tt.Texts())
	}
	title := h.mustHave(ui.RoleHeading, "Synthetic invitation").Bounds
	location := h.mustHave(ui.RoleText, "Room 4A").Bounds
	if location.Y < title.Y+title.H || location.Y > title.Y+title.H+12 {
		t.Errorf("location at y=%.0f is not right under the title ending at y=%.0f", location.Y, title.Y+title.H)
	}
}
