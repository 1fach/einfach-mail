package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
)

func makeCalendarFixture(t *testing.T, accountID shared.AccountID) (domaincalendar.ViewReference, domaincalendar.EventCreation) {
	t.Helper()
	start := time.Date(2030, 1, 7, 0, 0, 0, 0, time.UTC)
	end := time.Date(2030, 1, 14, 0, 0, 0, 0, time.UTC)
	startDate := domaincalendar.DateOf(start)
	endDate := domaincalendar.DateOf(end)
	viewRange, err := domaincalendar.NewViewRange(start, end, startDate, endDate)
	if err != nil {
		t.Fatalf("NewViewRange: %v", err)
	}
	view := domaincalendar.NewViewReference(accountID, viewRange)

	tz, _ := domaincalendar.NewTimeZoneID("UTC")
	ls, _ := domaincalendar.NewLocalDateTime(startDate, 9, 0, 0)
	le, _ := domaincalendar.NewLocalDateTime(startDate, 10, 0, 0)
	draft, err := domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject:    "Planning",
		LocalStart: ls,
		LocalEnd:   le,
		TimeZone:   tz,
		Start:      time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		End:        time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("NewTimedEventDraft: %v", err)
	}
	creation, err := domaincalendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatalf("NewEventCreation: %v", err)
	}
	return view, creation
}

func TestProvider_CalendarDeltaCRUDRecoveryAndZeroRetry(t *testing.T) {
	t.Parallel()

	var writeHits atomic.Int32
	var forceRateLimit atomic.Bool
	var deltaReset atomic.Bool

	var createdTxID atomic.Value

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
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/calendarView/delta":
			if deltaReset.Load() {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"syncStateNotFound","message":"expired"}}`))
				return
			}
			deltaLink := "https://" + r.Host + "/v1.0/me/calendarView/delta?$deltatoken=cal2"
			_, _ = w.Write([]byte(`{"value":[{"id":"evt-1","subject":"Standup","start":{"dateTime":"2030-01-07T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-07T10:00:00","timeZone":"UTC"},"isAllDay":false}],"@odata.deltaLink":"` + deltaLink + `"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendar/events":
			txID, _ := createdTxID.Load().(string)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"evt-created","transactionId":"` + txID + `","subject":"Planning","start":{"dateTime":"2030-01-07T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-07T10:00:00","timeZone":"UTC"},"isAllDay":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/evt-created":
			_, _ = w.Write([]byte(`{"id":"evt-created","subject":"Planning","start":{"dateTime":"2030-01-07T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-07T10:00:00","timeZone":"UTC"},"isAllDay":false,"type":"singleInstance","isOrganizer":true,"attendees":[],"isOnlineMeeting":false,"changeKey":"ck-1","@odata.etag":"W/\"etag-1\""}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/events/evt-created":
			_, _ = w.Write([]byte(`{"id":"evt-created","subject":"Planning Updated","start":{"dateTime":"2030-01-07T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-07T10:00:00","timeZone":"UTC"},"isAllDay":false}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/events/evt-created":
			if r.Header.Get("If-Match") != `W/"etag-1"` {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	caps, err := p.CalendarCapabilities(context.Background())
	if err != nil || caps != domainaccount.FullCalendarCapabilities() {
		t.Fatalf("CalendarCapabilities = (%v, %v)", caps, err)
	}
	strategy, err := p.CalendarSyncStrategy(context.Background())
	if err != nil || strategy != appcalendar.SyncByDelta {
		t.Fatalf("CalendarSyncStrategy = (%v, %v)", strategy, err)
	}

	view, creation := makeCalendarFixture(t, accountID)
	createdTxID.Store(creation.ID().UUID().String())

	if _, err := p.CalendarViewSnapshot(context.Background(), view); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("CalendarViewSnapshot err = %v, want ErrUnsupportedOperation", err)
	}

	deltaResp, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]())
	if err != nil {
		t.Fatalf("CalendarDeltaPage: %v", err)
	}
	page, _, isPage := deltaResp.Page()
	if !isPage || len(page.Changes()) != 1 {
		t.Fatalf("unexpected calendar delta page: %+v", deltaResp)
	}

	deltaReset.Store(true)
	resetResp, err := p.CalendarDeltaPage(context.Background(), view, shared.Some(page.Progress().Link()))
	if err != nil {
		t.Fatalf("CalendarDeltaPage(syncStateNotFound): %v", err)
	}
	if _, _, isReset := resetResp.Reset(); !isReset {
		t.Fatalf("expected calendar delta reset, got %+v", resetResp)
	}

	occ, err := p.CreateEvent(context.Background(), creation)
	if err != nil || occ.ID().Value() != "evt-created" {
		t.Fatalf("CreateEvent = (%v, %v)", occ, err)
	}
	recovered, err := p.RecoverEventCreation(context.Background(), creation)
	if err != nil || recovered.ID().Value() != "evt-created" {
		t.Fatalf("RecoverEventCreation = (%v, %v)", recovered, err)
	}

	versioned, err := p.LoadVersionedEvent(context.Background(), occ)
	if err != nil || versioned.Version().Value() != "ck-1" {
		t.Fatalf("LoadVersionedEvent = (%v, %v)", versioned, err)
	}

	updateDraft, err := domaincalendar.NewTimedEventUpdateDraft(
		"Planning Updated",
		time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("NewTimedEventUpdateDraft: %v", err)
	}
	update, err := domaincalendar.NewEventUpdate(versioned, updateDraft)
	if err != nil {
		t.Fatalf("NewEventUpdate: %v", err)
	}
	updated, err := p.UpdateEvent(context.Background(), update)
	if err != nil {
		t.Fatalf("UpdateEvent: %v", err)
	}
	if subj, ok := updated.Subject().Get(); !ok || subj != "Planning Updated" {
		t.Fatalf("updated subject = (%q, %t)", subj, ok)
	}

	if err := p.DeleteEvent(context.Background(), versioned); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}

	// Zero-retry verification on 429 for calendar writes.
	forceRateLimit.Store(true)
	for _, tc := range []struct {
		name string
		fn   func() error
		want error
	}{
		{"CreateEvent", func() error { _, e := p.CreateEvent(context.Background(), creation); return e }, appcalendar.ErrCreationOutcomeUnknown},
		{"UpdateEvent", func() error { _, e := p.UpdateEvent(context.Background(), update); return e }, appshared.ErrRateLimited},
		{"DeleteEvent", func() error { return p.DeleteEvent(context.Background(), versioned) }, appshared.ErrRateLimited},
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

func TestProvider_Calendar401InvalidationVs403(t *testing.T) {
	t.Parallel()

	var tokenCalls atomic.Int32
	var deltaStatus atomic.Int32
	deltaStatus.Store(http.StatusForbidden)

	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			tok := "cal-access-1"
			if n > 1 {
				tok = "cal-access-2"
			}
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"` + tok + `","refresh_token":"refresh-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-cal","displayName":"Cal User"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1.0/me/calendarView/delta"):
			st := int(deltaStatus.Load())
			if st != http.StatusOK {
				w.WriteHeader(st)
				return
			}
			deltaLink := "https://" + r.Host + "/v1.0/me/calendarView/delta?$deltatoken=cal-done"
			_, _ = w.Write([]byte(`{"value":[],"@odata.deltaLink":"` + deltaLink + `"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-cal", nil)})

	acc := connectTestAccount(t, p)
	view, _ := makeCalendarFixture(t, acc.Profile.ID())

	// 403 does NOT invalidate token.
	if _, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]()); !errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("403 CalendarDeltaPage err = %v, want ErrAccessDenied", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("403 triggered refresh: tokenCalls=%d", tokenCalls.Load())
	}

	// 401 invalidates token so next call refreshes.
	deltaStatus.Store(http.StatusUnauthorized)
	if _, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]()); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("401 CalendarDeltaPage err = %v, want ErrSignInRequired", err)
	}
	deltaStatus.Store(http.StatusOK)
	resp, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]())
	if err != nil {
		t.Fatalf("CalendarDeltaPage after 401 refresh err = %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected 1 refresh after 401, got tokenCalls=%d", tokenCalls.Load())
	}

	// A 400 on a continuation is a rejected saved cursor; on the initial request it is not.
	page, _, _ := resp.Page()
	deltaStatus.Store(http.StatusBadRequest)
	if _, err := p.CalendarDeltaPage(context.Background(), view, shared.Some(page.Progress().Link())); !errors.Is(err, appshared.ErrDeltaCursorRejected) {
		t.Fatalf("400 continuation err = %v, want ErrDeltaCursorRejected", err)
	}
	if _, err := p.CalendarDeltaPage(context.Background(), view, shared.None[domaincalendar.DeltaLink]()); !errors.Is(err, appshared.ErrServiceUnavailable) || errors.Is(err, appshared.ErrDeltaCursorRejected) {
		t.Fatalf("400 initial err = %v, want only ErrServiceUnavailable", err)
	}
}
