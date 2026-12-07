package provider_test

import (
	"context"
	"errors"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// TestEwsRefusesRemindersAndOnlineMeetingsBeforeAnyRequest proves that a draft
// asking for a reminder or an online meeting never reaches the server, so EWS
// cannot save a different event than the one the user asked for.
func TestEwsRefusesRemindersAndOnlineMeetingsBeforeAnyRequest(t *testing.T) {
	t.Parallel()

	var srv *syntheticEWS
	bootstrap := defaultBootstrapHandler(&srv)
	var writes []string
	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		if action == "CreateItem" || action == "UpdateItem" {
			writes = append(writes, action)
		}
		return bootstrap(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	view := mustTestViewRef(t, accountID)
	start := time.Date(2026, time.May, 5, 9, 0, 0, 0, time.UTC)
	creation := mustTimedCreation(t, view, "Synthetic planning", start, start.Add(time.Hour), "UTC")

	reminder, err := domaincalendar.NewReminder(15)
	if err != nil {
		t.Fatal(err)
	}
	meeting, err := domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	for name, draft := range map[string]domaincalendar.EventDraft{
		"reminder set":     creation.Draft().WithReminder(domaincalendar.SetReminder(reminder)),
		"reminder cleared": creation.Draft().WithReminder(domaincalendar.ClearReminder()),
		"meeting on":       creation.Draft().WithOnlineMeeting(meeting),
		"meeting off":      creation.Draft().WithOnlineMeeting(domaincalendar.DisableOnlineMeeting()),
	} {
		withDetail, err := domaincalendar.NewEventCreation(view, draft)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prov.CreateEvent(context.Background(), withDetail); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s: CreateEvent error = %v, want ErrUnsupportedOperation", name, err)
		}
	}

	support, err := prov.CalendarOnlineMeetingSupport(context.Background(), accountID)
	if !errors.Is(err, appshared.ErrUnsupportedOperation) || support.Allowed() {
		t.Errorf("CalendarOnlineMeetingSupport = (%v, %v), want unsupported", support, err)
	}
	if len(writes) != 0 {
		t.Errorf("server saw %v; a refused draft must not be sent", writes)
	}
}

func TestEwsUpdateRefusesRemindersAndOnlineMeetingsBeforeAnyRequest(t *testing.T) {
	t.Parallel()

	var srv *syntheticEWS
	bootstrap := defaultBootstrapHandler(&srv)
	var requests []string
	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		if action == "UpdateItem" || action == "GetItem" {
			requests = append(requests, action)
		}
		return bootstrap(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	view := mustTestViewRef(t, accountID)
	start := time.Date(2026, time.May, 5, 9, 0, 0, 0, time.UTC)
	creation := mustTimedCreation(t, view, "Synthetic planning", start, start.Add(time.Hour), "UTC")
	occurrence := applicationtest.CreatedOccurrence(creation, "1")
	version, err := domaincalendar.NewEventVersion("ck-1")
	if err != nil {
		t.Fatal(err)
	}
	reminder, _ := domaincalendar.NewReminder(15)
	draft, err := domaincalendar.NewTimedEventUpdateDraft("Synthetic planning", start, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	update, err := domaincalendar.NewEventUpdate(domaincalendar.NewVersionedEvent(occurrence, version),
		draft.WithReminder(domaincalendar.SetReminder(reminder)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.UpdateEvent(context.Background(), update); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("UpdateEvent error = %v, want ErrUnsupportedOperation", err)
	}
	if len(requests) != 0 {
		t.Errorf("server saw %v; a refused update must not reach it", requests)
	}
}
