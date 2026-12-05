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
	"einfach-mail/internal/providers/router"
)

func TestRouter_AllDayWritesNeedTheAllDayCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()

	accountID := applicationtest.AccountID("all-day-acct")
	view, creation, _, versioned, _ := calendarTestFixtures(t, accountID)
	caps := domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.TimedCalendarCapabilities())
	ews := newFakeBackend(appaccount.ProviderExchangeEws, accountID, caps)
	r := router.NewAccountProviderRouter(nil, ews, false)
	if _, err := r.ConnectAccount(context.Background(), ewsRequest(t), nil); err != nil {
		t.Fatalf("ConnectAccount: %v", err)
	}

	allDayCreation := applicationtest.AllDayCreation(view, "Synthetic offsite")
	day := domaincalendar.DateOf(view.Range().Start())
	toAllDay := applicationtest.Must(domaincalendar.NewAllDayEventUpdateDraft(
		"Synthetic offsite", day, domaincalendar.DateOf(day.MidnightUTC().AddDate(0, 0, 1))))
	timedToAllDay := applicationtest.Must(domaincalendar.NewEventUpdate(versioned, toAllDay))

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := r.CreateEvent(context.Background(), allDayCreation); return e }},
		{"RecoverEventCreation", func() error { _, e := r.RecoverEventCreation(context.Background(), allDayCreation); return e }},
		{"UpdateEvent", func() error { _, e := r.UpdateEvent(context.Background(), timedToAllDay); return e }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("%s without the all-day capability err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
		if ews.CalendarProvider.Count(tc.name) != 0 {
			t.Fatalf("%s reached the backend without the all-day capability", tc.name)
		}
	}

	if _, err := r.CreateEvent(context.Background(), creation); err != nil {
		t.Fatalf("timed CreateEvent without the all-day capability err = %v", err)
	}
}
