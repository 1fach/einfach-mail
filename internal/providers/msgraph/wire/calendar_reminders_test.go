package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

const timedEventJSON = `"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},` +
	`"end":{"dateTime":"2030-01-08T10:00:00.0000000","timeZone":"UTC"},"isAllDay":false`

func newReminder(t *testing.T, minutes int) calendar.Reminder {
	t.Helper()
	reminder, err := calendar.NewReminder(minutes)
	if err != nil {
		t.Fatal(err)
	}
	return reminder
}

// occurrenceFromJSON decodes a complete synthetic Graph event.
func occurrenceFromJSON(t *testing.T, fields string) calendar.Occurrence {
	t.Helper()
	var event wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{"id":"evt-1","subject":"Planning",`+timedEventJSON+fields+`}`), &event); err != nil {
		t.Fatal(err)
	}
	occurrence, err := event.ToOccurrence(sampleCalendarView(t))
	if err != nil {
		t.Fatalf("ToOccurrence(%s): %v", fields, err)
	}
	return occurrence
}

func TestDecodingReminderFields(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		fields string
		want   shared.Option[calendar.Reminder]
	}{
		{"reminder on", `,"isReminderOn":true,"reminderMinutesBeforeStart":15`, shared.Some(newReminder(t, 15))},
		{"reminder at the start", `,"isReminderOn":true,"reminderMinutesBeforeStart":0`, shared.Some(newReminder(t, 0))},
		{"reminder off keeps no lead time", `,"isReminderOn":false,"reminderMinutesBeforeStart":15`, shared.None[calendar.Reminder]()},
		{"reminder off without a lead time", `,"isReminderOn":false`, shared.None[calendar.Reminder]()},
		{"no reminder properties", ``, shared.None[calendar.Reminder]()},
		{"lead time alone on a new event", `,"reminderMinutesBeforeStart":15`, shared.None[calendar.Reminder]()},
	}
	for _, tc := range cases {
		if got := occurrenceFromJSON(t, tc.fields).Reminder(); got != tc.want {
			t.Errorf("%s: reminder = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestDecodingRejectsInvalidReminderFields(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string]string{
		"null flag":               `"isReminderOn":null`,
		"null lead time":          `"reminderMinutesBeforeStart":null`,
		"flag on without minutes": `"isReminderOn":true`,
		"negative lead time":      `"isReminderOn":true,"reminderMinutesBeforeStart":-1`,
		"oversized lead time":     `"isReminderOn":true,"reminderMinutesBeforeStart":2147483648`,
		"negative while off":      `"isReminderOn":false,"reminderMinutesBeforeStart":-5`,
		"sparse negative":         `"reminderMinutesBeforeStart":-5`,
	} {
		var event wire.WireCalendarEvent
		if err := json.Unmarshal([]byte(`{"id":"evt-1",`+fields+`}`), &event); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := event.ToDeltaChange(); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Errorf("%s: ToDeltaChange error = %v, want ErrInvalidRecord", name, err)
		}
	}
}

func TestSparseDeltaReminderChangesOnlyWhatItCarries(t *testing.T) {
	t.Parallel()
	withReminder := occurrenceFromJSON(t, `,"isReminderOn":true,"reminderMinutesBeforeStart":15`)
	without := occurrenceFromJSON(t, ``)
	apply := func(record string, to calendar.Occurrence) calendar.Occurrence {
		t.Helper()
		var event wire.WireCalendarEvent
		if err := json.Unmarshal([]byte(record), &event); err != nil {
			t.Fatal(err)
		}
		change, err := event.ToDeltaChange()
		if err != nil {
			t.Fatal(err)
		}
		patch, _ := change.Upsert()
		if err := patch.ApplyTo(&to); err != nil {
			t.Fatal(err)
		}
		return to
	}
	if got := apply(`{"id":"evt-1","reminderMinutesBeforeStart":60}`, withReminder).Reminder(); got != shared.Some(newReminder(t, 60)) {
		t.Errorf("lead time only on a reminder = %v, want 60", got)
	}
	if got := apply(`{"id":"evt-1","reminderMinutesBeforeStart":60}`, without).Reminder(); got.IsSome() {
		t.Errorf("lead time only turned a reminder on: %v", got)
	}
	if got := apply(`{"id":"evt-1","isReminderOn":false,"reminderMinutesBeforeStart":15}`, withReminder).Reminder(); got.IsSome() {
		t.Errorf("flag off kept a reminder: %v", got)
	}
	if got := apply(`{"id":"evt-1","subject":"Renamed"}`, withReminder).Reminder(); got != shared.Some(newReminder(t, 15)) {
		t.Errorf("an unrelated delta changed the reminder: %v", got)
	}
}

func TestDecodingOnlineMeetingFields(t *testing.T) {
	t.Parallel()
	teams := shared.Some(calendar.OnlineMeetingProviderTeamsForBusiness)
	none := shared.None[calendar.OnlineMeetingProvider]()
	cases := []struct {
		name     string
		fields   string
		online   bool
		provider shared.Option[calendar.OnlineMeetingProvider]
	}{
		{"teams meeting", `,"isOnlineMeeting":true,"onlineMeetingProvider":"teamsForBusiness"`, true, teams},
		{"unknown provider on a meeting", `,"isOnlineMeeting":true,"onlineMeetingProvider":"unknown"`, true, none},
		{"future provider on a meeting", `,"isOnlineMeeting":true,"onlineMeetingProvider":"unknownFutureValue"`, true, none},
		{"null provider on a meeting", `,"isOnlineMeeting":true,"onlineMeetingProvider":null`, true, none},
		{"meeting without a provider", `,"isOnlineMeeting":true`, true, none},
		{"unknown provider on no meeting", `,"isOnlineMeeting":false,"onlineMeetingProvider":"unknown"`, false, none},
		{"teams provider on no meeting", `,"isOnlineMeeting":false,"onlineMeetingProvider":"teamsForBusiness"`, false, none},
		{"no meeting", `,"isOnlineMeeting":false`, false, none},
		{"no meeting properties", ``, false, none},
	}
	for _, tc := range cases {
		got := occurrenceFromJSON(t, tc.fields)
		if got.IsOnlineMeeting() != tc.online || got.OnlineMeetingProvider() != tc.provider {
			t.Errorf("%s: meeting (%v, %v), want (%v, %v)", tc.name, got.IsOnlineMeeting(), got.OnlineMeetingProvider(), tc.online, tc.provider)
		}
	}
	var event wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{"id":"evt-1","isOnlineMeeting":null}`), &event); err != nil {
		t.Fatal(err)
	}
	if _, err := event.ToDeltaChange(); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Errorf("null isOnlineMeeting error = %v, want ErrInvalidRecord", err)
	}
}

func TestSeriesMasterRecordCarriesReminderAndOnlineMeeting(t *testing.T) {
	t.Parallel()
	var event wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{"id":"master-1","type":"seriesMaster","isAllDay":false,`+
		`"isReminderOn":true,"reminderMinutesBeforeStart":30,"isOnlineMeeting":true,"onlineMeetingProvider":"skypeForBusiness"}`), &event); err != nil {
		t.Fatal(err)
	}
	change, err := event.ToDeltaChange()
	if err != nil {
		t.Fatal(err)
	}
	patch, ok := change.SeriesMaster()
	if !ok {
		t.Fatal("not a series master change")
	}
	template, err := patch.NewTemplate()
	if err != nil {
		t.Fatal(err)
	}
	if template.Reminder() != shared.Some(newReminder(t, 30)) || !template.IsOnlineMeeting() ||
		template.OnlineMeetingProvider() != shared.Some(calendar.OnlineMeetingProviderSkypeForBusiness) {
		t.Errorf("template = %v %v %v", template.Reminder(), template.IsOnlineMeeting(), template.OnlineMeetingProvider())
	}
	var bad wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(`{"id":"master-1","type":"seriesMaster","isAllDay":false,"isReminderOn":true}`), &bad); err != nil {
		t.Fatal(err)
	}
	if _, err := bad.ToDeltaChange(); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Errorf("master with a reminder flag and no lead time error = %v", err)
	}
}

func creationWith(t *testing.T, reminder calendar.ReminderSetting, meeting calendar.OnlineMeetingSetting) calendar.EventCreation {
	t.Helper()
	view := sampleCalendarView(t)
	day, _ := calendar.NewDate(2030, time.January, 8)
	localStart, _ := calendar.NewLocalDateTime(day, 9, 0, 0)
	localEnd, _ := calendar.NewLocalDateTime(day, 10, 0, 0)
	zone, _ := calendar.NewTimeZoneID("UTC")
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject: "Planning", LocalStart: localStart, LocalEnd: localEnd, TimeZone: zone,
		Start: localStart.AssumeUTC(), End: localEnd.AssumeUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft.WithReminder(reminder).WithOnlineMeeting(meeting))
	if err != nil {
		t.Fatal(err)
	}
	return creation
}

func enableMeeting(t *testing.T, provider calendar.OnlineMeetingProvider) calendar.OnlineMeetingSetting {
	t.Helper()
	setting, err := calendar.EnableOnlineMeeting(provider)
	if err != nil {
		t.Fatal(err)
	}
	return setting
}

func encodedFields(t *testing.T, payload []byte, err error) map[string]any {
	t.Helper()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return decodeJSONObject(t, payload)
}

func TestEncodeCreateRequestSendsOnlyTheReminderAndMeetingTheDraftSpecifies(t *testing.T) {
	t.Parallel()
	skype := enableMeeting(t, calendar.OnlineMeetingProviderSkypeForBusiness)
	cases := []struct {
		name     string
		reminder calendar.ReminderSetting
		meeting  calendar.OnlineMeetingSetting
		want     map[string]any
	}{
		{"unspecified", calendar.ReminderSetting{}, calendar.OnlineMeetingSetting{}, map[string]any{}},
		{"reminder off", calendar.ClearReminder(), calendar.OnlineMeetingSetting{}, map[string]any{"isReminderOn": false}},
		{"reminder at the start", calendar.SetReminder(newReminder(t, 0)), calendar.OnlineMeetingSetting{},
			map[string]any{"isReminderOn": true, "reminderMinutesBeforeStart": float64(0)}},
		{"reminder on", calendar.SetReminder(newReminder(t, 15)), calendar.OnlineMeetingSetting{},
			map[string]any{"isReminderOn": true, "reminderMinutesBeforeStart": float64(15)}},
		{"meeting off", calendar.ReminderSetting{}, calendar.DisableOnlineMeeting(), map[string]any{"isOnlineMeeting": false}},
		{"meeting on", calendar.ReminderSetting{}, skype,
			map[string]any{"isOnlineMeeting": true, "onlineMeetingProvider": "skypeForBusiness"}},
		{"both", calendar.SetReminder(newReminder(t, 60)), enableMeeting(t, calendar.OnlineMeetingProviderTeamsForBusiness),
			map[string]any{"isReminderOn": true, "reminderMinutesBeforeStart": float64(60),
				"isOnlineMeeting": true, "onlineMeetingProvider": "teamsForBusiness"}},
	}
	for _, tc := range cases {
		payload, err := wire.EncodeCreateCalendarEventRequest(creationWith(t, tc.reminder, tc.meeting))
		got := encodedFields(t, payload, err)
		for _, always := range []string{"subject", "start", "end", "transactionId"} {
			delete(got, always)
		}
		if !sameJSONObject(got, tc.want) {
			t.Errorf("%s: details = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func sameJSONObject(a, b map[string]any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func updateFrom(t *testing.T, source string, draft func(calendar.EventUpdateDraft) calendar.EventUpdateDraft) (calendar.EventUpdate, error) {
	t.Helper()
	occurrence := occurrenceFromJSON(t, source)
	version, _ := calendar.NewEventVersion("ck-1")
	start, end, _ := occurrence.Time().Timed()
	base, err := calendar.NewTimedEventUpdateDraft("Planning", start, end)
	if err != nil {
		t.Fatal(err)
	}
	return calendar.NewEventUpdate(calendar.NewVersionedEvent(occurrence, version), draft(base))
}

func TestEncodeUpdateRequestSendsOnlyChangedReminderAndMeetingFields(t *testing.T) {
	t.Parallel()
	const withBoth = `,"isReminderOn":true,"reminderMinutesBeforeStart":15,"isOnlineMeeting":true,"onlineMeetingProvider":"teamsForBusiness"`
	const withNeither = `,"isReminderOn":false,"reminderMinutesBeforeStart":15,"isOnlineMeeting":false`
	teams := enableMeeting(t, calendar.OnlineMeetingProviderTeamsForBusiness)
	cases := []struct {
		name   string
		source string
		draft  func(calendar.EventUpdateDraft) calendar.EventUpdateDraft
		want   map[string]any
	}{
		{"change the reminder", withBoth, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			return d.WithReminder(calendar.SetReminder(newReminder(t, 30)))
		}, map[string]any{"isReminderOn": true, "reminderMinutesBeforeStart": float64(30)}},
		{"clear the reminder", withBoth, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			return d.WithReminder(calendar.ClearReminder())
		}, map[string]any{"isReminderOn": false}},
		{"set a reminder where it was off", withNeither, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			return d.WithReminder(calendar.SetReminder(newReminder(t, 15)))
		}, map[string]any{"isReminderOn": true, "reminderMinutesBeforeStart": float64(15)}},
		{"turn the meeting on", withNeither, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			return d.WithOnlineMeeting(teams)
		}, map[string]any{"isOnlineMeeting": true, "onlineMeetingProvider": "teamsForBusiness"}},
		{"turn the meeting off", withBoth, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			return d.WithOnlineMeeting(calendar.DisableOnlineMeeting())
		}, map[string]any{"isOnlineMeeting": false}},
		{"rename with unchanged settings", withBoth, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			renamed, _ := calendar.NewTimedEventUpdateDraft("Renamed", timeAt(9), timeAt(10))
			return renamed.WithReminder(calendar.SetReminder(newReminder(t, 15))).WithOnlineMeeting(teams)
		}, map[string]any{"subject": "Renamed"}},
		{"rename with unspecified settings", withBoth, func(calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			renamed, _ := calendar.NewTimedEventUpdateDraft("Renamed", timeAt(9), timeAt(10))
			return renamed
		}, map[string]any{"subject": "Renamed"}},
		{"rename and change the reminder", withBoth, func(calendar.EventUpdateDraft) calendar.EventUpdateDraft {
			renamed, _ := calendar.NewTimedEventUpdateDraft("Renamed", timeAt(9), timeAt(10))
			return renamed.WithReminder(calendar.SetReminder(newReminder(t, 5)))
		}, map[string]any{"subject": "Renamed", "isReminderOn": true, "reminderMinutesBeforeStart": float64(5)}},
	}
	for _, tc := range cases {
		update, err := updateFrom(t, tc.source, tc.draft)
		if err != nil {
			t.Fatalf("%s: NewEventUpdate: %v", tc.name, err)
		}
		payload, err := wire.EncodeCalendarEventUpdateRequest(update)
		if got := encodedFields(t, payload, err); !sameJSONObject(got, tc.want) {
			t.Errorf("%s: PATCH = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func timeAt(hour int) time.Time { return time.Date(2030, time.January, 8, hour, 0, 0, 0, time.UTC) }

func TestEncodeUpdateRequestRejectsAnUpdateWithNothingToSend(t *testing.T) {
	t.Parallel()
	update, err := updateFrom(t, `,"isReminderOn":true,"reminderMinutesBeforeStart":15`, func(d calendar.EventUpdateDraft) calendar.EventUpdateDraft {
		return d.WithReminder(calendar.SetReminder(newReminder(t, 30)))
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wire.EncodeCalendarEventUpdateRequest(update); err != nil {
		t.Fatalf("a reminder change must be sendable: %v", err)
	}
}

func TestAPICalendarOnlineMeetingSupport(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		body         string
		wantAllowed  bool
		wantProvider calendar.OnlineMeetingProvider
	}{
		{"teams only", `{"allowedOnlineMeetingProviders":["teamsForBusiness"],"defaultOnlineMeetingProvider":"teamsForBusiness"}`, true, calendar.OnlineMeetingProviderTeamsForBusiness},
		{"default is allowed", `{"allowedOnlineMeetingProviders":["teamsForBusiness","skypeForBusiness"],"defaultOnlineMeetingProvider":"skypeForBusiness"}`, true, calendar.OnlineMeetingProviderSkypeForBusiness},
		{"default not allowed falls back to teams", `{"allowedOnlineMeetingProviders":["skypeForBusiness","teamsForBusiness"],"defaultOnlineMeetingProvider":"skypeForConsumer"}`, true, calendar.OnlineMeetingProviderTeamsForBusiness},
		{"unknown default falls back to teams", `{"allowedOnlineMeetingProviders":["skypeForBusiness","teamsForBusiness"],"defaultOnlineMeetingProvider":"unknownFutureValue"}`, true, calendar.OnlineMeetingProviderTeamsForBusiness},
		{"no teams falls back to the first recognized", `{"allowedOnlineMeetingProviders":["unknown","skypeForConsumer","skypeForBusiness"],"defaultOnlineMeetingProvider":"teamsForBusiness"}`, true, calendar.OnlineMeetingProviderSkypeForConsumer},
		{"missing default", `{"allowedOnlineMeetingProviders":["skypeForBusiness"]}`, true, calendar.OnlineMeetingProviderSkypeForBusiness},
		{"null default", `{"allowedOnlineMeetingProviders":["skypeForBusiness"],"defaultOnlineMeetingProvider":null}`, true, calendar.OnlineMeetingProviderSkypeForBusiness},
		{"empty list", `{"allowedOnlineMeetingProviders":[],"defaultOnlineMeetingProvider":"teamsForBusiness"}`, false, 0},
		{"null list", `{"allowedOnlineMeetingProviders":null}`, false, 0},
		{"missing list", `{"defaultOnlineMeetingProvider":"teamsForBusiness"}`, false, 0},
		{"unknown only", `{"allowedOnlineMeetingProviders":["unknown"]}`, false, 0},
		{"only future values", `{"allowedOnlineMeetingProviders":["unknownFutureValue","zoom"]}`, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var path, query string
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path, query = r.URL.Path, r.URL.RawQuery
				_, _ = w.Write([]byte(tc.body))
			}))
			support, err := api.CalendarOnlineMeetingSupport(context.Background(), syntheticToken(t))
			if err != nil {
				t.Fatalf("CalendarOnlineMeetingSupport: %v", err)
			}
			provider, _ := support.DefaultProvider()
			if support.Allowed() != tc.wantAllowed || provider != tc.wantProvider {
				t.Errorf("support = (%v, %v), want (%v, %v)", support.Allowed(), provider, tc.wantAllowed, tc.wantProvider)
			}
			if path != "/v1.0/me/calendar" || query != "%24select=allowedOnlineMeetingProviders%2CdefaultOnlineMeetingProvider" && query != "$select=allowedOnlineMeetingProviders%2CdefaultOnlineMeetingProvider" {
				t.Errorf("request = %s?%s", path, query)
			}
		})
	}
	t.Run("malformed body", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"allowedOnlineMeetingProviders":"teamsForBusiness"}`))
		}))
		if _, err := api.CalendarOnlineMeetingSupport(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrInvalidResponse) {
			t.Errorf("error = %v, want ErrInvalidResponse", err)
		}
	})
	t.Run("access denied", func(t *testing.T) {
		t.Parallel()
		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		if _, err := api.CalendarOnlineMeetingSupport(context.Background(), syntheticToken(t)); !errors.Is(err, transport.ErrAccessDenied) {
			t.Errorf("error = %v, want ErrAccessDenied", err)
		}
	})
}

// patchServer serves one event for GET and answers PATCH with patchStatus and
// patchBody, recording the PATCH payload.
type patchServer struct {
	patched map[string]any
	patches int
}

func (p *patchServer) handler(source, patchBody string, patchStatus int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(source))
		case http.MethodPatch:
			p.patches++
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &p.patched)
			w.WriteHeader(patchStatus)
			_, _ = w.Write([]byte(patchBody))
		}
	})
}

const sourceEventJSON = `{"id":"evt-1","type":"singleInstance","isOrganizer":true,"attendees":[],"subject":"Planning",` +
	timedEventJSON + `,"changeKey":"ck-1","isOnlineMeeting":false,"isReminderOn":true,"reminderMinutesBeforeStart":15}`

func TestAPIUpdateCalendarEventConfirmsReminderAndMeetingChanges(t *testing.T) {
	t.Parallel()
	teams := enableMeeting(t, calendar.OnlineMeetingProviderTeamsForBusiness)
	cases := []struct {
		name          string
		response      string
		wantErr       error
		wantOnline    bool
		wantPatchKeys []string
	}{
		{"applied", `{"id":"evt-1","subject":"Planning",` + timedEventJSON +
			`,"isReminderOn":true,"reminderMinutesBeforeStart":45,"isOnlineMeeting":true,"onlineMeetingProvider":"teamsForBusiness"}`,
			nil, true, []string{"isOnlineMeeting", "isReminderOn", "onlineMeetingProvider", "reminderMinutesBeforeStart"}},
		{"meeting declined by policy", `{"id":"evt-1","subject":"Planning",` + timedEventJSON +
			`,"isReminderOn":true,"reminderMinutesBeforeStart":45,"isOnlineMeeting":false,"onlineMeetingProvider":"unknown"}`,
			nil, false, nil},
		{"reminder not applied", `{"id":"evt-1","subject":"Planning",` + timedEventJSON +
			`,"isReminderOn":true,"reminderMinutesBeforeStart":15,"isOnlineMeeting":true,"onlineMeetingProvider":"teamsForBusiness"}`,
			transport.ErrCalendarEventUpdateOutcomeUnknown, false, nil},
		{"nothing applied", `{"id":"evt-1","subject":"Planning",` + timedEventJSON +
			`,"isReminderOn":true,"reminderMinutesBeforeStart":15,"isOnlineMeeting":false}`,
			transport.ErrCalendarEventUpdateOutcomeUnknown, false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := &patchServer{}
			_, api := newWireTLSFixture(t, server.handler(sourceEventJSON, tc.response, http.StatusOK))
			versioned, err := api.LoadVersionedCalendarEvent(context.Background(), occurrenceFromJSON(t, ``), syntheticToken(t))
			if err != nil {
				t.Fatalf("LoadVersionedCalendarEvent: %v", err)
			}
			start, end, _ := versioned.Occurrence().Time().Timed()
			draft, _ := calendar.NewTimedEventUpdateDraft("Planning", start, end)
			update, err := calendar.NewEventUpdate(versioned, draft.WithReminder(calendar.SetReminder(newReminder(t, 45))).WithOnlineMeeting(teams))
			if err != nil {
				t.Fatal(err)
			}
			updated, err := api.UpdateCalendarEvent(context.Background(), update, syntheticToken(t))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("UpdateCalendarEvent error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if updated.IsOnlineMeeting() != tc.wantOnline || updated.Reminder() != shared.Some(newReminder(t, 45)) {
				t.Errorf("updated = (%v, %v)", updated.Reminder(), updated.IsOnlineMeeting())
			}
			if tc.wantPatchKeys != nil {
				var keys []string
				for key := range server.patched {
					keys = append(keys, key)
				}
				if len(keys) != len(tc.wantPatchKeys) {
					t.Errorf("PATCH keys = %v, want %v", keys, tc.wantPatchKeys)
				}
			}
		})
	}
}

func TestAPIUpdateCalendarEventRejectionNeverEchoesTheServer(t *testing.T) {
	t.Parallel()
	server := &patchServer{}
	_, api := newWireTLSFixture(t, server.handler(sourceEventJSON,
		`{"error":{"code":"ErrorOnlineMeetingNotAllowed","message":"SYNTHETIC_POLICY_TEXT tenant-1234"}}`, http.StatusBadRequest))
	versioned, err := api.LoadVersionedCalendarEvent(context.Background(), occurrenceFromJSON(t, ``), syntheticToken(t))
	if err != nil {
		t.Fatal(err)
	}
	start, end, _ := versioned.Occurrence().Time().Timed()
	draft, _ := calendar.NewTimedEventUpdateDraft("Planning", start, end)
	update, err := calendar.NewEventUpdate(versioned, draft.WithOnlineMeeting(enableMeeting(t, calendar.OnlineMeetingProviderTeamsForBusiness)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = api.UpdateCalendarEvent(context.Background(), update, syntheticToken(t))
	if !errors.Is(err, transport.ErrCalendarEventUpdateRejected) {
		t.Fatalf("error = %v, want ErrCalendarEventUpdateRejected", err)
	}
	if strings.Contains(err.Error(), "SYNTHETIC_POLICY_TEXT") || strings.Contains(err.Error(), "tenant-1234") {
		t.Errorf("error %q echoes the server's message", err)
	}
	if server.patches != 1 {
		t.Errorf("PATCH attempts = %d, want exactly 1", server.patches)
	}
}

func TestAPICreateCalendarEventKeepsAnEventTheServerCreatedWithoutTheMeeting(t *testing.T) {
	t.Parallel()
	creation := creationWith(t, calendar.SetReminder(newReminder(t, 15)), enableMeeting(t, calendar.OnlineMeetingProviderTeamsForBusiness))
	var sent map[string]any
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&sent)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"evt-new","transactionId":"` + creation.ID().UUID().String() + `","subject":"Planning",` +
			timedEventJSON + `,"isReminderOn":true,"reminderMinutesBeforeStart":15,"isOnlineMeeting":false,"onlineMeetingProvider":"unknown"}`))
	}))
	created, err := api.CreateCalendarEvent(context.Background(), creation, syntheticToken(t))
	if err != nil {
		t.Fatalf("CreateCalendarEvent: %v", err)
	}
	if sent["isOnlineMeeting"] != true || sent["onlineMeetingProvider"] != "teamsForBusiness" || sent["isReminderOn"] != true {
		t.Errorf("POST body = %v", sent)
	}
	if created.IsOnlineMeeting() || created.Reminder() != shared.Some(newReminder(t, 15)) {
		t.Errorf("created = (%v, %v)", created.Reminder(), created.IsOnlineMeeting())
	}
}
