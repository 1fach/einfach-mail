package transport_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/providers/msgraph/transport"
)

func TestClient_ReadCalendarsSendsNoImmutableIdAndRetriesSafely(t *testing.T) {
	t.Parallel()
	var (
		calls  atomic.Int32
		prefer atomic.Value
	)
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefer.Store(r.Header.Get("Prefer"))
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"value":[]}`))
	}))
	target, err := authority.CalendarsURL()
	if err != nil {
		t.Fatal(err)
	}
	body, err := client.Get(context.Background(), transport.ReadCalendars, target, syntheticAccessToken(t))
	if err != nil || string(body) != `{"value":[]}` {
		t.Fatalf("Get(ReadCalendars) = (%q, %v)", body, err)
	}
	if got := prefer.Load(); got != "" {
		t.Fatalf("Prefer header = %q; calendar containers need no ImmutableId", got)
	}
	if calls.Load() != 2 {
		t.Fatalf("requests = %d; a safe read retries one 429", calls.Load())
	}
}

func TestClient_CalendarDeltaNotFoundMeansTheCalendarIsGone(t *testing.T) {
	t.Parallel()
	_, authority, client := newTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	target, err := authority.CalendarViewDeltaURL(secondaryTestView(t, "gone"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaInitial, target, syntheticAccessToken(t)); !errors.Is(err, transport.ErrCalendarNotFound) {
		t.Fatalf("initial delta 404 = %v, want ErrCalendarNotFound", err)
	}
	// A continuation keeps its existing rule: a rejected cursor is not a missing calendar.
	if _, err := client.GetCalendarDelta(context.Background(), transport.CalendarDeltaContinuation, target, syntheticAccessToken(t)); errors.Is(err, transport.ErrCalendarNotFound) {
		t.Fatalf("continuation 404 = %v, must not claim the calendar is gone", err)
	}
}
