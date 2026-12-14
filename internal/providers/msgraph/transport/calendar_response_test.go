package transport_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/providers/msgraph/transport"
)

func TestAuthority_CalendarEventResponseURL(t *testing.T) {
	t.Parallel()
	_, authority, _ := newTLSFixture(t, http.NotFoundHandler())
	for _, tc := range []struct {
		action calendar.MeetingResponseAction
		suffix string
	}{
		{calendar.MeetingResponseAccept, "/accept"},
		{calendar.MeetingResponseTentativelyAccept, "/tentativelyAccept"},
		{calendar.MeetingResponseDecline, "/decline"},
	} {
		got, err := authority.CalendarEventResponseURL("AAMk/id+1=", tc.action)
		if err != nil {
			t.Fatalf("CalendarEventResponseURL(%v): %v", tc.action, err)
		}
		if !strings.Contains(got.Raw(), "/v1.0/me/events/AAMk%2Fid+1=/") {
			t.Errorf("event id was not escaped as one path segment: %s", got.Raw())
		}
		if !strings.HasSuffix(got.Raw(), tc.suffix) || strings.Contains(got.Raw(), "/beta/") {
			t.Errorf("URL = %s, want a /v1.0 URL ending %s", got.Raw(), tc.suffix)
		}
	}
	if _, err := authority.CalendarEventResponseURL("e1", calendar.MeetingResponseAction(0)); !errors.Is(err, transport.ErrUnsafeLink) {
		t.Errorf("unknown action err = %v, want ErrUnsafeLink", err)
	}
	if _, err := authority.CalendarEventResponseURL("", calendar.MeetingResponseAccept); err == nil {
		t.Error("an empty event id was accepted")
	}
}

func TestClient_PostCalendarEventResponseClassification(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"202 empty is success", http.StatusAccepted, "", nil},
		{"202 with a body is unknown", http.StatusAccepted, `{"x":1}`, transport.ErrCalendarEventResponseOutcomeUnknown},
		{"200 is unknown", http.StatusOK, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"204 is unknown", http.StatusNoContent, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"201 is unknown", http.StatusCreated, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"302 is unknown", http.StatusFound, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"408 is unknown", http.StatusRequestTimeout, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"409 is unknown", http.StatusConflict, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"500 is unknown", http.StatusInternalServerError, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"503 is unknown", http.StatusServiceUnavailable, "", transport.ErrCalendarEventResponseOutcomeUnknown},
		{"401 rejects the token", http.StatusUnauthorized, "", transport.ErrAccessTokenRejected},
		{"403 is access denied", http.StatusForbidden, "", transport.ErrAccessDenied},
		{"429 is rate limited", http.StatusTooManyRequests, "", transport.ErrRateLimited},
		{"404 is a changed event", http.StatusNotFound, "", transport.ErrCalendarEventChanged},
		{"412 is a changed event", http.StatusPreconditionFailed, "", transport.ErrCalendarEventChanged},
		{"400 is a rejection", http.StatusBadRequest, `{"error":{"message":"synthetic"}}`, transport.ErrCalendarEventResponseRejected},
		{"405 is a rejection", http.StatusMethodNotAllowed, "", transport.ErrCalendarEventResponseRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hits atomic.Int32
			var prefer, contentType, method, body string
			_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				prefer, contentType, method = r.Header.Get("Prefer"), r.Header.Get("Content-Type"), r.Method
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
				if tc.status == http.StatusFound {
					w.Header().Set("Location", "https://example.test/elsewhere")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			target, err := authority.CalendarEventResponseURL("e1", calendar.MeetingResponseAccept)
			if err != nil {
				t.Fatal(err)
			}
			err = client.PostCalendarEventResponse(context.Background(), target, []byte(`{"sendResponse":true}`), syntheticAccessToken(t))
			if tc.want == nil && err != nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("PostCalendarEventResponse err = %v, want %v", err, tc.want)
			}
			if hits.Load() != 1 {
				t.Errorf("server saw %d requests, want exactly 1 (no automatic retry)", hits.Load())
			}
			if method != http.MethodPost || prefer != `IdType="ImmutableId"` || contentType != "application/json" || body != `{"sendResponse":true}` {
				t.Errorf("request = %s Prefer=%q Content-Type=%q body=%q", method, prefer, contentType, body)
			}
		})
	}
}

func TestClient_PostCalendarEventResponseTransportFailureIsUncertain(t *testing.T) {
	t.Parallel()
	srv, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	target, err := authority.CalendarEventResponseURL("e1", calendar.MeetingResponseDecline)
	if err != nil {
		t.Fatal(err)
	}
	srv.Close()
	err = client.PostCalendarEventResponse(context.Background(), target, []byte(`{"sendResponse":false}`), syntheticAccessToken(t))
	if !errors.Is(err, transport.ErrCalendarEventResponseOutcomeUnknown) {
		t.Fatalf("PostCalendarEventResponse after a connection failure err = %v, want an unknown outcome", err)
	}
}

func TestCalendarEventEditSelectReadsMeetingProperties(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"organizer", "attendees", "responseStatus", "responseRequested", "isCancelled", "hideAttendees", "changeKey"} {
		if !strings.Contains(","+transport.CalendarEventEditSelect+",", ","+field+",") {
			t.Errorf("CalendarEventEditSelect lacks %s", field)
		}
	}
}
