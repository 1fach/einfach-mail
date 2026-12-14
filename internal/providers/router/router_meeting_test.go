package router_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
)

func meetingRouterCalls(f recurringRouterFixture) []struct {
	name string
	fn   func() error
} {
	ctx := context.Background()
	view := f.master.Master().Reference()
	eventID := applicationtest.Must(shared.NewEventID("invite-1"))
	invitation := applicationtest.Invitation(view, eventID, false)
	request := applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		invitation, domaincalendar.MeetingResponseDecline, true, domaincalendar.ResponseComment{}))
	return []struct {
		name string
		fn   func() error
	}{
		{"LoadVersionedInvitation", func() error {
			_, err := f.router.LoadVersionedInvitation(ctx, view, eventID, false)
			return err
		}},
		{"RespondToInvitation", func() error { return f.router.RespondToInvitation(ctx, request) }},
	}
}

func TestRouter_MeetingInvitationsNeedTheMeetingCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	f := newRecurringRouterFixture(t, calendarCapabilitiesWithout())
	for _, tc := range meetingRouterCalls(f) {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s without the meeting capability err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
		if f.backend.CalendarProvider.Count(tc.name) != 0 {
			t.Errorf("%s reached the backend without the meeting capability", tc.name)
		}
	}
}

func TestRouter_MeetingInvitationsReachTheBackendWithTheMeetingCapability(t *testing.T) {
	t.Parallel()
	f := newRecurringRouterFixture(t, domainaccount.FullCalendarCapabilities())
	for _, tc := range meetingRouterCalls(f) {
		if err := tc.fn(); err != nil {
			t.Errorf("%s with the meeting capability err = %v", tc.name, err)
		}
		if f.backend.CalendarProvider.Count(tc.name) != 1 {
			t.Errorf("%s did not reach the backend exactly once", tc.name)
		}
	}
}

func TestRouter_AttendeeWritesNeedTheMeetingCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newRecurringRouterFixture(t, calendarCapabilitiesWithout())
	view := f.master.Master().Reference()
	invited := applicationtest.Versioned(applicationtest.InvitationOccurrence(view, "meeting"))

	if _, err := f.router.UpdateEvent(ctx, applicationtest.Update(invited, "Moved")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("UpdateEvent with attendees err = %v, want ErrUnsupportedOperation", err)
	}
	if err := f.router.DeleteEvent(ctx, invited); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("DeleteEvent with attendees err = %v, want ErrUnsupportedOperation", err)
	}
	for _, name := range []string{"UpdateEvent", "DeleteEvent"} {
		if f.backend.CalendarProvider.Count(name) != 0 {
			t.Errorf("%s reached the backend without the meeting capability", name)
		}
	}
	if _, err := f.router.CreateEvent(ctx, f.oneOff); err != nil {
		t.Errorf("CreateEvent without attendees err = %v", err)
	}
}
