package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func sampleCalendarView(t *testing.T) calendar.ViewReference {
	t.Helper()
	accID, _ := shared.NewAccountID("acc-1")
	startDate, _ := calendar.NewDate(2030, time.January, 7)
	endDate, _ := calendar.NewDate(2030, time.January, 14)
	vr, err := calendar.NewViewRange(startDate.MidnightUTC(), endDate.MidnightUTC(), startDate, endDate)
	if err != nil {
		t.Fatalf("NewViewRange: %v", err)
	}
	return calendar.NewViewReference(accID, vr)
}

func TestWireCalendarEvent_SparseNullVsOmittedAndRemoved(t *testing.T) {
	t.Parallel()

	view := sampleCalendarView(t)

	var full wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{
		"id": "evt-1",
		"subject": "Standup",
		"location": {"displayName": "Room 4"},
		"start": {"dateTime": "2030-01-08T09:00:00.0000000", "timeZone": "UTC"},
		"end": {"dateTime": "2030-01-08T09:30:00.0000000", "timeZone": "UTC"},
		"isAllDay": false,
		"originalStartTimeZone": "Europe/Berlin",
		"originalEndTimeZone": "Europe/Berlin"
	}`), &full); err != nil {
		t.Fatalf("Unmarshal full event: %v", err)
	}
	occ, err := full.ToOccurrence(view)
	if err != nil {
		t.Fatalf("ToOccurrence: %v", err)
	}

	// Sparse patch: explicit null clears location & originalEndTimeZone; omitted subject/start/end stay intact.
	var sparse wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{
		"id": "evt-1",
		"location": null,
		"originalEndTimeZone": null
	}`), &sparse); err != nil {
		t.Fatalf("Unmarshal sparse event: %v", err)
	}
	change, err := sparse.ToDeltaChange()
	if err != nil {
		t.Fatalf("ToDeltaChange: %v", err)
	}
	patch, ok := change.Upsert()
	if !ok {
		t.Fatalf("expected upsert change")
	}
	if err := patch.ApplyTo(&occ); err != nil {
		t.Fatalf("ApplyTo: %v", err)
	}
	if subj, ok := occ.Subject().Get(); !ok || subj != "Standup" {
		t.Fatalf("omitted subject should remain Standup")
	}
	if occ.Location().IsSome() || occ.OriginalEndTimeZone().IsSome() {
		t.Fatalf("explicit null must clear location and originalEndTimeZone")
	}
	if !occ.OriginalStartTimeZone().IsSome() {
		t.Fatalf("omitted originalStartTimeZone must remain unchanged")
	}

	// Explicit null on start/end/isAllDay or non-UTC timeZone must fail.
	for _, bad := range []string{
		`{"id":"evt-1","start":null}`,
		`{"id":"evt-1","end":null}`,
		`{"id":"evt-1","isAllDay":null}`,
		`{"id":"evt-1","start":{"dateTime":"2030-01-08T09:00:00","timeZone":"America/New_York"}}`,
	} {
		var badEv wire.WireCalendarEvent
		_ = json.Unmarshal([]byte(bad), &badEv)
		if _, err := badEv.ToDeltaChange(); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("ToDeltaChange(%s) err = %v, want ErrInvalidRecord", bad, err)
		}
	}
}

func TestAPI_CalendarDeltaAndCRUDAndVersionDrift(t *testing.T) {
	t.Parallel()

	view := sampleCalendarView(t)
	startDate, _ := calendar.NewDate(2030, time.January, 8)
	localStart, _ := calendar.NewLocalDateTime(startDate, 9, 0, 0)
	localEnd, _ := calendar.NewLocalDateTime(startDate, 10, 0, 0)
	tz, _ := calendar.NewTimeZoneID("UTC")
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    "Planning",
		LocalStart: localStart,
		LocalEnd:   localEnd,
		TimeZone:   tz,
		Start:      localStart.AssumeUTC(),
		End:        localEnd.AssumeUTC(),
	})
	if err != nil {
		t.Fatalf("NewTimedEventDraft: %v", err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatalf("NewEventCreation: %v", err)
	}

	var currentChangeKey = "ck-1"
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/calendarView/delta":
			if r.URL.RawQuery == "expired=1" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"syncStateNotFound","message":"expired"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[{"id":"evt-1","subject":"Planning","start":{"dateTime":"2030-01-08T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-08T10:00:00","timeZone":"UTC"},"isAllDay":false}],"@odata.deltaLink":"https://` + r.Host + `/v1.0/me/calendarView/delta?expired=1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendar/events":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			txID, _ := body["transactionId"].(string)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"evt-1","transactionId":"` + txID + `","subject":"Planning","start":{"dateTime":"2030-01-08T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-08T10:00:00","timeZone":"UTC"},"isAllDay":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/evt-1":
			_, _ = w.Write([]byte(`{"id":"evt-1","@odata.etag":"W/\"etag-1\"","changeKey":"` + currentChangeKey + `","type":"singleInstance","isOrganizer":true,"attendees":[],"isOnlineMeeting":false,"isAllDay":false,"subject":"Planning","start":{"dateTime":"2030-01-08T09:00:00","timeZone":"UTC"},"end":{"dateTime":"2030-01-08T10:00:00","timeZone":"UTC"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/events/evt-1":
			_, _ = w.Write([]byte(`{"id":"evt-1","subject":"Updated Planning"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/events/evt-1":
			if r.Header.Get("If-Match") != `W/"etag-1"` {
				t.Errorf("DELETE missing expected If-Match, got %q", r.Header.Get("If-Match"))
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	_ = srv

	tok := syntheticToken(t)
	deltaRes, err := api.CalendarDeltaPage(context.Background(), view, wire.InitialCalendarDeltaRequest(), tok)
	if err != nil || deltaRes.IsReset || !deltaRes.Page.Progress().IsComplete() {
		t.Fatalf("initial CalendarDeltaPage = (%+v, %v)", deltaRes, err)
	}

	// Continuation hits syncStateNotFound -> typed Reset with no reset link.
	resetRes, err := api.CalendarDeltaPage(
		context.Background(),
		view,
		wire.ContinueCalendarDeltaRequest(deltaRes.Page.Progress().Link()),
		tok,
	)
	if err != nil || !resetRes.IsReset || resetRes.ResetLink.IsSome() {
		t.Fatalf("continuation syncStateNotFound = (%+v, %v)", resetRes, err)
	}

	// Create + LoadVersioned + Update + Delete.
	created, err := api.CreateCalendarEvent(context.Background(), creation, tok)
	if err != nil || created.ID().Value() != "evt-1" {
		t.Fatalf("CreateCalendarEvent = (%v, %v)", created, err)
	}
	versioned, err := api.LoadVersionedCalendarEvent(context.Background(), created, tok)
	if err != nil || versioned.Version().Value() != "ck-1" {
		t.Fatalf("LoadVersionedCalendarEvent = (%v, %v)", versioned, err)
	}

	updateDraft, _ := calendar.NewTimedEventUpdateDraft("Updated Planning", localStart.AssumeUTC(), localEnd.AssumeUTC())
	updateReq, _ := calendar.NewEventUpdate(versioned, updateDraft)
	updated, err := api.UpdateCalendarEvent(context.Background(), updateReq, tok)
	if err != nil {
		t.Fatalf("UpdateCalendarEvent: %v", err)
	}
	if subj, ok := updated.Subject().Get(); !ok || subj != "Updated Planning" {
		t.Fatalf("updated subject = (%q, %v), want Updated Planning", subj, ok)
	}

	if err := api.DeleteCalendarEvent(context.Background(), versioned, tok); err != nil {
		t.Fatalf("DeleteCalendarEvent: %v", err)
	}

	// ChangeKey drift must abort update/delete with ErrCalendarEventChanged.
	currentChangeKey = "ck-drifted"
	if err := api.DeleteCalendarEvent(context.Background(), versioned, tok); !errors.Is(err, transport.ErrCalendarEventChanged) {
		t.Fatalf("drifted DeleteCalendarEvent err = %v, want ErrCalendarEventChanged", err)
	}
}

// TestAPI_CalendarDeltaRecurringSeriesShapes pins Graph's calendarView/delta key
// sets for a recurring series: a full seriesMaster, sparse occurrence records
// (no subject, location, isAllDay or zones), a full exception and a full
// singleInstance. Synthetic data only.
func TestAPI_CalendarDeltaRecurringSeriesShapes(t *testing.T) {
	t.Parallel()

	view := sampleCalendarView(t)
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":[
			{"@odata.etag":"W/\"m\"","@odata.type":"#microsoft.graph.event","id":"master-1","type":"seriesMaster",
			 "subject":"Weekly sync","location":{"displayName":"Room A"},"isAllDay":false,
			 "originalStartTimeZone":"Europe/Berlin","originalEndTimeZone":"Europe/Berlin",
			 "start":{"dateTime":"2030-01-01T09:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-01T09:30:00.0000000","timeZone":"UTC"},
			 "recurrence":{"pattern":{"type":"daily","interval":1},"range":{"type":"noEnd","startDate":"2030-01-01"}}},
			{"@odata.etag":"W/\"o1\"","@odata.type":"#microsoft.graph.event","id":"occ-1","seriesMasterId":"master-1","type":"occurrence",
			 "start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-08T09:30:00.0000000","timeZone":"UTC"}},
			{"@odata.etag":"W/\"o2\"","@odata.type":"#microsoft.graph.event","id":"occ-2","seriesMasterId":"master-1","type":"occurrence",
			 "start":{"dateTime":"2030-01-09T08:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-09T08:30:00.0000000","timeZone":"UTC"}},
			{"@odata.etag":"W/\"x\"","@odata.type":"#microsoft.graph.event","id":"exc-1","seriesMasterId":"master-1","type":"exception",
			 "subject":"Weekly sync (moved)","location":{"displayName":"Room B"},"isAllDay":false,
			 "originalStartTimeZone":"Europe/Berlin","originalEndTimeZone":"Europe/Berlin",
			 "start":{"dateTime":"2030-01-10T10:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-10T10:30:00.0000000","timeZone":"UTC"}},
			{"@odata.etag":"W/\"s\"","@odata.type":"#microsoft.graph.event","id":"single-1","type":"singleInstance",
			 "subject":"One-off","location":{"displayName":"Room C"},"isAllDay":false,
			 "originalStartTimeZone":"Europe/Berlin","originalEndTimeZone":"Europe/Berlin",
			 "start":{"dateTime":"2030-01-11T10:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-11T10:30:00.0000000","timeZone":"UTC"}}
		],"@odata.deltaLink":"https://` + r.Host + `/v1.0/me/calendarView/delta?token=done"}`))
	}))

	res, err := api.CalendarDeltaPage(context.Background(), view, wire.InitialCalendarDeltaRequest(), syntheticToken(t))
	if err != nil {
		t.Fatalf("CalendarDeltaPage: %v", err)
	}
	changes := res.Page.Changes()
	if len(changes) != 5 {
		t.Fatalf("changes = %d, want 5", len(changes))
	}

	// The master is a template and an occurrence is a sparse reference to it:
	// neither is a self-contained event that can be stored on its own.
	for _, change := range changes[:3] {
		if _, isPlainUpsert := change.Upsert(); isPlainUpsert {
			t.Errorf("change %q (series master or occurrence) is a plain upsert", change.ID().Value())
		}
	}

	template, ok := changes[0].SeriesMaster()
	if !ok {
		t.Fatalf("change %q is not a series master", changes[0].ID().Value())
	}
	series, err := template.NewTemplate()
	if err != nil {
		t.Fatalf("NewTemplate: %v", err)
	}
	if subject, _ := series.Subject().Get(); subject != "Weekly sync" || series.IsAllDay() {
		t.Errorf("series template = subject %q all-day %v, want the master's own fields", subject, series.IsAllDay())
	}
	for i, wantStart := range []time.Time{
		time.Date(2030, time.January, 8, 9, 0, 0, 0, time.UTC),
		time.Date(2030, time.January, 9, 8, 0, 0, 0, time.UTC),
	} {
		instance, ok := changes[i+1].SeriesInstance()
		if !ok || instance.MasterID().Value() != "master-1" || !instance.Start().Equal(wantStart) ||
			!instance.End().Equal(wantStart.Add(30*time.Minute)) {
			t.Errorf("occurrence %q does not carry its series and Graph-supplied instants", changes[i+1].ID().Value())
		}
	}

	// Exceptions and single instances keep their own full fields.
	for _, change := range changes[3:] {
		patch, isUpsert := change.Upsert()
		if !isUpsert {
			t.Fatalf("change %q is not an upsert", change.ID().Value())
		}
		occ, err := patch.NewOccurrence(view, change.ID())
		if err != nil {
			t.Fatalf("NewOccurrence for %q: %v", change.ID().Value(), err)
		}
		if _, ok := occ.Subject().Get(); !ok {
			t.Errorf("%q lost its own subject", change.ID().Value())
		}
	}
}

func TestWireCalendarEvent_SparseOccurrenceRequiresSeriesAndInstants(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"missing series id": `{"id":"occ-1","type":"occurrence",
			"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},
			"end":{"dateTime":"2030-01-08T09:30:00.0000000","timeZone":"UTC"}}`,
		"missing end": `{"id":"occ-1","type":"occurrence","seriesMasterId":"master-1",
			"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"}}`,
		"empty range": `{"id":"occ-1","type":"occurrence","seriesMasterId":"master-1",
			"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},
			"end":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var ev wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(raw), &ev); err != nil {
				t.Fatal(err)
			}
			if _, err := ev.ToDeltaChange(); !errors.Is(err, transport.ErrInvalidRecord) {
				t.Fatalf("ToDeltaChange error = %v, want ErrInvalidRecord", err)
			}
		})
	}
}

// TestAPI_CalendarDeltaExceptionCarriesItsSeriesMaster pins what Graph sends
// when a series is deleted: one removal record with the master id and no
// type or seriesMasterId, nothing for the exception. The exception's own
// record is the only place its master link appears. Synthetic data only.
func TestAPI_CalendarDeltaExceptionCarriesItsSeriesMaster(t *testing.T) {
	t.Parallel()

	view := sampleCalendarView(t)
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"value":[
			{"@odata.etag":"W/\"x\"","@odata.type":"#microsoft.graph.event","id":"exc-1","seriesMasterId":"master-1","type":"exception",
			 "subject":"Weekly sync (moved)","location":{"displayName":"Room B"},"isAllDay":false,
			 "originalStartTimeZone":"Europe/Berlin","originalEndTimeZone":"Europe/Berlin",
			 "start":{"dateTime":"2030-01-10T10:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-10T10:30:00.0000000","timeZone":"UTC"}},
			{"@odata.etag":"W/\"s\"","@odata.type":"#microsoft.graph.event","id":"single-1","type":"singleInstance",
			 "subject":"One-off","location":{"displayName":"Room C"},"isAllDay":false,
			 "originalStartTimeZone":"Europe/Berlin","originalEndTimeZone":"Europe/Berlin",
			 "start":{"dateTime":"2030-01-11T10:00:00.0000000","timeZone":"UTC"},
			 "end":{"dateTime":"2030-01-11T10:30:00.0000000","timeZone":"UTC"}},
			{"id":"master-1","@removed":{"reason":"deleted"}}
		],"@odata.deltaLink":"https://` + r.Host + `/v1.0/me/calendarView/delta?token=done"}`))
	}))

	res, err := api.CalendarDeltaPage(context.Background(), view, wire.InitialCalendarDeltaRequest(), syntheticToken(t))
	if err != nil {
		t.Fatalf("CalendarDeltaPage: %v", err)
	}
	changes := res.Page.Changes()
	if len(changes) != 3 {
		t.Fatalf("changes = %d, want 3", len(changes))
	}

	exception := changes[0]
	patch, isUpsert := exception.Upsert()
	if !isUpsert {
		t.Fatal("exception is not an upsert: it must keep its own full fields")
	}
	occ, err := patch.NewOccurrence(view, exception.ID())
	if err != nil {
		t.Fatalf("exception NewOccurrence: %v", err)
	}
	if subject, _ := occ.Subject().Get(); subject != "Weekly sync (moved)" {
		t.Errorf("exception subject = %q, want its own subject", subject)
	}
	masterID, linked := exception.ExceptionOf()
	if !linked || masterID.Value() != "master-1" {
		t.Errorf("exception master link = (%v, %v), want master-1", masterID, linked)
	}

	if _, linked := changes[1].ExceptionOf(); linked {
		t.Error("single instance must not be linked to a series")
	}
	if !changes[2].IsRemoved() || changes[2].ID().Value() != "master-1" {
		t.Error("removal record must map to a removal of the master id")
	}
}
