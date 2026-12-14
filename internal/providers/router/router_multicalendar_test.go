package router_test

import (
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func connectCalendarRouter(t *testing.T, caps domainaccount.CalendarCapabilities) (*router.AccountProviderRouter, *fakeBackend, shared.AccountID) {
	t.Helper()
	accountID := applicationtest.AccountID("multi-cal-acct")
	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, caps))
	r := router.NewAccountProviderRouter(backend, nil, true)
	if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}
	return r, backend, accountID
}

func TestRouter_ListCalendarsNeedsTheViewCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	r, backend, accountID := connectCalendarRouter(t, domainaccount.NewCalendarCapabilities())
	if _, err := r.ListCalendars(context.Background(), accountID); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("ListCalendars without view err = %v, want ErrUnsupportedOperation", err)
	}
	if backend.CalendarProvider.Count("ListCalendars") != 0 {
		t.Fatal("ListCalendars reached the backend without the view capability")
	}

	r, backend, accountID = connectCalendarRouter(t, domainaccount.FullCalendarCapabilities())
	primaryID := applicationtest.Must(domaincalendar.NewCalendarID("cal-main"))
	backend.CalendarProvider.Calendars = []domaincalendar.Calendar{applicationtest.Must(domaincalendar.NewCalendar(
		domaincalendar.CalendarInput{AccountID: accountID, ID: primaryID, Name: "Calendar", IsPrimary: true, CanEdit: true, Visible: true}))}
	cals, err := r.ListCalendars(context.Background(), accountID)
	if err != nil || len(cals) != 1 || cals[0].ID() != primaryID {
		t.Fatalf("ListCalendars = (%v, %v)", cals, err)
	}
	if backend.CalendarProvider.Count("ListCalendars") != 1 {
		t.Fatal("ListCalendars did not reach the backend exactly once")
	}
}

func TestRouter_SecondaryCalendarWritesFailClosedBeforeTheBackend(t *testing.T) {
	t.Parallel()
	r, backend, accountID := connectCalendarRouter(t, domainaccount.FullCalendarCapabilities())
	ctx := context.Background()
	calendarID := applicationtest.Must(domaincalendar.NewCalendarID("cal-team"))
	view := applicationtest.View(accountID).ForCalendar(calendarID)
	creation := applicationtest.Creation(view, "Synthetic planning")
	series := applicationtest.RecurringCreation(view, "Synthetic series")
	event := applicationtest.CreatedOccurrence(creation, "occ-1")
	versioned := applicationtest.Versioned(event)
	update := applicationtest.Update(versioned, "Synthetic renamed")
	masterID := applicationtest.Must(shared.NewEventID("series-1"))
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, masterID, "Synthetic series"))
	invitation := applicationtest.Invitation(view, applicationtest.Must(shared.NewEventID("inv-1")), false)
	response := applicationtest.Must(domaincalendar.NewMeetingResponseRequest(
		invitation, domaincalendar.MeetingResponseDecline, true, domaincalendar.ResponseComment{}))

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := r.CreateEvent(ctx, creation); return e }},
		{"RecoverEventCreation", func() error { _, e := r.RecoverEventCreation(ctx, creation); return e }},
		{"LoadVersionedEvent", func() error { _, e := r.LoadVersionedEvent(ctx, event); return e }},
		{"UpdateEvent", func() error { _, e := r.UpdateEvent(ctx, update); return e }},
		{"DeleteEvent", func() error { return r.DeleteEvent(ctx, versioned) }},
		{"CreateRecurringEvent", func() error { _, e := r.CreateRecurringEvent(ctx, series); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := r.RecoverRecurringEventCreation(ctx, series); return e }},
		{"LoadVersionedSeriesMaster", func() error { _, e := r.LoadVersionedSeriesMaster(ctx, view, masterID); return e }},
		{"UpdateSeriesMaster", func() error {
			_, e := r.UpdateSeriesMaster(ctx, applicationtest.SeriesMasterUpdate(master, "Synthetic renamed"))
			return e
		}},
		{"DeleteSeriesMaster", func() error { return r.DeleteSeriesMaster(ctx, master) }},
		{"LoadVersionedInvitation", func() error { _, e := r.LoadVersionedInvitation(ctx, view, masterID, false); return e }},
		{"RespondToInvitation", func() error { return r.RespondToInvitation(ctx, response) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s on a secondary calendar err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
		if n := backend.CalendarProvider.Count(tc.name); n != 0 {
			t.Errorf("%s on a secondary calendar reached the backend %d times", tc.name, n)
		}
	}
}

func TestRouter_SecondaryCalendarReadsReachTheBackend(t *testing.T) {
	t.Parallel()
	r, backend, accountID := connectCalendarRouter(t, domainaccount.FullCalendarCapabilities())
	ctx := context.Background()
	calendarID := applicationtest.Must(domaincalendar.NewCalendarID("cal-team"))
	view := applicationtest.View(accountID).ForCalendar(calendarID)

	if _, err := r.CalendarDeltaPage(ctx, view, shared.None[domaincalendar.DeltaLink]()); err != nil {
		t.Fatalf("CalendarDeltaPage: %v", err)
	}
	if _, err := r.CalendarViewSnapshot(ctx, view); err != nil {
		t.Fatalf("CalendarViewSnapshot: %v", err)
	}
	for _, name := range []string{"CalendarDeltaPage", "CalendarViewSnapshot"} {
		if backend.CalendarProvider.Count(name) != 1 {
			t.Errorf("%s did not reach the backend exactly once", name)
		}
	}
	if len(backend.CalendarProvider.DeltaViews) != 1 || backend.CalendarProvider.DeltaViews[0].IsPrimaryCalendar() {
		t.Fatalf("delta view = %v, want the secondary view", backend.CalendarProvider.DeltaViews)
	}
}
