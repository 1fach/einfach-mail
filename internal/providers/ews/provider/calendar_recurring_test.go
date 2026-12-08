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
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

func TestEwsCalendarCapabilitiesDoNotIncludeRecurringEventWrites(t *testing.T) {
	t.Parallel()
	for _, version := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2013} {
		if provider.CapabilitiesForVersion(version).Calendar().Supports(domainaccount.CalendarActionWriteRecurringEvents) {
			t.Errorf("version %v advertises recurring event writes; they are Microsoft Graph only", version)
		}
	}
}

func TestEwsProviderRefusesRecurringWritesWithoutTouchingTheServer(t *testing.T) {
	t.Parallel()
	// A provider with no session proves each call returns before any request.
	p := new(provider.Provider)
	ctx := context.Background()
	accountID := applicationtest.AccountID("ews-recurring")
	view := mustTestViewRef(t, accountID)
	oneOff := mustTimedCreation(t, view, "Synthetic series",
		time.Date(2026, time.May, 5, 9, 0, 0, 0, time.UTC), time.Date(2026, time.May, 5, 10, 0, 0, 0, time.UTC), "UTC")
	series := applicationtest.RecurringCreation(view, "Synthetic series")
	masterID := applicationtest.Must(domainshared.NewEventID("series-1"))
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, masterID, "Synthetic series"))
	instance := applicationtest.Must(applicationtest.CreatedOccurrence(oneOff, "occ-1").WithSeriesMembership(
		domaincalendar.OccurrenceSeriesInstance, domainshared.Some(masterID)))
	start, end, _ := instance.Time().Timed()
	update := applicationtest.Must(domaincalendar.NewEventUpdate(applicationtest.Versioned(instance),
		applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Synthetic renamed", start, end))))

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := p.CreateEvent(ctx, series); return e }},
		{"RecoverEventCreation", func() error { _, e := p.RecoverEventCreation(ctx, series); return e }},
		{"CreateRecurringEvent", func() error { _, e := p.CreateRecurringEvent(ctx, series); return e }},
		{"RecoverRecurringEventCreation", func() error { _, e := p.RecoverRecurringEventCreation(ctx, series); return e }},
		{"LoadVersionedSeriesMaster", func() error { _, e := p.LoadVersionedSeriesMaster(ctx, view, masterID); return e }},
		{"UpdateSeriesMaster", func() error {
			_, e := p.UpdateSeriesMaster(ctx, applicationtest.SeriesMasterUpdate(master, "Synthetic renamed"))
			return e
		}},
		{"DeleteSeriesMaster", func() error { return p.DeleteSeriesMaster(ctx, master) }},
		{"LoadVersionedEvent", func() error { _, e := p.LoadVersionedEvent(ctx, instance); return e }},
		{"UpdateEvent", func() error { _, e := p.UpdateEvent(ctx, update); return e }},
		{"DeleteEvent", func() error { return p.DeleteEvent(ctx, applicationtest.Versioned(instance)) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
	}
}
