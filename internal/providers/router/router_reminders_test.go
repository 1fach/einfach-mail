package router_test

import (
	"context"
	"errors"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/providers/router"
)

func calendarCapabilitiesWithout(removed ...domainaccount.CalendarAction) domainaccount.CalendarCapabilities {
	var kept []domainaccount.CalendarAction
	for _, action := range []domainaccount.CalendarAction{
		domainaccount.CalendarActionViewEvents,
		domainaccount.CalendarActionCreateEvent,
		domainaccount.CalendarActionUpdateEvent,
		domainaccount.CalendarActionDeleteEvent,
		domainaccount.CalendarActionWriteAllDayEvents,
		domainaccount.CalendarActionWriteEventReminders,
		domainaccount.CalendarActionWriteOnlineMeetings,
	} {
		drop := false
		for _, r := range removed {
			drop = drop || r == action
		}
		if !drop {
			kept = append(kept, action)
		}
	}
	return domainaccount.NewCalendarCapabilities(kept...)
}

func TestRouter_ReminderAndOnlineMeetingWritesNeedTheirCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()

	reminder := applicationtest.Must(domaincalendar.NewReminder(15))
	meeting := applicationtest.Must(domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness))
	for _, tc := range []struct {
		name    string
		removed domainaccount.CalendarAction
		reminds bool
	}{
		{"reminders", domainaccount.CalendarActionWriteEventReminders, true},
		{"online meetings", domainaccount.CalendarActionWriteOnlineMeetings, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			accountID := applicationtest.AccountID("reminder-acct")
			_, creation, _, versioned, _ := calendarTestFixtures(t, accountID)
			caps := domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, calendarCapabilitiesWithout(tc.removed))
			backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, caps)
			r := router.NewAccountProviderRouter(backend, nil, true)
			if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
				t.Fatalf("ConnectAccount: %v", err)
			}

			createDraft := creation.Draft().WithOnlineMeeting(meeting)
			updateDraft := applicationtest.Must(domaincalendar.NewTimedEventUpdateDraft("Updated", time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC), time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)))
			if tc.reminds {
				createDraft = creation.Draft().WithReminder(domaincalendar.SetReminder(reminder))
				updateDraft = updateDraft.WithReminder(domaincalendar.SetReminder(reminder))
			} else {
				updateDraft = updateDraft.WithOnlineMeeting(meeting)
			}
			gated := applicationtest.Must(domaincalendar.NewEventCreation(creation.View(), createDraft))
			gatedUpdate := applicationtest.Must(domaincalendar.NewEventUpdate(versioned, updateDraft))

			for _, call := range []struct {
				name string
				fn   func() error
			}{
				{"CreateEvent", func() error { _, e := r.CreateEvent(context.Background(), gated); return e }},
				{"RecoverEventCreation", func() error { _, e := r.RecoverEventCreation(context.Background(), gated); return e }},
				{"UpdateEvent", func() error { _, e := r.UpdateEvent(context.Background(), gatedUpdate); return e }},
			} {
				if err := call.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
					t.Errorf("%s without the %s capability error = %v, want ErrUnsupportedOperation", call.name, tc.name, err)
				}
				if backend.CalendarProvider.Count(call.name) != 0 {
					t.Errorf("%s reached the backend without the %s capability", call.name, tc.name)
				}
			}
			if _, err := r.CreateEvent(context.Background(), creation); err != nil {
				t.Errorf("a plain create without the %s capability error = %v", tc.name, err)
			}
		})
	}
}

func TestRouter_OnlineMeetingSupportIsGatedAndDispatched(t *testing.T) {
	t.Parallel()

	accountID := applicationtest.AccountID("support-acct")
	t.Run("capable account reaches the provider", func(t *testing.T) {
		t.Parallel()
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
			domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.FullCalendarCapabilities()))
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatal(err)
		}
		support, err := r.CalendarOnlineMeetingSupport(context.Background(), accountID)
		if err != nil || !support.Allowed() {
			t.Errorf("support = (%v, %v), want allowed", support, err)
		}
		if backend.CalendarProvider.Count("CalendarOnlineMeetingSupport") != 1 {
			t.Error("the provider was not asked exactly once")
		}
	})
	t.Run("account without the capability never reaches the provider", func(t *testing.T) {
		t.Parallel()
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
			domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.TimedCalendarCapabilities()))
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := r.CalendarOnlineMeetingSupport(context.Background(), accountID); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("error = %v, want ErrUnsupportedOperation", err)
		}
		if backend.CalendarProvider.Count("CalendarOnlineMeetingSupport") != 0 {
			t.Error("the provider was asked without the capability")
		}
	})
	t.Run("another account is refused", func(t *testing.T) {
		t.Parallel()
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
			domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.FullCalendarCapabilities()))
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := r.CalendarOnlineMeetingSupport(context.Background(), applicationtest.AccountID("other")); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Errorf("error = %v, want ErrAccountMismatch", err)
		}
	})
}
