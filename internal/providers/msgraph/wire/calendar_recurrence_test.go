package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

const berlinZone = "Europe/Berlin"

func mustRecurrence(t *testing.T, pattern calendar.RecurrencePattern, span calendar.RecurrenceRange) calendar.Recurrence {
	t.Helper()
	recurrence, err := calendar.NewRecurrence(pattern, span)
	if err != nil {
		t.Fatalf("NewRecurrence: %v", err)
	}
	return recurrence
}

func weeklyBerlinRecurrence(t *testing.T) calendar.Recurrence {
	t.Helper()
	pattern, err := calendar.NewWeeklyRecurrencePattern(1, []time.Weekday{time.Monday, time.Wednesday}, time.Sunday)
	if err != nil {
		t.Fatal(err)
	}
	span, err := calendar.NewNoEndRecurrenceRange(mustDate(t, 2030, time.January, 7), berlinZone)
	if err != nil {
		t.Fatal(err)
	}
	return mustRecurrence(t, pattern, span)
}

func recurringCreationFor(t *testing.T, view calendar.ViewReference) calendar.EventCreation {
	t.Helper()
	day := mustDate(t, 2030, time.January, 7)
	localStart, _ := calendar.NewLocalDateTime(day, 9, 0, 0)
	localEnd, _ := calendar.NewLocalDateTime(day, 10, 0, 0)
	zone, err := calendar.NewTimeZoneID(berlinZone)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    "Synthetic standup",
		LocalStart: localStart,
		LocalEnd:   localEnd,
		TimeZone:   zone,
		Start:      time.Date(2030, time.January, 7, 8, 0, 0, 0, time.UTC),
		End:        time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithRecurrence(weeklyBerlinRecurrence(t))
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	return creation
}

func allDayRecurringCreationFor(t *testing.T, view calendar.ViewReference) calendar.EventCreation {
	t.Helper()
	start := mustDate(t, 2030, time.March, 1)
	draft, err := calendar.NewAllDayEventDraft("Synthetic review", start, mustDate(t, 2030, time.March, 2))
	if err != nil {
		t.Fatal(err)
	}
	pattern, err := calendar.NewAbsoluteYearlyRecurrencePattern(1, 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	span, err := calendar.NewNumberedRecurrenceRange(start, 5, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	draft, err = draft.WithRecurrence(mustRecurrence(t, pattern, span))
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	return creation
}

func TestEncodeCreateRecurringCalendarEventRequest_TimedSendsLocalWallClockInTheSeriesZone(t *testing.T) {
	t.Parallel()
	creation := recurringCreationFor(t, sampleCalendarView(t))

	payload, err := wire.EncodeCreateRecurringCalendarEventRequest(creation)
	if err != nil {
		t.Fatalf("EncodeCreateRecurringCalendarEventRequest: %v", err)
	}
	got := decodeJSONObject(t, payload)
	want := map[string]any{
		"subject":       "Synthetic standup",
		"start":         map[string]any{"dateTime": "2030-01-07T09:00:00", "timeZone": berlinZone},
		"end":           map[string]any{"dateTime": "2030-01-07T10:00:00", "timeZone": berlinZone},
		"transactionId": creation.ID().UUID().String(),
		"recurrence": map[string]any{
			"pattern": map[string]any{
				"type":           "weekly",
				"interval":       float64(1),
				"daysOfWeek":     []any{"monday", "wednesday"},
				"firstDayOfWeek": "sunday",
			},
			"range": map[string]any{
				"type":               "noEnd",
				"startDate":          "2030-01-07",
				"recurrenceTimeZone": berlinZone,
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("payload = %v, want %v", got, want)
	}
}

func TestEncodeCreateRecurringCalendarEventRequest_AllDaySendsUTCMidnightsAndCount(t *testing.T) {
	t.Parallel()
	creation := allDayRecurringCreationFor(t, wideViewFor(t, 2030))

	payload, err := wire.EncodeCreateRecurringCalendarEventRequest(creation)
	if err != nil {
		t.Fatalf("EncodeCreateRecurringCalendarEventRequest: %v", err)
	}
	got := decodeJSONObject(t, payload)
	if got["isAllDay"] != true ||
		!reflect.DeepEqual(got["start"], map[string]any{"dateTime": "2030-03-01T00:00:00", "timeZone": "UTC"}) ||
		!reflect.DeepEqual(got["end"], map[string]any{"dateTime": "2030-03-02T00:00:00", "timeZone": "UTC"}) {
		t.Fatalf("all-day schedule = %v", got)
	}
	wantRecurrence := map[string]any{
		"pattern": map[string]any{"type": "absoluteYearly", "interval": float64(1), "month": float64(3), "dayOfMonth": float64(1)},
		"range": map[string]any{
			"type": "numbered", "startDate": "2030-03-01", "numberOfOccurrences": float64(5), "recurrenceTimeZone": "UTC",
		},
	}
	if !reflect.DeepEqual(got["recurrence"], wantRecurrence) {
		t.Fatalf("recurrence = %v, want %v", got["recurrence"], wantRecurrence)
	}
}

func TestEncodeCreateRequests_RefuseTheOtherKindOfDraft(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	if _, err := wire.EncodeCreateCalendarEventRequest(recurringCreationFor(t, view)); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("one-off encoder on a recurring draft = %v, want ErrInvalidRecord", err)
	}
	oneOff := allDayCreationFor(t, view, mustDate(t, 2030, time.January, 8), mustDate(t, 2030, time.January, 9))
	if _, err := wire.EncodeCreateRecurringCalendarEventRequest(oneOff); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("recurring encoder on a one-off draft = %v, want ErrInvalidRecord", err)
	}
}

func TestToSeriesMaster_DecodesEveryPatternType(t *testing.T) {
	t.Parallel()
	start := mustDate(t, 2030, time.January, 7)
	end := mustDate(t, 2030, time.June, 7)
	patterns := map[string]func() (calendar.RecurrencePattern, error){
		"daily": func() (calendar.RecurrencePattern, error) { return calendar.NewDailyRecurrencePattern(3) },
		"weekly": func() (calendar.RecurrencePattern, error) {
			return calendar.NewWeeklyRecurrencePattern(2, []time.Weekday{time.Tuesday, time.Saturday}, time.Monday)
		},
		"absoluteMonthly": func() (calendar.RecurrencePattern, error) { return calendar.NewAbsoluteMonthlyRecurrencePattern(2, 15) },
		"relativeMonthly": func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeMonthlyRecurrencePattern(1, calendar.WeekIndexLast, []time.Weekday{time.Friday})
		},
		"absoluteYearly": func() (calendar.RecurrencePattern, error) {
			return calendar.NewAbsoluteYearlyRecurrencePattern(1, 2, 29)
		},
		"relativeYearly": func() (calendar.RecurrencePattern, error) {
			return calendar.NewRelativeYearlyRecurrencePattern(1, 11, calendar.WeekIndexFourth, []time.Weekday{time.Thursday})
		},
	}
	for name, build := range patterns {
		pattern, err := build()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		span, _ := calendar.NewEndDateRecurrenceRange(start, end, "UTC")
		master := wireMasterJSON(name, pattern, span)
		var event wire.WireCalendarEvent
		if err := json.Unmarshal([]byte(master), &event); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := event.ToSeriesMaster(sampleCalendarView(t))
		if err != nil {
			t.Fatalf("%s ToSeriesMaster: %v", name, err)
		}
		if !got.Recurrence().Equal(mustRecurrence(t, pattern, span)) {
			t.Errorf("%s decoded recurrence differs from the encoded one", name)
		}
	}
}

// wireMasterJSON writes the series master Graph would return for pattern and
// span, with placeholders for every field the pattern and range do not use.
func wireMasterJSON(name string, pattern calendar.RecurrencePattern, span calendar.RecurrenceRange) string {
	var days []string
	for _, day := range pattern.DaysOfWeek() {
		days = append(days, `"`+strings.ToLower(day.String())+`"`)
	}
	endDate := "0001-01-01"
	if end, ok := span.EndDate(); ok {
		endDate = end.String()
	}
	occurrences := 0
	if count, ok := span.Occurrences(); ok {
		occurrences = count
	}
	index := string(pattern.Index())
	if index == "" {
		index = "first"
	}
	return `{"id":"series-` + name + `","type":"seriesMaster","subject":"Synthetic series","isAllDay":false,` +
		`"isReminderOn":false,"isOnlineMeeting":false,` +
		`"start":{"dateTime":"2030-01-07T09:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-07T10:00:00.0000000","timeZone":"UTC"},` +
		`"recurrence":{"pattern":{"type":"` + string(pattern.Type()) + `","interval":` + itoa(pattern.Interval()) +
		`,"month":` + itoa(pattern.Month()) + `,"dayOfMonth":` + itoa(pattern.DayOfMonth()) +
		`,"daysOfWeek":[` + strings.Join(days, ",") + `],"firstDayOfWeek":"` + strings.ToLower(pattern.FirstDayOfWeek().String()) + `","index":"` + index + `"},` +
		`"range":{"type":"` + string(span.Type()) + `","startDate":"` + span.StartDate().String() +
		`","endDate":"` + endDate + `","numberOfOccurrences":` + itoa(occurrences) +
		`,"recurrenceTimeZone":"` + span.TimeZone() + `"}}}`
}

func itoa(value int) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func TestToSeriesMaster_IgnoresGraphPlaceholdersAndFailsClosedOnUnknownValues(t *testing.T) {
	t.Parallel()
	const head = `{"id":"series-1","type":"seriesMaster","subject":"Synthetic series","isAllDay":false,` +
		`"isReminderOn":true,"reminderMinutesBeforeStart":15,"isOnlineMeeting":false,` +
		`"start":{"dateTime":"2030-01-07T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-07T09:00:00.0000000","timeZone":"UTC"},"recurrence":`
	const dailyPattern = `{"type":"daily","interval":2,"month":0,"dayOfMonth":0,"daysOfWeek":[],"firstDayOfWeek":"sunday","index":"first"}`
	tests := []struct {
		name       string
		recurrence string
		valid      bool
	}{
		{"daily ignoring placeholders",
			`{"pattern":` + dailyPattern + `,"range":{"type":"noEnd","startDate":"2030-01-07","endDate":"0001-01-01","numberOfOccurrences":0,"recurrenceTimeZone":"W. Europe Standard Time"}}`, true},
		{"numbered range",
			`{"pattern":` + dailyPattern + `,"range":{"type":"numbered","startDate":"2030-01-07","endDate":"0001-01-01","numberOfOccurrences":10,"recurrenceTimeZone":"UTC"}}`, true},
		{"end date range",
			`{"pattern":` + dailyPattern + `,"range":{"type":"endDate","startDate":"2030-01-07","endDate":"2030-02-07","numberOfOccurrences":0,"recurrenceTimeZone":"UTC"}}`, true},
		{"unknown pattern type",
			`{"pattern":{"type":"hourly","interval":1},"range":{"type":"noEnd","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}}`, false},
		{"unknown range type",
			`{"pattern":` + dailyPattern + `,"range":{"type":"forever","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}}`, false},
		{"interval above the cap",
			`{"pattern":{"type":"daily","interval":1000},"range":{"type":"noEnd","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}}`, false},
		{"weekly without weekdays",
			`{"pattern":{"type":"weekly","interval":1,"daysOfWeek":[],"firstDayOfWeek":"sunday"},"range":{"type":"noEnd","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}}`, false},
		{"unknown weekday",
			`{"pattern":{"type":"weekly","interval":1,"daysOfWeek":["someday"],"firstDayOfWeek":"sunday"},"range":{"type":"noEnd","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}}`, false},
		{"end date range without an end date",
			`{"pattern":` + dailyPattern + `,"range":{"type":"endDate","startDate":"2030-01-07","endDate":"","recurrenceTimeZone":"UTC"}}`, false},
		{"numbered range without a count",
			`{"pattern":` + dailyPattern + `,"range":{"type":"numbered","startDate":"2030-01-07","numberOfOccurrences":0,"recurrenceTimeZone":"UTC"}}`, false},
		{"missing zone",
			`{"pattern":` + dailyPattern + `,"range":{"type":"noEnd","startDate":"2030-01-07"}}`, false},
		{"no range", `{"pattern":` + dailyPattern + `}`, false},
		{"null recurrence", `null`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(head+test.recurrence+`}`), &event); err != nil {
				t.Fatal(err)
			}
			master, err := event.ToSeriesMaster(sampleCalendarView(t))
			if test.valid {
				if err != nil || master.Recurrence().Pattern().Interval() != 2 {
					t.Fatalf("ToSeriesMaster = (%v, %v), want a daily every-2 series", master, err)
				}
				return
			}
			if !errors.Is(err, transport.ErrInvalidRecord) {
				t.Fatalf("ToSeriesMaster error = %v, want ErrInvalidRecord", err)
			}
		})
	}
}

func TestToVersionedEvent_AcceptsSeriesOccurrencesAndExceptionsThatNameTheirMaster(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	const body = `"subject":"Synthetic standup","isAllDay":false,"isReminderOn":false,"isOnlineMeeting":false,` +
		`"changeKey":"ck-1","isOrganizer":true,"attendees":[],` +
		`"start":{"dateTime":"2030-01-09T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-09T09:00:00.0000000","timeZone":"UTC"}`
	tests := []struct {
		name string
		json string
		kind calendar.OccurrenceKind
		ok   bool
	}{
		{"instance", `{"id":"occ-1","type":"occurrence","seriesMasterId":"series-1",` + body + `}`, calendar.OccurrenceSeriesInstance, true},
		{"exception", `{"id":"occ-1","type":"exception","seriesMasterId":"series-1",` + body + `}`, calendar.OccurrenceSeriesException, true},
		{"single event", `{"id":"occ-1","type":"singleInstance",` + body + `}`, calendar.OccurrenceSingle, true},
		{"instance without a master", `{"id":"occ-1","type":"occurrence",` + body + `}`, 0, false},
		{"series master", `{"id":"occ-1","type":"seriesMaster","seriesMasterId":"series-1",` + body + `}`, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(test.json), &event); err != nil {
				t.Fatal(err)
			}
			versioned, err := event.ToVersionedEvent(view)
			if !test.ok {
				if !errors.Is(err, transport.ErrCalendarEventNotEditable) {
					t.Fatalf("ToVersionedEvent error = %v, want ErrCalendarEventNotEditable", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ToVersionedEvent: %v", err)
			}
			occurrence := versioned.Occurrence()
			if occurrence.Kind() != test.kind {
				t.Fatalf("kind = %v, want %v", occurrence.Kind(), test.kind)
			}
			if master, isSeries := occurrence.SeriesMasterID().Get(); isSeries != (test.kind != calendar.OccurrenceSingle) ||
				(isSeries && master.Value() != "series-1") {
				t.Fatalf("series master = (%v, %v)", master, isSeries)
			}
		})
	}
}

// seriesFixture is a synthetic Graph calendar with one series master and one
// occurrence that records what the client writes.
type seriesFixture struct {
	changeKey  string
	posted     map[string]any
	patched    map[string]any
	patchReply string
	deleteTag  string
	deletes    int
}

func (f *seriesFixture) master(extra string) string {
	const masterHead = `"id":"series-1","type":"seriesMaster","subject":"Synthetic standup","isAllDay":false,` +
		`"isReminderOn":false,"isOnlineMeeting":false,"isOrganizer":true,"attendees":[],"@odata.etag":"W/\"etag-1\"",` +
		`"start":{"dateTime":"2030-01-07T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-07T09:00:00.0000000","timeZone":"UTC"},` +
		`"recurrence":{"pattern":{"type":"weekly","interval":1,"month":0,"dayOfMonth":0,"daysOfWeek":["monday","wednesday"],` +
		`"firstDayOfWeek":"sunday","index":"first"},"range":{"type":"noEnd","startDate":"2030-01-07","endDate":"0001-01-01",` +
		`"numberOfOccurrences":0,"recurrenceTimeZone":"` + berlinZone + `"}}`
	return `{` + masterHead + `,"changeKey":"` + f.changeKey + `"` + extra + `}`
}

func (f *seriesFixture) handler(t *testing.T, creation calendar.EventCreation) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/calendar/events":
			raw, _ := io.ReadAll(r.Body)
			f.posted = decodeJSONObject(t, raw)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(f.master(`,"transactionId":"` + creation.ID().UUID().String() + `"`)))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/events/series-1":
			_, _ = w.Write([]byte(f.master("")))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/events/series-1":
			raw, _ := io.ReadAll(r.Body)
			f.patched = decodeJSONObject(t, raw)
			_, _ = w.Write([]byte(f.patchReply))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/events/series-1":
			f.deleteTag = r.Header.Get("If-Match")
			f.deletes++
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestAPI_RecurringSeriesCreateLoadUpdateAndDelete(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	creation := recurringCreationFor(t, view)
	fixture := &seriesFixture{changeKey: "ck-1"}
	_, api := newWireTLSFixture(t, fixture.handler(t, creation))
	tok := syntheticToken(t)
	ctx := context.Background()

	created, err := api.CreateRecurringCalendarEvent(ctx, creation, tok)
	if err != nil {
		t.Fatalf("CreateRecurringCalendarEvent: %v", err)
	}
	if created.ID().Value() != "series-1" || !created.Recurrence().Equal(weeklyBerlinRecurrence(t)) {
		t.Fatalf("created master = %+v", created)
	}
	if fixture.posted["transactionId"] != creation.ID().UUID().String() {
		t.Fatalf("posted transactionId = %v", fixture.posted["transactionId"])
	}

	versioned, err := api.LoadVersionedSeriesMaster(ctx, view, created.ID(), tok)
	if err != nil || versioned.Version().Value() != "ck-1" {
		t.Fatalf("LoadVersionedSeriesMaster = (%v, %v)", versioned, err)
	}

	t.Run("a template update sends only the changed subject", func(t *testing.T) {
		draft, err := calendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Synthetic standup renamed")
		if err != nil {
			t.Fatal(err)
		}
		update, err := calendar.NewSeriesMasterUpdate(versioned, draft)
		if err != nil {
			t.Fatal(err)
		}
		fixture.patchReply = strings.Replace(fixture.master(""), "Synthetic standup", "Synthetic standup renamed", 1)
		updated, err := api.UpdateSeriesMaster(ctx, update, tok)
		if err != nil {
			t.Fatalf("UpdateSeriesMaster: %v", err)
		}
		if updated.Subject() != "Synthetic standup renamed" {
			t.Fatalf("updated subject = %q", updated.Subject())
		}
		if want := map[string]any{"subject": "Synthetic standup renamed"}; !reflect.DeepEqual(fixture.patched, want) {
			t.Fatalf("PATCH body = %v, want only %v", fixture.patched, want)
		}
	})

	t.Run("a schedule update sends the zone wall clock and the recurrence", func(t *testing.T) {
		day := mustDate(t, 2030, time.January, 7)
		localStart, _ := calendar.NewLocalDateTime(day, 10, 0, 0)
		localEnd, _ := calendar.NewLocalDateTime(day, 11, 0, 0)
		draft, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
			Subject:    "Synthetic standup",
			LocalStart: localStart,
			LocalEnd:   localEnd,
			TimeZone:   berlinZone,
			Start:      time.Date(2030, time.January, 7, 9, 0, 0, 0, time.UTC),
			End:        time.Date(2030, time.January, 7, 10, 0, 0, 0, time.UTC),
			Recurrence: weeklyBerlinRecurrence(t),
		})
		if err != nil {
			t.Fatal(err)
		}
		update, err := calendar.NewSeriesMasterUpdate(versioned, draft)
		if err != nil {
			t.Fatal(err)
		}
		fixture.patchReply = strings.NewReplacer(
			"2030-01-07T08:00:00", "2030-01-07T09:00:00", "2030-01-07T09:00:00.0000000\",\"timeZone\":\"UTC\"},\"recurrence",
			"2030-01-07T10:00:00.0000000\",\"timeZone\":\"UTC\"},\"recurrence",
		).Replace(fixture.master(""))
		if _, err := api.UpdateSeriesMaster(ctx, update, tok); err != nil {
			t.Fatalf("UpdateSeriesMaster: %v", err)
		}
		patched := fixture.patched
		if _, hasSubject := patched["subject"]; hasSubject ||
			!reflect.DeepEqual(patched["start"], map[string]any{"dateTime": "2030-01-07T10:00:00", "timeZone": berlinZone}) ||
			!reflect.DeepEqual(patched["end"], map[string]any{"dateTime": "2030-01-07T11:00:00", "timeZone": berlinZone}) ||
			patched["isAllDay"] != false || patched["recurrence"] == nil {
			t.Fatalf("PATCH body = %v", patched)
		}
	})

	t.Run("a reply that does not carry the requested change has an unknown outcome", func(t *testing.T) {
		draft, _ := calendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Synthetic standup renamed again")
		update, _ := calendar.NewSeriesMasterUpdate(versioned, draft)
		fixture.patchReply = fixture.master("")
		if _, err := api.UpdateSeriesMaster(ctx, update, tok); !errors.Is(err, transport.ErrCalendarEventUpdateOutcomeUnknown) {
			t.Fatalf("UpdateSeriesMaster error = %v, want ErrCalendarEventUpdateOutcomeUnknown", err)
		}
	})

	t.Run("delete sends If-Match and a drifted changeKey stops before any write", func(t *testing.T) {
		if err := api.DeleteSeriesMaster(ctx, versioned, tok); err != nil {
			t.Fatalf("DeleteSeriesMaster: %v", err)
		}
		if fixture.deleteTag != `W/"etag-1"` || fixture.deletes != 1 {
			t.Fatalf("DELETE If-Match = %q after %d deletes", fixture.deleteTag, fixture.deletes)
		}
		fixture.changeKey = "ck-drifted"
		fixture.patched = nil
		draft, _ := calendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Synthetic drifted")
		update, _ := calendar.NewSeriesMasterUpdate(versioned, draft)
		if _, err := api.UpdateSeriesMaster(ctx, update, tok); !errors.Is(err, transport.ErrCalendarEventChanged) {
			t.Fatalf("drifted UpdateSeriesMaster error = %v, want ErrCalendarEventChanged", err)
		}
		if err := api.DeleteSeriesMaster(ctx, versioned, tok); !errors.Is(err, transport.ErrCalendarEventChanged) {
			t.Fatalf("drifted DeleteSeriesMaster error = %v, want ErrCalendarEventChanged", err)
		}
		if fixture.patched != nil || fixture.deletes != 1 {
			t.Fatalf("a drifted series was written: patched=%v deletes=%d", fixture.patched, fixture.deletes)
		}
	})
}

func TestAPI_CreateRecurringEventWithAnotherTransactionIsAnUnknownOutcome(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	creation := recurringCreationFor(t, view)
	other := recurringCreationFor(t, view)
	fixture := &seriesFixture{changeKey: "ck-1"}
	_, api := newWireTLSFixture(t, fixture.handler(t, other))

	if _, err := api.CreateRecurringCalendarEvent(context.Background(), creation, syntheticToken(t)); !errors.Is(err, transport.ErrCalendarEventCreationOutcomeUnknown) {
		t.Fatalf("error = %v, want ErrCalendarEventCreationOutcomeUnknown", err)
	}
}

func TestAPI_EditingOneSeriesOccurrenceConfirmsAnExceptionOfTheSameSeries(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	const fields = `"subject":"%s","isAllDay":false,"isReminderOn":false,"isOnlineMeeting":false,` +
		`"changeKey":"ck-1","isOrganizer":true,"attendees":[],"@odata.etag":"W/\"etag-1\"",` +
		`"start":{"dateTime":"2030-01-09T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-09T09:00:00.0000000","timeZone":"UTC"}`
	reply := func(typ, master string) string {
		head := `{"id":"occ-1","type":"` + typ + `",`
		if master != "" {
			head += `"seriesMasterId":"` + master + `",`
		}
		return head + strings.Replace(fields, "%s", "Synthetic renamed", 1) + `}`
	}
	tests := []struct {
		name    string
		reply   string
		wantErr error
	}{
		{"exception of the same series", reply("exception", "series-1"), nil},
		{"exception of another series", reply("exception", "series-2"), transport.ErrCalendarEventUpdateOutcomeUnknown},
		{"still an instance", reply("occurrence", "series-1"), transport.ErrCalendarEventUpdateOutcomeUnknown},
		{"a single event", reply("singleInstance", ""), transport.ErrCalendarEventUpdateOutcomeUnknown},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodGet:
					_, _ = w.Write([]byte(`{"id":"occ-1","type":"occurrence","seriesMasterId":"series-1",` +
						strings.Replace(fields, "%s", "Synthetic standup", 1) + `}`))
				case http.MethodPatch:
					_, _ = w.Write([]byte(test.reply))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			tok := syntheticToken(t)
			occurrence := seriesInstanceFor(t, view)
			versioned, err := api.LoadVersionedCalendarEvent(context.Background(), occurrence, tok)
			if err != nil {
				t.Fatalf("LoadVersionedCalendarEvent: %v", err)
			}
			if versioned.Occurrence().Kind() != calendar.OccurrenceSeriesInstance {
				t.Fatalf("loaded kind = %v, want a series instance", versioned.Occurrence().Kind())
			}
			draft, _ := calendar.NewTimedEventUpdateDraft("Synthetic renamed",
				time.Date(2030, time.January, 9, 8, 0, 0, 0, time.UTC), time.Date(2030, time.January, 9, 9, 0, 0, 0, time.UTC))
			update, err := calendar.NewEventUpdate(versioned, draft)
			if err != nil {
				t.Fatal(err)
			}
			updated, err := api.UpdateCalendarEvent(context.Background(), update, tok)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("UpdateCalendarEvent error = %v, want %v", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateCalendarEvent: %v", err)
			}
			if updated.Kind() != calendar.OccurrenceSeriesException {
				t.Fatalf("updated kind = %v, want an exception", updated.Kind())
			}
			if master, _ := updated.SeriesMasterID().Get(); master.Value() != "series-1" {
				t.Fatalf("updated series master = %v", master)
			}
		})
	}
}

func seriesInstanceFor(t *testing.T, view calendar.ViewReference) calendar.Occurrence {
	t.Helper()
	id, err := shared.NewEventID("occ-1")
	if err != nil {
		t.Fatal(err)
	}
	master, err := shared.NewEventID("series-1")
	if err != nil {
		t.Fatal(err)
	}
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Synthetic standup"))
	var timePatch calendar.OccurrenceTimePatch
	timePatch.SetStart(time.Date(2030, time.January, 9, 8, 0, 0, 0, time.UTC))
	timePatch.SetEnd(time.Date(2030, time.January, 9, 9, 0, 0, 0, time.UTC))
	timePatch.SetIsAllDay(false)
	patch.SetTime(timePatch)
	patch.SetReminder(shared.None[calendar.Reminder]())
	patch.SetOnlineMeeting(false)
	patch.SetSeriesInstance(master)
	occurrence, err := patch.NewOccurrence(view, id)
	if err != nil {
		t.Fatalf("NewOccurrence: %v", err)
	}
	return occurrence
}

func TestAPI_EventThatMovedToAnotherSeriesIsRejected(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	const fields = `"subject":"Synthetic standup","isAllDay":false,"isReminderOn":false,"isOnlineMeeting":false,` +
		`"changeKey":"ck-1","isOrganizer":true,"attendees":[],"@odata.etag":"W/\"etag-1\"",` +
		`"start":{"dateTime":"2030-01-09T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-09T09:00:00.0000000","timeZone":"UTC"}`
	master := "series-1"
	var mu sync.Mutex
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"occ-1","type":"occurrence","seriesMasterId":"` + master + `",` + fields + `}`))
	}))
	tok := syntheticToken(t)
	source := seriesInstanceFor(t, view)

	versioned, err := api.LoadVersionedCalendarEvent(context.Background(), source, tok)
	if err != nil {
		t.Fatalf("LoadVersionedCalendarEvent: %v", err)
	}
	draft, _ := calendar.NewTimedEventUpdateDraft("Synthetic renamed",
		time.Date(2030, time.January, 9, 8, 0, 0, 0, time.UTC), time.Date(2030, time.January, 9, 9, 0, 0, 0, time.UTC))
	update, err := calendar.NewEventUpdate(versioned, draft)
	if err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	master = "series-2"
	mu.Unlock()
	if _, err := api.LoadVersionedCalendarEvent(context.Background(), source, tok); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Fatalf("LoadVersionedCalendarEvent error = %v, want ErrInvalidRecord", err)
	}
	if _, err := api.UpdateCalendarEvent(context.Background(), update, tok); !errors.Is(err, transport.ErrCalendarEventChanged) {
		t.Fatalf("UpdateCalendarEvent error = %v, want ErrCalendarEventChanged", err)
	}
}

func weeklyBerlinRecurrenceFrom(t *testing.T, date calendar.Date) calendar.Recurrence {
	t.Helper()
	pattern, err := calendar.NewWeeklyRecurrencePattern(1, []time.Weekday{time.Monday, time.Wednesday}, time.Sunday)
	if err != nil {
		t.Fatal(err)
	}
	span, err := calendar.NewNoEndRecurrenceRange(date, berlinZone)
	if err != nil {
		t.Fatal(err)
	}
	return mustRecurrence(t, pattern, span)
}

// berlinSeriesReply is a Graph series master whose first occurrence starts at
// start and ends at end in zone, for the series that starts on rangeStart.
func berlinSeriesReply(transactionID, start, end, zone, rangeStart string) string {
	reply := `{"id":"series-1","type":"seriesMaster","subject":"Synthetic standup","isAllDay":false,` +
		`"isReminderOn":false,"isOnlineMeeting":false,"isOrganizer":true,"attendees":[],"changeKey":"ck-1",` +
		`"@odata.etag":"W/\"etag-1\"",` +
		`"start":{"dateTime":"` + start + `","timeZone":"` + zone + `"},` +
		`"end":{"dateTime":"` + end + `","timeZone":"` + zone + `"},` +
		`"recurrence":{"pattern":{"type":"weekly","interval":1,"month":0,"dayOfMonth":0,` +
		`"daysOfWeek":["monday","wednesday"],"firstDayOfWeek":"sunday","index":"first"},` +
		`"range":{"type":"noEnd","startDate":"` + rangeStart + `","endDate":"0001-01-01","numberOfOccurrences":0,` +
		`"recurrenceTimeZone":"` + berlinZone + `"}}`
	if transactionID != "" {
		reply += `,"transactionId":"` + transactionID + `"`
	}
	return reply + `}`
}

func berlinSeriesCreation(t *testing.T, view calendar.ViewReference, day calendar.Date, startUTC time.Time) calendar.EventCreation {
	t.Helper()
	localStart, _ := calendar.NewLocalDateTime(day, 9, 0, 0)
	localEnd, _ := calendar.NewLocalDateTime(day, 10, 0, 0)
	zone, _ := calendar.NewTimeZoneID(berlinZone)
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject: "Synthetic standup", LocalStart: localStart, LocalEnd: localEnd, TimeZone: zone,
		Start: startUTC, End: startUTC.Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if draft, err = draft.WithRecurrence(weeklyBerlinRecurrenceFrom(t, day)); err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	return creation
}

func TestToCreatedSeriesMaster_ConfirmsUTCOrTheZoneTheDraftSent(t *testing.T) {
	t.Parallel()
	view := wideViewFor(t, 2030)
	winter := berlinSeriesCreation(t, view, mustDate(t, 2030, time.January, 7), time.Date(2030, time.January, 7, 8, 0, 0, 0, time.UTC))
	summer := berlinSeriesCreation(t, view, mustDate(t, 2030, time.July, 1), time.Date(2030, time.July, 1, 7, 0, 0, 0, time.UTC))
	tests := []struct {
		name      string
		creation  calendar.EventCreation
		start     string
		end       string
		zone      string
		rangeDate string
		wantStart time.Time
		wantErr   bool
	}{
		{"winter in UTC", winter, "2030-01-07T08:00:00.0000000", "2030-01-07T09:00:00.0000000", "UTC", "2030-01-07",
			time.Date(2030, time.January, 7, 8, 0, 0, 0, time.UTC), false},
		{"winter in Europe/Berlin (CET)", winter, "2030-01-07T09:00:00.0000000", "2030-01-07T10:00:00.0000000", berlinZone, "2030-01-07",
			time.Date(2030, time.January, 7, 8, 0, 0, 0, time.UTC), false},
		{"summer in UTC", summer, "2030-07-01T07:00:00.0000000", "2030-07-01T08:00:00.0000000", "UTC", "2030-07-01",
			time.Date(2030, time.July, 1, 7, 0, 0, 0, time.UTC), false},
		{"summer in Europe/Berlin (CEST)", summer, "2030-07-01T09:00:00.0000000", "2030-07-01T10:00:00.0000000", berlinZone, "2030-07-01",
			time.Date(2030, time.July, 1, 7, 0, 0, 0, time.UTC), false},
		{"another IANA zone", winter, "2030-01-07T03:00:00.0000000", "2030-01-07T04:00:00.0000000", "America/New_York", "2030-01-07",
			time.Time{}, true},
		{"the Windows zone name of the draft's zone", winter, "2030-01-07T09:00:00.0000000", "2030-01-07T10:00:00.0000000", "W. Europe Standard Time", "2030-01-07",
			time.Date(2030, time.January, 7, 8, 0, 0, 0, time.UTC), false},
		{"the Windows zone name in summer", summer, "2030-07-01T09:00:00.0000000", "2030-07-01T10:00:00.0000000", "W. Europe Standard Time", "2030-07-01",
			time.Date(2030, time.July, 1, 7, 0, 0, 0, time.UTC), false},
		{"another Windows zone name", winter, "2030-01-07T03:00:00.0000000", "2030-01-07T04:00:00.0000000", "Eastern Standard Time", "2030-01-07",
			time.Time{}, true},
		{"a Windows zone name Graph cannot map", winter, "2030-01-07T09:00:00.0000000", "2030-01-07T10:00:00.0000000", "Customized Time Zone", "2030-01-07",
			time.Time{}, true},
		{"a zone that cannot be loaded", winter, "2030-01-07T09:00:00.0000000", "2030-01-07T10:00:00.0000000", "Mars/Olympus", "2030-01-07",
			time.Time{}, true},
		{"a wall clock inside a daylight saving gap", winter, "2030-03-31T02:30:00.0000000", "2030-03-31T03:30:00.0000000", berlinZone, "2030-03-31",
			time.Time{}, true},
		{"a wall clock inside a daylight saving gap in a Windows zone", winter, "2030-03-31T02:30:00.0000000", "2030-03-31T03:30:00.0000000", "W. Europe Standard Time", "2030-03-31",
			time.Time{}, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			reply := berlinSeriesReply(test.creation.ID().UUID().String(), test.start, test.end, test.zone, test.rangeDate)
			if err := json.Unmarshal([]byte(reply), &event); err != nil {
				t.Fatal(err)
			}
			master, err := event.ToCreatedSeriesMaster(test.creation)
			if test.wantErr {
				if !errors.Is(err, transport.ErrInvalidRecord) {
					t.Fatalf("ToCreatedSeriesMaster error = %v, want ErrInvalidRecord", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ToCreatedSeriesMaster: %v", err)
			}
			start, end, timed := master.Time().Timed()
			if !timed || !start.Equal(test.wantStart) || !end.Equal(test.wantStart.Add(time.Hour)) {
				t.Fatalf("master range = %v to %v, want %v for an hour", start, end, test.wantStart)
			}
		})
	}
}

func TestAPI_UpdateSeriesMasterConfirmsUTCOrTheZoneTheDraftSent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		day       calendar.Date
		hour      int
		start     string
		end       string
		zone      string
		rangeDate string
		wantErr   bool
	}{
		{"winter in UTC", mustDate(t, 2030, time.January, 7), 10, "2030-01-07T09:00:00.0000000", "2030-01-07T10:00:00.0000000", "UTC", "2030-01-07", false},
		{"winter in Europe/Berlin (CET)", mustDate(t, 2030, time.January, 7), 10, "2030-01-07T10:00:00.0000000", "2030-01-07T11:00:00.0000000", berlinZone, "2030-01-07", false},
		{"summer in UTC", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T07:00:00.0000000", "2030-07-01T08:00:00.0000000", "UTC", "2030-07-01", false},
		{"summer in Europe/Berlin (CEST)", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T09:00:00.0000000", "2030-07-01T10:00:00.0000000", berlinZone, "2030-07-01", false},
		{"summer wall clock one hour off", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T08:00:00.0000000", "2030-07-01T09:00:00.0000000", berlinZone, "2030-07-01", true},
		{"summer UTC instant one hour off", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T08:00:00.0000000", "2030-07-01T09:00:00.0000000", "UTC", "2030-07-01", true},
		{"another IANA zone", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T03:00:00.0000000", "2030-07-01T04:00:00.0000000", "America/New_York", "2030-07-01", true},
		{"the Windows zone name of the draft's zone", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T09:00:00.0000000", "2030-07-01T10:00:00.0000000", "W. Europe Standard Time", "2030-07-01", false},
		{"another Windows zone name", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T03:00:00.0000000", "2030-07-01T04:00:00.0000000", "Eastern Standard Time", "2030-07-01", true},
		{"a Windows zone name Graph cannot map", mustDate(t, 2030, time.July, 1), 9, "2030-07-01T09:00:00.0000000", "2030-07-01T10:00:00.0000000", "Customized Time Zone", "2030-07-01", true},
		{"a wall clock inside a daylight saving gap", mustDate(t, 2030, time.July, 1), 9, "2030-03-31T02:30:00.0000000", "2030-03-31T03:30:00.0000000", berlinZone, "2030-07-01", true},
		{"a wall clock inside a daylight saving gap in a Windows zone", mustDate(t, 2030, time.July, 1), 9, "2030-03-31T02:30:00.0000000", "2030-03-31T03:30:00.0000000", "W. Europe Standard Time", "2030-07-01", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			view := wideViewFor(t, 2030)
			fixture := &seriesFixture{changeKey: "ck-1"}
			_, api := newWireTLSFixture(t, fixture.handler(t, recurringCreationFor(t, view)))
			tok := syntheticToken(t)
			ctx := context.Background()
			versioned, err := api.LoadVersionedSeriesMaster(ctx, view, mustEventID(t, "series-1"), tok)
			if err != nil {
				t.Fatalf("LoadVersionedSeriesMaster: %v", err)
			}
			localStart, _ := calendar.NewLocalDateTime(test.day, test.hour, 0, 0)
			localEnd, _ := calendar.NewLocalDateTime(test.day, test.hour+1, 0, 0)
			offset := time.Hour
			if test.day == mustDate(t, 2030, time.July, 1) {
				offset = 2 * time.Hour
			}
			startUTC := time.Date(test.day.Year(), test.day.Month(), test.day.Day(), test.hour, 0, 0, 0, time.UTC).Add(-offset)
			draft, err := calendar.NewTimedSeriesMasterUpdateDraft(calendar.TimedSeriesMasterUpdateInput{
				Subject: "Synthetic standup", LocalStart: localStart, LocalEnd: localEnd, TimeZone: berlinZone,
				Start: startUTC, End: startUTC.Add(time.Hour), Recurrence: weeklyBerlinRecurrenceFrom(t, test.day),
			})
			if err != nil {
				t.Fatal(err)
			}
			update, err := calendar.NewSeriesMasterUpdate(versioned, draft)
			if err != nil {
				t.Fatal(err)
			}
			fixture.patchReply = berlinSeriesReply("", test.start, test.end, test.zone, test.rangeDate)
			_, err = api.UpdateSeriesMaster(ctx, update, tok)
			if test.wantErr {
				if !errors.Is(err, transport.ErrCalendarEventUpdateOutcomeUnknown) {
					t.Fatalf("UpdateSeriesMaster error = %v, want ErrCalendarEventUpdateOutcomeUnknown", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("UpdateSeriesMaster: %v", err)
			}
		})
	}
}

func mustEventID(t *testing.T, value string) shared.EventID {
	t.Helper()
	id, err := shared.NewEventID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestToSeriesMaster_IgnoresPlaceholderWeekdaysOnTypesThatDoNotUseThem(t *testing.T) {
	t.Parallel()
	const head = `{"id":"series-1","type":"seriesMaster","subject":"Synthetic series","isAllDay":false,` +
		`"isReminderOn":false,"isOnlineMeeting":false,` +
		`"start":{"dateTime":"2030-01-07T08:00:00.0000000","timeZone":"UTC"},` +
		`"end":{"dateTime":"2030-01-07T09:00:00.0000000","timeZone":"UTC"},"recurrence":`
	const span = `"range":{"type":"noEnd","startDate":"2030-01-07","recurrenceTimeZone":"UTC"}`
	tests := []struct {
		name    string
		pattern string
		wantErr bool
	}{
		{"daily with an unused weekday", `{"type":"daily","interval":1,"daysOfWeek":["someday"]}`, false},
		{"absolute monthly with an unused weekday", `{"type":"absoluteMonthly","interval":1,"dayOfMonth":7,"daysOfWeek":["someday"]}`, false},
		{"absolute yearly with an unused weekday", `{"type":"absoluteYearly","interval":1,"month":1,"dayOfMonth":7,"daysOfWeek":["someday"]}`, false},
		{"weekly with an unknown weekday", `{"type":"weekly","interval":1,"daysOfWeek":["someday"],"firstDayOfWeek":"sunday"}`, true},
		{"relative monthly with an unknown weekday", `{"type":"relativeMonthly","interval":1,"index":"first","daysOfWeek":["someday"]}`, true},
		{"relative yearly with an unknown weekday", `{"type":"relativeYearly","interval":1,"month":1,"index":"first","daysOfWeek":["someday"]}`, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(head+`{"pattern":`+test.pattern+`,`+span+`}}`), &event); err != nil {
				t.Fatal(err)
			}
			_, err := event.ToSeriesMaster(sampleCalendarView(t))
			if test.wantErr != errors.Is(err, transport.ErrInvalidRecord) || (!test.wantErr && err != nil) {
				t.Fatalf("ToSeriesMaster error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}

func TestLoadedSeriesMasterFailsClosedOnAWallClockInsideADaylightSavingGap(t *testing.T) {
	t.Parallel()
	// 2030-03-31 02:00 Europe/Berlin springs forward to 03:00, so 02:30 never
	// happens. The reply is otherwise the same valid series.
	tests := []struct {
		name    string
		start   string
		end     string
		wantErr bool
	}{
		{"a wall clock after the gap", "2030-03-31T03:30:00.0000000", "2030-03-31T04:30:00.0000000", false},
		{"a wall clock inside the gap", "2030-03-31T02:30:00.0000000", "2030-03-31T03:30:00.0000000", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var event wire.WireCalendarEvent
			if err := json.Unmarshal([]byte(berlinSeriesReply("", test.start, test.end, berlinZone, "2030-03-31")), &event); err != nil {
				t.Fatal(err)
			}
			view := wideViewFor(t, 2030)
			_, masterErr := event.ToSeriesMaster(view)
			_, versionedErr := event.ToVersionedSeriesMaster(view)
			for name, err := range map[string]error{"ToSeriesMaster": masterErr, "ToVersionedSeriesMaster": versionedErr} {
				if test.wantErr && !errors.Is(err, transport.ErrInvalidRecord) {
					t.Errorf("%s error = %v, want ErrInvalidRecord", name, err)
				}
				if !test.wantErr && err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}

// A wall clock Graph reports inside the spring-forward gap does not exist. Go
// would resolve it to an instant, so the check must refuse it even when that
// instant is the one the draft sent; the neighbouring valid wall clock confirms.
func TestToCreatedSeriesMaster_RefusesAWallClockInsideADaylightSavingGap(t *testing.T) {
	t.Parallel()
	berlin, err := time.LoadLocation(berlinZone)
	if err != nil {
		t.Skipf("time zone data unavailable: %v", err)
	}
	day := mustDate(t, 2030, time.March, 31)
	pattern, err := calendar.NewDailyRecurrencePattern(1)
	if err != nil {
		t.Fatal(err)
	}
	span, err := calendar.NewNoEndRecurrenceRange(day, berlinZone)
	if err != nil {
		t.Fatal(err)
	}
	build := func(startUTC time.Time) calendar.EventCreation {
		localStart, _ := calendar.NewLocalDateTime(day, 9, 0, 0)
		localEnd, _ := calendar.NewLocalDateTime(day, 10, 0, 0)
		zone, _ := calendar.NewTimeZoneID(berlinZone)
		draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
			Subject: "Synthetic standup", LocalStart: localStart, LocalEnd: localEnd, TimeZone: zone,
			Start: startUTC, End: startUTC.Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		if draft, err = draft.WithRecurrence(mustRecurrence(t, pattern, span)); err != nil {
			t.Fatal(err)
		}
		creation, err := calendar.NewEventCreation(wideViewFor(t, 2030), draft)
		if err != nil {
			t.Fatal(err)
		}
		return creation
	}
	gapInstant := time.Date(2030, time.March, 31, 2, 30, 0, 0, berlin).UTC()
	for _, zone := range []string{berlinZone, "W. Europe Standard Time"} {
		for name, tc := range map[string]struct {
			start, end string
			startUTC   time.Time
			wantErr    bool
		}{
			"a start inside the gap": {"2030-03-31T02:30:00.0000000", "2030-03-31T04:30:00.0000000", gapInstant, true},
			"the same hour after it": {"2030-03-31T03:30:00.0000000", "2030-03-31T04:30:00.0000000", time.Date(2030, time.March, 31, 1, 30, 0, 0, time.UTC), false},
		} {
			creation := build(tc.startUTC)
			var event wire.WireCalendarEvent
			reply := berlinSeriesReply(creation.ID().UUID().String(), tc.start, tc.end, zone, "2030-03-31")
			if err := json.Unmarshal([]byte(reply), &event); err != nil {
				t.Fatal(err)
			}
			_, err := event.ToCreatedSeriesMaster(creation)
			if tc.wantErr != errors.Is(err, transport.ErrInvalidRecord) || (!tc.wantErr && err != nil) {
				t.Errorf("%s in %q: error = %v, want invalid record = %v", name, zone, err, tc.wantErr)
			}
		}
	}
}
