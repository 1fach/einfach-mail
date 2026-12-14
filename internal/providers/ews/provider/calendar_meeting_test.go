package provider_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

func TestEwsCalendarCapabilitiesDoNotIncludeMeetingInvites(t *testing.T) {
	t.Parallel()
	for _, version := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2013} {
		if provider.CapabilitiesForVersion(version).Calendar().Supports(domainaccount.CalendarActionWriteMeetingInvites) {
			t.Errorf("version %v advertises meeting invites; they are Microsoft Graph only (ADR 0065)", version)
		}
	}
}

func TestEwsProviderRefusesMeetingInvitesWithoutTouchingTheServer(t *testing.T) {
	t.Parallel()
	// A provider with no session proves each call returns before any request.
	p := new(provider.Provider)
	ctx := context.Background()
	view := mustTestViewRef(t, applicationtest.AccountID("ews-meeting"))
	start := time.Date(2026, time.May, 5, 9, 0, 0, 0, time.UTC)
	plain := mustTimedCreation(t, view, "Synthetic meeting", start, start.Add(time.Hour), "UTC")
	attendee := applicationtest.Must(domaincalendar.NewDraftAttendee(
		applicationtest.Must(domainmail.ParseRecipient("ada@example.test")),
		domainshared.None[string](), domaincalendar.AttendeeRequired))
	invited := applicationtest.Must(domaincalendar.NewEventCreation(view,
		applicationtest.Must(plain.Draft().WithAttendees([]domaincalendar.Attendee{attendee}))))
	withAttendees := applicationtest.InvitationOccurrence(view, "meeting")
	source := applicationtest.Versioned(withAttendees)
	eventID := applicationtest.Must(domainshared.NewEventID("invite-1"))
	request := applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		applicationtest.Invitation(view, eventID, false),
		domaincalendar.MeetingResponseAccept, true, domaincalendar.ResponseComment{}))
	attendeeUpdate := applicationtest.Must(domaincalendar.NewEventUpdate(
		applicationtest.Versioned(applicationtest.CreatedOccurrence(plain, "occ-1")),
		applicationtest.Must(applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic meeting", start, start.Add(time.Hour))).
			WithAttendees([]domaincalendar.Attendee{attendee}))))

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"LoadVersionedInvitation", func() error {
			_, err := p.LoadVersionedInvitation(ctx, view, eventID, false)
			return err
		}},
		{"RespondToInvitation", func() error { return p.RespondToInvitation(ctx, request) }},
		{"CreateEvent with attendees", func() error {
			_, err := p.CreateEvent(ctx, invited)
			return err
		}},
		{"RecoverEventCreation with attendees", func() error {
			_, err := p.RecoverEventCreation(ctx, invited)
			return err
		}},
		{"UpdateEvent of a meeting", func() error {
			_, err := p.UpdateEvent(ctx, applicationtest.Update(source, "Moved"))
			return err
		}},
		{"UpdateEvent adding attendees", func() error {
			_, err := p.UpdateEvent(ctx, attendeeUpdate)
			return err
		}},
		{"DeleteEvent of a meeting", func() error { return p.DeleteEvent(ctx, source) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
	}
}
