package transport_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestPrimaryCalendarOnlineMeetingSupportURLReadsOnlyTheProviderSettings(t *testing.T) {
	t.Parallel()
	got, err := mustProdAuthority(t).PrimaryCalendarOnlineMeetingSupportURL()
	if err != nil {
		t.Fatalf("PrimaryCalendarOnlineMeetingSupportURL: %v", err)
	}
	const want = "https://graph.microsoft.com/v1.0/me/calendar?$select=allowedOnlineMeetingProviders%2CdefaultOnlineMeetingProvider"
	if got.Raw() != want {
		t.Fatalf("URL = %q, want %q", got.Raw(), want)
	}
}

func TestCalendarGraphURLsUseOnlyTheV1Endpoint(t *testing.T) {
	t.Parallel()
	authority := mustProdAuthority(t)
	support, _ := authority.PrimaryCalendarOnlineMeetingSupportURL()
	versioned, err := authority.VersionedCalendarEventURL("synthetic-event")
	if err != nil {
		t.Fatal(err)
	}
	events, _ := authority.PrimaryCalendarEventsURL()
	for _, raw := range []string{support.Raw(), versioned.Raw(), events.Raw()} {
		if !strings.Contains(raw, "/v1.0/") || strings.Contains(raw, "/beta") {
			t.Errorf("URL %q is not a /v1.0/ URL", raw)
		}
	}
	parsed, err := url.Parse(versioned.Raw())
	if err != nil {
		t.Fatal(err)
	}
	selected := strings.Split(parsed.Query().Get("$select"), ",")
	for _, field := range []string{"isOnlineMeeting", "isReminderOn", "reminderMinutesBeforeStart", "onlineMeetingProvider", "seriesMasterId", "recurrence", "changeKey"} {
		found := false
		for _, name := range selected {
			found = found || name == field
		}
		if !found {
			t.Errorf("versioned event $select %q lacks %s", parsed.Query().Get("$select"), field)
		}
	}
}

func TestCalendarEventUpdateClassifiesEveryStatusWithoutRetrying(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]error{
		http.StatusBadRequest:          transport.ErrCalendarEventUpdateRejected,
		http.StatusUnprocessableEntity: transport.ErrCalendarEventUpdateRejected,
		http.StatusMethodNotAllowed:    transport.ErrCalendarEventUpdateRejected,
		http.StatusNotFound:            transport.ErrCalendarEventChanged,
		http.StatusPreconditionFailed:  transport.ErrCalendarEventChanged,
		http.StatusConflict:            transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusRequestTimeout:      transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusInternalServerError: transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusBadGateway:          transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusFound:               transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusNoContent:           transport.ErrCalendarEventUpdateOutcomeUnknown,
		http.StatusUnauthorized:        transport.ErrAccessTokenRejected,
		http.StatusForbidden:           transport.ErrAccessDenied,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":{"message":"SYNTHETIC_SERVER_TEXT"}}`))
			}))
			target, err := authority.CalendarEventURL("synthetic-event")
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.PatchJSON(context.Background(), transport.PatchJSONRequest{
				Operation: transport.PatchCalendarEventUpdate,
				URL:       target,
				Body:      []byte(`{"isOnlineMeeting":true}`),
			}, syntheticAccessToken(t))
			if !errors.Is(err, want) {
				t.Fatalf("PATCH %d error = %v, want %v", status, err, want)
			}
			if strings.Contains(err.Error(), "SYNTHETIC_SERVER_TEXT") {
				t.Errorf("error %q echoes the server's message", err)
			}
			if hits.Load() != 1 {
				t.Errorf("PATCH %d made %d attempts, want exactly 1", status, hits.Load())
			}
		})
	}
}

func TestReadCalendarSettingsSendsOneSafeGetWithoutAnImmutableIDPreference(t *testing.T) {
	t.Parallel()
	var method, prefer, path string
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, prefer, path = r.Method, r.Header.Get("Prefer"), r.URL.Path
		_, _ = w.Write([]byte(`{"allowedOnlineMeetingProviders":["teamsForBusiness"]}`))
	}))
	target, err := authority.PrimaryCalendarOnlineMeetingSupportURL()
	if err != nil {
		t.Fatal(err)
	}
	body, err := client.Get(context.Background(), transport.ReadCalendarSettings, target, syntheticAccessToken(t))
	if err != nil || !strings.Contains(string(body), "teamsForBusiness") {
		t.Fatalf("Get = (%q, %v)", body, err)
	}
	if method != http.MethodGet || prefer != "" || path != "/v1.0/me/calendar" {
		t.Fatalf("request = %s %s Prefer=%q", method, path, prefer)
	}
}
