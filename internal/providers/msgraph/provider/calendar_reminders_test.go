package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

const providerEventJSON = `"id":"evt-created","subject":"Planning","start":{"dateTime":"2030-01-07T09:00:00","timeZone":"UTC"},` +
	`"end":{"dateTime":"2030-01-07T10:00:00","timeZone":"UTC"},"isAllDay":false`

func teamsMeeting(t *testing.T) domaincalendar.OnlineMeetingSetting {
	t.Helper()
	setting, err := domaincalendar.EnableOnlineMeeting(domaincalendar.OnlineMeetingProviderTeamsForBusiness)
	if err != nil {
		t.Fatal(err)
	}
	return setting
}

func TestProvider_CalendarOnlineMeetingSupport(t *testing.T) {
	t.Parallel()
	var reads atomic.Int32
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/calendar" {
			reads.Add(1)
			_, _ = w.Write([]byte(`{"allowedOnlineMeetingProviders":["teamsForBusiness"],"defaultOnlineMeetingProvider":"teamsForBusiness"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}, nil)
	support, err := p.CalendarOnlineMeetingSupport(context.Background(), accountID)
	if err != nil {
		t.Fatalf("CalendarOnlineMeetingSupport: %v", err)
	}
	if provider, ok := support.DefaultProvider(); !ok || provider != domaincalendar.OnlineMeetingProviderTeamsForBusiness {
		t.Errorf("support = %v", support)
	}
	if reads.Load() != 1 {
		t.Errorf("settings reads = %d, want 1", reads.Load())
	}
}

func TestProvider_CalendarOnlineMeetingSupportMapsFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		want   error
	}{
		{"forbidden", http.StatusForbidden, appshared.ErrAccessDenied},
		{"unauthorized", http.StatusUnauthorized, appshared.ErrSignInRequired},
		{"unavailable", http.StatusServiceUnavailable, appshared.ErrServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}, nil)
			if _, err := p.CalendarOnlineMeetingSupport(context.Background(), accountID); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestProvider_CreateEventPolicyRefusalNamesTheOnlineMeeting(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		meeting     func(*testing.T) domaincalendar.OnlineMeetingSetting
		wantMeeting bool
	}{
		{"asked for a meeting", teamsMeeting, true},
		{"asked for no meeting", func(*testing.T) domaincalendar.OnlineMeetingSetting { return domaincalendar.OnlineMeetingSetting{} }, false},
		{"turned the meeting off", func(*testing.T) domaincalendar.OnlineMeetingSetting { return domaincalendar.DisableOnlineMeeting() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var posts atomic.Int32
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"code":"ErrorOnlineMeetingNotAllowed","message":"SYNTHETIC_POLICY_TEXT"}}`))
				}
			}, nil)
			_, creation := makeCalendarFixture(t, accountID)
			draft := creation.Draft().WithOnlineMeeting(tc.meeting(t))
			creation, err := domaincalendar.NewEventCreation(creation.View(), draft)
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.CreateEvent(context.Background(), creation)
			if !errors.Is(err, appcalendar.ErrEventCreationRejected) {
				t.Fatalf("error = %v, want ErrEventCreationRejected", err)
			}
			if got := errors.Is(err, appcalendar.ErrOnlineMeetingRejected); got != tc.wantMeeting {
				t.Errorf("names the online meeting = %v, want %v", got, tc.wantMeeting)
			}
			if strings.Contains(err.Error(), "SYNTHETIC_POLICY_TEXT") {
				t.Errorf("error %q echoes the server's message", err)
			}
			if posts.Load() != 1 {
				t.Errorf("POST attempts = %d, want 1", posts.Load())
			}
		})
	}
}

func TestProvider_CreateEventOutcomeUnknownIsNeverBlamedOnTheMeeting(t *testing.T) {
	t.Parallel()
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}, nil)
	_, creation := makeCalendarFixture(t, accountID)
	creation, err := domaincalendar.NewEventCreation(creation.View(), creation.Draft().WithOnlineMeeting(teamsMeeting(t)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.CreateEvent(context.Background(), creation)
	if !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) || errors.Is(err, appcalendar.ErrOnlineMeetingRejected) {
		t.Errorf("error = %v, want an unknown outcome that is not an online meeting refusal", err)
	}
}

func TestProvider_UpdateEventPolicyRefusalNamesTheOnlineMeeting(t *testing.T) {
	t.Parallel()
	reminder, err := domaincalendar.NewReminder(15)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		draft       func(domaincalendar.EventUpdateDraft) domaincalendar.EventUpdateDraft
		wantMeeting bool
	}{
		{"asked for a meeting", func(d domaincalendar.EventUpdateDraft) domaincalendar.EventUpdateDraft {
			return d.WithOnlineMeeting(teamsMeeting(t))
		}, true},
		{"asked for a reminder only", func(d domaincalendar.EventUpdateDraft) domaincalendar.EventUpdateDraft {
			return d.WithReminder(domaincalendar.SetReminder(reminder))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var patches atomic.Int32
			var txID atomic.Value
			p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodPost:
					id, _ := txID.Load().(string)
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{` + providerEventJSON + `,"transactionId":"` + id + `"}`))
				case http.MethodGet:
					_, _ = w.Write([]byte(`{` + providerEventJSON + `,"type":"singleInstance","isOrganizer":true,"attendees":[],"isOnlineMeeting":false,"changeKey":"ck-1"}`))
				case http.MethodPatch:
					patches.Add(1)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"code":"ErrorOnlineMeetingNotAllowed","message":"SYNTHETIC_POLICY_TEXT"}}`))
				}
			}, nil)
			_, creation := makeCalendarFixture(t, accountID)
			txID.Store(creation.ID().UUID().String())
			occurrence, err := p.CreateEvent(context.Background(), creation)
			if err != nil {
				t.Fatalf("CreateEvent: %v", err)
			}
			versioned, err := p.LoadVersionedEvent(context.Background(), occurrence)
			if err != nil {
				t.Fatalf("LoadVersionedEvent: %v", err)
			}
			start, end, _ := versioned.Occurrence().Time().Timed()
			base, err := domaincalendar.NewTimedEventUpdateDraft("Planning", start, end)
			if err != nil {
				t.Fatal(err)
			}
			update, err := domaincalendar.NewEventUpdate(versioned, tc.draft(base))
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.UpdateEvent(context.Background(), update)
			if !errors.Is(err, appcalendar.ErrEventUpdateRejected) {
				t.Fatalf("error = %v, want ErrEventUpdateRejected", err)
			}
			if got := errors.Is(err, appcalendar.ErrOnlineMeetingRejected); got != tc.wantMeeting {
				t.Errorf("names the online meeting = %v, want %v", got, tc.wantMeeting)
			}
			if strings.Contains(err.Error(), "SYNTHETIC_POLICY_TEXT") {
				t.Errorf("error %q echoes the server's message", err)
			}
			if patches.Load() != 1 {
				t.Errorf("PATCH attempts = %d, want 1", patches.Load())
			}
		})
	}
}
