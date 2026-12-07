package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

// Graph requires an all-day event's start and end to be midnight in one time
// zone (the event resource's isAllDay property, Microsoft Graph v1.0). The
// client writes both in UTC, which is also how Graph returns an event that
// Outlook on the web created, and which the read adapter accepts.

func mustDate(t *testing.T, year int, month time.Month, day int) calendar.Date {
	t.Helper()
	value, err := calendar.NewDate(year, month, day)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func decodeJSONObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("payload is not a JSON object: %v", err)
	}
	return object
}

func allDayCreationFor(t *testing.T, view calendar.ViewReference, start, endExclusive calendar.Date) calendar.EventCreation {
	t.Helper()
	draft, err := calendar.NewAllDayEventDraft("Synthetic offsite", start, endExclusive)
	if err != nil {
		t.Fatalf("NewAllDayEventDraft: %v", err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatalf("NewEventCreation: %v", err)
	}
	return creation
}

func TestEncodeCreateCalendarEventRequest_AllDayIsMidnightUTCWithTheExclusiveEnd(t *testing.T) {
	t.Parallel()
	creation := allDayCreationFor(t, sampleCalendarView(t), mustDate(t, 2030, time.January, 8), mustDate(t, 2030, time.January, 10))

	payload, err := wire.EncodeCreateCalendarEventRequest(creation)
	if err != nil {
		t.Fatalf("EncodeCreateCalendarEventRequest: %v", err)
	}
	want := map[string]any{
		"subject":       "Synthetic offsite",
		"isAllDay":      true,
		"start":         map[string]any{"dateTime": "2030-01-08T00:00:00", "timeZone": "UTC"},
		"end":           map[string]any{"dateTime": "2030-01-10T00:00:00", "timeZone": "UTC"},
		"transactionId": creation.ID().UUID().String(),
	}
	if got := decodeJSONObject(t, payload); !reflect.DeepEqual(got, want) {
		t.Fatalf("payload = %v, want %v", got, want)
	}
}

func TestEncodeCreateCalendarEventRequest_TimedEventsDoNotCarryIsAllDay(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	start := mustDate(t, 2030, time.January, 8).MidnightUTC().Add(9 * time.Hour)
	local, _ := calendar.NewLocalDateTime(mustDate(t, 2030, time.January, 8), 9, 0, 0)
	localEnd, _ := calendar.NewLocalDateTime(mustDate(t, 2030, time.January, 8), 10, 0, 0)
	tz, _ := calendar.NewTimeZoneID("UTC")
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject: "Synthetic review", LocalStart: local, LocalEnd: localEnd, TimeZone: tz,
		Start: start, End: start.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := wire.EncodeCreateCalendarEventRequest(creation)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := decodeJSONObject(t, payload)["isAllDay"]; present {
		t.Fatalf("a timed event payload must not set isAllDay: %s", payload)
	}
}

// versionedFixtureEvent returns the editable event the update tests start from.
func versionedFixtureEvent(t *testing.T, view calendar.ViewReference, allDay bool, start, end time.Time) calendar.VersionedEvent {
	t.Helper()
	var timePatch calendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(allDay)
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Synthetic offsite"))
	patch.SetTime(timePatch)
	id, _ := shared.NewEventID("evt-1")
	occurrence, err := patch.NewOccurrence(view, id)
	if err != nil {
		t.Fatal(err)
	}
	version, _ := calendar.NewEventVersion("ck-1")
	versioned := calendar.NewVersionedEvent(occurrence, version)
	return versioned
}

func TestEncodeCalendarEventUpdateRequest_AllDayShapes(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	day, next := mustDate(t, 2030, time.January, 8), mustDate(t, 2030, time.January, 9)
	timed := versionedFixtureEvent(t, view, false, day.MidnightUTC().Add(9*time.Hour), day.MidnightUTC().Add(10*time.Hour))
	allDay := versionedFixtureEvent(t, view, true, day.MidnightUTC(), next.MidnightUTC())

	update := func(source calendar.VersionedEvent, draft calendar.EventUpdateDraft, err error) calendar.EventUpdate {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		result, err := calendar.NewEventUpdate(source, draft)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	allDayDraft := func(subject string, start, end calendar.Date) calendar.EventUpdateDraft {
		draft, err := calendar.NewAllDayEventUpdateDraft(subject, start, end)
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	timedDraft, timedErr := calendar.NewTimedEventUpdateDraft("Synthetic offsite", day.MidnightUTC().Add(13*time.Hour), day.MidnightUTC().Add(14*time.Hour))

	tests := []struct {
		name   string
		update calendar.EventUpdate
		want   map[string]any
	}{
		{
			name:   "timed event becomes all-day",
			update: update(timed, allDayDraft("Synthetic offsite", day, next), nil),
			want: map[string]any{
				"isAllDay": true,
				"start":    map[string]any{"dateTime": "2030-01-08T00:00:00", "timeZone": "UTC"},
				"end":      map[string]any{"dateTime": "2030-01-09T00:00:00", "timeZone": "UTC"},
			},
		},
		{
			name:   "all-day event becomes timed",
			update: update(allDay, timedDraft, timedErr),
			want: map[string]any{
				"isAllDay": false,
				"start":    map[string]any{"dateTime": "2030-01-08T13:00:00", "timeZone": "UTC"},
				"end":      map[string]any{"dateTime": "2030-01-08T14:00:00", "timeZone": "UTC"},
			},
		},
		{
			name:   "all-day dates move with the exclusive end",
			update: update(allDay, allDayDraft("Synthetic offsite", next, mustDate(t, 2030, time.January, 11)), nil),
			want: map[string]any{
				"start": map[string]any{"dateTime": "2030-01-09T00:00:00", "timeZone": "UTC"},
				"end":   map[string]any{"dateTime": "2030-01-11T00:00:00", "timeZone": "UTC"},
			},
		},
		{
			name:   "all-day rename sends only the subject",
			update: update(allDay, allDayDraft("Renamed", day, next), nil),
			want:   map[string]any{"subject": "Renamed"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			payload, err := wire.EncodeCalendarEventUpdateRequest(test.update)
			if err != nil {
				t.Fatalf("EncodeCalendarEventUpdateRequest: %v", err)
			}
			if got := decodeJSONObject(t, payload); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("payload = %v, want %v", got, test.want)
			}
		})
	}
}

// allDayRoundTripCases cover the boundaries where a date shifted by a zone
// conversion would land on the wrong day: a clock change, a month end, a year
// end and a leap day. The write is zone independent, so each case names the
// dates the user picked and the test requires them back unchanged.
var allDayRoundTripCases = []struct {
	name       string
	start, end [3]int // year, month, day; end is the exclusive next day
}{
	{"europe spring clock change", [3]int{2030, 3, 31}, [3]int{2030, 4, 1}},
	{"europe autumn clock change", [3]int{2030, 10, 27}, [3]int{2030, 10, 28}},
	{"us spring clock change", [3]int{2030, 3, 10}, [3]int{2030, 3, 11}},
	{"us autumn clock change", [3]int{2030, 11, 3}, [3]int{2030, 11, 4}},
	{"month end", [3]int{2030, 1, 31}, [3]int{2030, 2, 1}},
	{"year end", [3]int{2030, 12, 31}, [3]int{2031, 1, 1}},
	{"leap day", [3]int{2028, 2, 29}, [3]int{2028, 3, 1}},
	{"multi-day across the year end", [3]int{2030, 12, 30}, [3]int{2031, 1, 3}},
}

func wideViewFor(t *testing.T, year int) calendar.ViewReference {
	t.Helper()
	accID, _ := shared.NewAccountID("acc-1")
	start := mustDate(t, year-1, time.December, 1)
	end := mustDate(t, year+1, time.December, 31)
	vr, err := calendar.NewViewRange(start.MidnightUTC(), end.MidnightUTC(), start, end)
	if err != nil {
		t.Fatal(err)
	}
	return calendar.NewViewReference(accID, vr)
}

func TestAllDayCreateRoundTripsThroughTheReadAdapterUnchanged(t *testing.T) {
	t.Parallel()
	for _, test := range allDayRoundTripCases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			start := mustDate(t, test.start[0], time.Month(test.start[1]), test.start[2])
			end := mustDate(t, test.end[0], time.Month(test.end[1]), test.end[2])
			creation := allDayCreationFor(t, wideViewFor(t, test.start[0]), start, end)
			payload, err := wire.EncodeCreateCalendarEventRequest(creation)
			if err != nil {
				t.Fatal(err)
			}
			// Graph echoes the written values with seven fractional digits.
			var sent struct {
				Start wire.WireDateTimeTimeZone `json:"start"`
				End   wire.WireDateTimeTimeZone `json:"end"`
			}
			if err := json.Unmarshal(payload, &sent); err != nil {
				t.Fatal(err)
			}
			response, _ := json.Marshal(map[string]any{
				"id":            "evt-1",
				"transactionId": creation.ID().UUID().String(),
				"subject":       "Synthetic offsite",
				"isAllDay":      true,
				"start":         map[string]any{"dateTime": *sent.Start.DateTime + ".0000000", "timeZone": *sent.Start.TimeZone},
				"end":           map[string]any{"dateTime": *sent.End.DateTime + ".0000000", "timeZone": *sent.End.TimeZone},
			})
			var event wire.WireCalendarEvent
			if err := json.Unmarshal(response, &event); err != nil {
				t.Fatal(err)
			}
			occurrence, err := event.ToCreatedOccurrence(creation)
			if err != nil {
				t.Fatalf("ToCreatedOccurrence: %v", err)
			}
			gotStart, gotEnd, allDay := occurrence.Time().AllDay()
			if !allDay || gotStart != start || gotEnd != end {
				t.Fatalf("read back (%v, %v, %v), want the picked dates (%v, %v)", gotStart, gotEnd, allDay, start, end)
			}
		})
	}
}

func TestReadAdapterMapsAnOWACreatedAllDayEventToItsHalfOpenDateRange(t *testing.T) {
	t.Parallel()
	var event wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{
		"id": "evt-owa",
		"subject": "Synthetic all-day",
		"isAllDay": true,
		"start": {"dateTime": "2027-03-26T00:00:00.0000000", "timeZone": "UTC"},
		"end": {"dateTime": "2027-03-27T00:00:00.0000000", "timeZone": "UTC"},
		"originalStartTimeZone": "UTC",
		"originalEndTimeZone": "UTC"
	}`), &event); err != nil {
		t.Fatal(err)
	}
	occurrence, err := event.ToOccurrence(wideViewFor(t, 2027))
	if err != nil {
		t.Fatal(err)
	}
	start, end, allDay := occurrence.Time().AllDay()
	if !allDay || start != mustDate(t, 2027, time.March, 26) || end != mustDate(t, 2027, time.March, 27) {
		t.Fatalf("read (%v, %v, %v), want 2027-03-26 to 2027-03-27", start, end, allDay)
	}
}

func TestToVersionedEvent_AllowsAllDaySingleInstancesOnly(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	const allDayBody = `"subject":"Synthetic offsite","isAllDay":true,` +
		`"start":{"dateTime":"2030-05-01T00:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-05-02T00:00:00.0000000","timeZone":"UTC"},` +
		`"changeKey":"ck-1","isOrganizer":true,`
	tests := []struct {
		name     string
		body     string
		editable bool
	}{
		{"all-day single instance", `{"id":"e","type":"singleInstance","attendees":[],"isOnlineMeeting":false,` + allDayBody + `"x":0}`, true},
		{"all-day meeting with attendees", `{"id":"e","type":"singleInstance","attendees":[{}],"isOnlineMeeting":false,` + allDayBody + `"x":0}`, false},
		{"all-day online meeting", `{"id":"e","type":"singleInstance","attendees":[],"isOnlineMeeting":true,` + allDayBody + `"x":0}`, true},
		{"all-day unknown online meeting state", `{"id":"e","type":"singleInstance","attendees":[],"isOnlineMeeting":null,` + allDayBody + `"x":0}`, false},
		{"all-day missing online meeting state", `{"id":"e","type":"singleInstance","attendees":[],` + allDayBody + `"x":0}`, false},
		{"all-day series master", `{"id":"e","type":"seriesMaster","attendees":[],"isOnlineMeeting":false,` + allDayBody + `"x":0}`, false},
		{"all-day exception", `{"id":"e","type":"exception","attendees":[],"isOnlineMeeting":false,` + allDayBody + `"x":0}`, false},
		{"missing all-day flag", `{"id":"e","type":"singleInstance","attendees":[],"isOnlineMeeting":false,"isOrganizer":true,"changeKey":"ck-1","subject":"S"}`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(test.body), &event); err != nil {
				t.Fatal(err)
			}
			versioned, err := event.ToVersionedEvent(view)
			if test.editable {
				if err != nil || !versioned.Occurrence().Time().IsAllDay() {
					t.Fatalf("ToVersionedEvent = (%v, %v), want an editable all-day event", versioned, err)
				}
				return
			}
			if !errors.Is(err, transport.ErrCalendarEventNotEditable) {
				t.Fatalf("ToVersionedEvent error = %v, want ErrCalendarEventNotEditable", err)
			}
		})
	}
}

func TestAPI_AllDayCreateAndUpdateSendMidnightUTCAndReadItBack(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	start, end := mustDate(t, 2030, time.March, 31), mustDate(t, 2030, time.April, 2)
	creation := allDayCreationFor(t, view, start, end)

	var created, patched map[string]any
	const eventJSON = `"id":"evt-1","subject":"Synthetic offsite","isAllDay":true,"changeKey":"ck-1",` +
		`"type":"singleInstance","isOrganizer":true,"attendees":[],"isOnlineMeeting":false,`
	srv, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendar/events":
			raw, _ := io.ReadAll(r.Body)
			created = decodeJSONObject(t, raw)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{` + eventJSON + `"transactionId":"` + creation.ID().UUID().String() + `",` +
				`"start":{"dateTime":"2030-03-31T00:00:00.0000000","timeZone":"UTC"},` +
				`"end":{"dateTime":"2030-04-02T00:00:00.0000000","timeZone":"UTC"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/evt-1":
			_, _ = w.Write([]byte(`{` + eventJSON +
				`"start":{"dateTime":"2030-03-31T00:00:00.0000000","timeZone":"UTC"},` +
				`"end":{"dateTime":"2030-04-02T00:00:00.0000000","timeZone":"UTC"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/events/evt-1":
			raw, _ := io.ReadAll(r.Body)
			patched = decodeJSONObject(t, raw)
			_, _ = w.Write([]byte(`{` + eventJSON +
				`"start":{"dateTime":"2030-04-01T00:00:00.0000000","timeZone":"UTC"},` +
				`"end":{"dateTime":"2030-04-03T00:00:00.0000000","timeZone":"UTC"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	_ = srv
	token := syntheticToken(t)

	occurrence, err := api.CreateCalendarEvent(context.Background(), creation, token)
	if err != nil {
		t.Fatalf("CreateCalendarEvent: %v", err)
	}
	if created["isAllDay"] != true {
		t.Fatalf("create body = %v, want isAllDay true", created)
	}
	gotStart, gotEnd, allDay := occurrence.Time().AllDay()
	if !allDay || gotStart != start || gotEnd != end {
		t.Fatalf("created event read back as (%v, %v, %v)", gotStart, gotEnd, allDay)
	}

	versioned, err := api.LoadVersionedCalendarEvent(context.Background(), occurrence, token)
	if err != nil || !versioned.Occurrence().Time().IsAllDay() {
		t.Fatalf("LoadVersionedCalendarEvent = (%v, %v), want an editable all-day event", versioned, err)
	}
	draft, err := calendar.NewAllDayEventUpdateDraft("Synthetic offsite", mustDate(t, 2030, time.April, 1), mustDate(t, 2030, time.April, 3))
	if err != nil {
		t.Fatal(err)
	}
	update, err := calendar.NewEventUpdate(versioned, draft)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := api.UpdateCalendarEvent(context.Background(), update, token)
	if err != nil {
		t.Fatalf("UpdateCalendarEvent: %v", err)
	}
	if !updated.Time().Equal(draft.Time()) {
		t.Fatal("the confirmed update does not carry the requested dates")
	}
	want := map[string]any{
		"start": map[string]any{"dateTime": "2030-04-01T00:00:00", "timeZone": "UTC"},
		"end":   map[string]any{"dateTime": "2030-04-03T00:00:00", "timeZone": "UTC"},
	}
	if !reflect.DeepEqual(patched, want) {
		t.Fatalf("patch body = %v, want %v", patched, want)
	}
}
