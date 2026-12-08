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

type recurringRouterFixture struct {
	router   *router.AccountProviderRouter
	backend  *fakeBackend
	oneOff   domaincalendar.EventCreation
	series   domaincalendar.EventCreation
	instance domaincalendar.VersionedEvent
	master   domaincalendar.VersionedSeriesMaster
	update   domaincalendar.SeriesMasterUpdate
}

func newRecurringRouterFixture(t *testing.T, calendar domainaccount.CalendarCapabilities) recurringRouterFixture {
	t.Helper()
	accountID := applicationtest.AccountID("recurring-acct")
	view, oneOff, occurrence, _, _ := calendarTestFixtures(t, accountID)
	masterID := applicationtest.Must(shared.NewEventID("series-1"))
	instance := applicationtest.Must(occurrence.WithSeriesMembership(
		domaincalendar.OccurrenceSeriesInstance, shared.Some(masterID)))
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, masterID, "Synthetic series"))

	backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
		domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, calendar))
	r := router.NewAccountProviderRouter(backend, nil, true)
	if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}
	return recurringRouterFixture{
		router:   r,
		backend:  backend,
		oneOff:   oneOff,
		series:   applicationtest.RecurringCreation(view, "Synthetic series"),
		instance: applicationtest.Versioned(instance),
		master:   master,
		update:   applicationtest.SeriesMasterUpdate(master, "Synthetic renamed series"),
	}
}

func TestRouter_RecurringWritesNeedTheRecurringCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	f := newRecurringRouterFixture(t, calendarCapabilitiesWithout())
	ctx := context.Background()
	start, end, _ := f.instance.Occurrence().Time().Timed()
	updateInstance := applicationtest.Must(domaincalendar.NewEventUpdate(f.instance,
		applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic renamed", start, end))))

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateRecurringEvent", func() error { _, e := f.router.CreateRecurringEvent(ctx, f.series); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := f.router.RecoverRecurringEventCreation(ctx, f.series); return e }},
		{"LoadVersionedSeriesMaster", func() error {
			_, e := f.router.LoadVersionedSeriesMaster(ctx, f.master.Master().Reference(), f.master.Master().ID())
			return e
		}},
		{"UpdateSeriesMaster", func() error { _, e := f.router.UpdateSeriesMaster(ctx, f.update); return e }},
		{"DeleteSeriesMaster", func() error { return f.router.DeleteSeriesMaster(ctx, f.master) }},
		{"LoadVersionedEvent", func() error { _, e := f.router.LoadVersionedEvent(ctx, f.instance.Occurrence()); return e }},
		{"UpdateEvent", func() error { _, e := f.router.UpdateEvent(ctx, updateInstance); return e }},
		{"DeleteEvent", func() error { return f.router.DeleteEvent(ctx, f.instance) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s without the recurring capability err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
		if f.backend.CalendarProvider.Count(tc.name) != 0 {
			t.Errorf("%s reached the backend without the recurring capability", tc.name)
		}
	}
	if _, err := f.router.CreateEvent(ctx, f.oneOff); err != nil {
		t.Fatalf("one-off CreateEvent without the recurring capability err = %v", err)
	}
}

func TestRouter_RecurringAndOneOffCreationsGoToTheirOwnMethods(t *testing.T) {
	t.Parallel()
	f := newRecurringRouterFixture(t, domainaccount.FullCalendarCapabilities())
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := f.router.CreateEvent(ctx, f.series); return e }},
		{"RecoverEventCreation", func() error { _, e := f.router.RecoverEventCreation(ctx, f.series); return e }},
		{"CreateRecurringEvent", func() error { _, e := f.router.CreateRecurringEvent(ctx, f.oneOff); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := f.router.RecoverRecurringEventCreation(ctx, f.oneOff); return e }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s with the wrong kind of draft err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
		if f.backend.CalendarProvider.Count(tc.name) != 0 {
			t.Errorf("%s reached the backend with the wrong kind of draft", tc.name)
		}
	}

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateRecurringEvent", func() error { _, e := f.router.CreateRecurringEvent(ctx, f.series); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := f.router.RecoverRecurringEventCreation(ctx, f.series); return e }},
		{"LoadVersionedSeriesMaster", func() error {
			_, e := f.router.LoadVersionedSeriesMaster(ctx, f.master.Master().Reference(), f.master.Master().ID())
			return e
		}},
		{"UpdateSeriesMaster", func() error { _, e := f.router.UpdateSeriesMaster(ctx, f.update); return e }},
		{"DeleteSeriesMaster", func() error { return f.router.DeleteSeriesMaster(ctx, f.master) }},
		{"LoadVersionedEvent", func() error { _, e := f.router.LoadVersionedEvent(ctx, f.instance.Occurrence()); return e }},
		{"DeleteEvent", func() error { return f.router.DeleteEvent(ctx, f.instance) }},
	} {
		if err := tc.fn(); err != nil {
			t.Errorf("%s with the recurring capability err = %v", tc.name, err)
		}
		if f.backend.CalendarProvider.Count(tc.name) != 1 {
			t.Errorf("%s did not reach the backend exactly once", tc.name)
		}
	}
}
