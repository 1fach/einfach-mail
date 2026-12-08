package provider_test

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

func TestProvider_RecurringSeriesCreateLoadUpdateDeleteAndZeroRetry(t *testing.T) {
	t.Parallel()

	var writeHits atomic.Int32
	var forceRateLimit atomic.Bool
	var transactionID atomic.Value
	const series = `"id":"series-1","type":"seriesMaster","subject":"Synthetic standup","isAllDay":false,` +
		`"isReminderOn":false,"isOnlineMeeting":false,"isOrganizer":true,"attendees":[],` +
		`"changeKey":"ck-1","@odata.etag":"W/\"etag-1\"",` +
		`"start":{"dateTime":"2030-01-07T09:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-07T10:00:00.0000000","timeZone":"UTC"},` +
		`"recurrence":{"pattern":{"type":"weekly","interval":1,"month":0,"dayOfMonth":0,"daysOfWeek":["monday"],` +
		`"firstDayOfWeek":"sunday","index":"first"},"range":{"type":"noEnd","startDate":"2030-01-07",` +
		`"endDate":"0001-01-01","numberOfOccurrences":0,"recurrenceTimeZone":"UTC"}}`
	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			writeHits.Add(1)
			if forceRateLimit.Load() {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendar/events":
			txID, _ := transactionID.Load().(string)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{` + series + `,"transactionId":"` + txID + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/series-1":
			_, _ = w.Write([]byte(`{` + series + `}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/events/series-1":
			_, _ = w.Write([]byte(`{` + series + `}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/events/series-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	view, oneOff := makeCalendarFixture(t, accountID)
	creation := weeklyCreationIn(t, oneOff)
	transactionID.Store(creation.ID().UUID().String())
	ctx := context.Background()

	if _, err := p.CreateRecurringEvent(ctx, creation); err != nil {
		t.Fatalf("CreateRecurringEvent: %v", err)
	}
	master, err := p.RecoverRecurringEventCreation(ctx, creation)
	if err != nil || master.ID().Value() != "series-1" {
		t.Fatalf("RecoverRecurringEventCreation = (%v, %v)", master, err)
	}
	versioned, err := p.LoadVersionedSeriesMaster(ctx, view, master.ID())
	if err != nil || versioned.Version().Value() != "ck-1" {
		t.Fatalf("LoadVersionedSeriesMaster = (%v, %v)", versioned, err)
	}
	draft, err := domaincalendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Synthetic renamed")
	if err != nil {
		t.Fatal(err)
	}
	update, err := domaincalendar.NewSeriesMasterUpdate(versioned, draft)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteSeriesMaster(ctx, versioned); err != nil {
		t.Fatalf("DeleteSeriesMaster: %v", err)
	}

	forceRateLimit.Store(true)
	for _, tc := range []struct {
		name string
		fn   func() error
		want error
	}{
		{"CreateRecurringEvent", func() error { _, e := p.CreateRecurringEvent(ctx, creation); return e }, appcalendar.ErrCreationOutcomeUnknown},
		{"UpdateSeriesMaster", func() error { _, e := p.UpdateSeriesMaster(ctx, update); return e }, appshared.ErrRateLimited},
		{"DeleteSeriesMaster", func() error { return p.DeleteSeriesMaster(ctx, versioned) }, appshared.ErrRateLimited},
	} {
		before := writeHits.Load()
		err := tc.fn()
		if after := writeHits.Load(); after-before != 1 {
			t.Fatalf("%s made %d write attempts on 429, want 1", tc.name, after-before)
		}
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// weeklyCreationIn turns a one-off timed creation into a weekly series that
// starts on the same day and repeats on that weekday.
func weeklyCreationIn(t *testing.T, oneOff domaincalendar.EventCreation) domaincalendar.EventCreation {
	t.Helper()
	draft := oneOff.Draft()
	pattern, err := domaincalendar.NewWeeklyRecurrencePattern(1, []time.Weekday{time.Monday}, time.Sunday)
	if err != nil {
		t.Fatal(err)
	}
	span, err := domaincalendar.NewNoEndRecurrenceRange(draft.LocalStart().Date(), draft.TimeZone().Value())
	if err != nil {
		t.Fatal(err)
	}
	recurrence, err := domaincalendar.NewRecurrence(pattern, span)
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithRecurrence(recurrence)
	if err != nil {
		t.Fatal(err)
	}
	creation, err := domaincalendar.NewEventCreation(oneOff.View(), draft)
	if err != nil {
		t.Fatal(err)
	}
	return creation
}
