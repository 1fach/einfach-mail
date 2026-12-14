package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

const meetingTimes = `"start":{"dateTime":"2030-01-08T09:00:00.0000000","timeZone":"UTC"},` +
	`"end":{"dateTime":"2030-01-08T10:00:00.0000000","timeZone":"UTC"},"isAllDay":false,`

func attendeeJSON(address, kind, response string) string {
	return fmt.Sprintf(`{"type":%q,"status":{"response":%q},"emailAddress":{"name":"Synthetic %s","address":%q}}`,
		kind, response, kind, address)
}

// meetingEvent returns a complete singleInstance record with the given extra properties.
func meetingEvent(extra string) string {
	return `{"id":"evt-1","type":"singleInstance","subject":"Synthetic review",` + meetingTimes +
		`"isOnlineMeeting":false,"changeKey":"ck-1"` + extra + `}`
}

func decodeEvent(t *testing.T, raw string) wire.WireCalendarEvent {
	t.Helper()
	var event wire.WireCalendarEvent
	if err := json.Unmarshal([]byte(raw), &event); err != nil {
		t.Fatal(err)
	}
	return event
}

func recipient(t *testing.T, address string) mail.Recipient {
	t.Helper()
	value, err := mail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func draftAttendee(t *testing.T, address string, kind calendar.AttendeeType) calendar.Attendee {
	t.Helper()
	attendee, err := calendar.NewDraftAttendee(recipient(t, address), shared.None[string](), kind)
	if err != nil {
		t.Fatal(err)
	}
	return attendee
}

func TestToOccurrence_MapsOrganizerAttendeesAndResponses(t *testing.T) {
	t.Parallel()
	raw := meetingEvent(`,"isOrganizer":false,"isCancelled":false,"responseRequested":false,` +
		`"organizer":{"emailAddress":{"name":"Synthetic Organizer","address":"organizer@example.test"}},` +
		`"responseStatus":{"response":"tentativelyAccepted","time":"2030-01-01T00:00:00Z"},` +
		`"attendees":[` + attendeeJSON("ada@example.test", "required", "accepted") + `,` +
		attendeeJSON("room@example.test", "resource", "declined") + `]`)
	event := decodeEvent(t, raw)
	occurrence, err := event.ToOccurrence(sampleCalendarView(t))
	if err != nil {
		t.Fatalf("ToOccurrence: %v", err)
	}
	if occurrence.IsOrganizer() != shared.Some(false) || !occurrence.IsMeetingInvitation() || !occurrence.CanRespond() {
		t.Errorf("organizer flags = %v, invitation %t", occurrence.IsOrganizer(), occurrence.IsMeetingInvitation())
	}
	if occurrence.MyResponse() != shared.Some(calendar.ResponseTentativelyAccepted) ||
		occurrence.ResponseRequested() != shared.Some(false) {
		t.Errorf("response = %v requested = %v", occurrence.MyResponse(), occurrence.ResponseRequested())
	}
	organizer, ok := occurrence.Organizer().Get()
	if !ok || organizer.Address().Value() != "organizer@example.test" {
		t.Errorf("organizer = %v", occurrence.Organizer())
	}
	attendees := occurrence.Attendees()
	if len(attendees) != 2 || attendees[0].Type() != calendar.AttendeeRequired ||
		attendees[0].Status() != shared.Some(calendar.ResponseAccepted) ||
		attendees[1].Type() != calendar.AttendeeResource || attendees[1].Status() != shared.Some(calendar.ResponseDeclined) {
		t.Errorf("attendees = %v", attendees)
	}
}

func TestToDeltaChange_MeetingFieldsAreSparseAndLenient(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	base, err := decodeEvent(t, meetingEvent(`,"isOrganizer":true,"isCancelled":false,"attendees":[`+
		attendeeJSON("ada@example.test", "required", "none")+`]`)).ToOccurrence(view)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(t *testing.T, sparse string) (calendar.Occurrence, error) {
		t.Helper()
		change, err := decodeEvent(t, sparse).ToDeltaChange()
		if err != nil {
			return calendar.Occurrence{}, err
		}
		patch, ok := change.Upsert()
		if !ok {
			t.Fatal("not an upsert")
		}
		updated := base
		return updated, patch.ApplyTo(&updated)
	}
	t.Run("an omitted attendee list keeps the cached one", func(t *testing.T) {
		t.Parallel()
		updated, err := apply(t, `{"id":"evt-1","type":"singleInstance","subject":"Renamed"}`)
		if err != nil || len(updated.Attendees()) != 1 || updated.IsOrganizer() != shared.Some(true) {
			t.Fatalf("attendees = %v, err = %v", updated.Attendees(), err)
		}
	})
	t.Run("an empty list clears the attendees", func(t *testing.T) {
		t.Parallel()
		updated, err := apply(t, `{"id":"evt-1","type":"singleInstance","attendees":[]}`)
		if err != nil || len(updated.Attendees()) != 0 {
			t.Fatalf("attendees = %v, err = %v", updated.Attendees(), err)
		}
	})
	t.Run("a malformed or repeated entry is skipped and an unknown status reads as none", func(t *testing.T) {
		t.Parallel()
		updated, err := apply(t, `{"id":"evt-1","type":"singleInstance","attendees":[`+
			`{},{"type":"required","emailAddress":{"address":"not an address"}},`+
			`{"type":"mystery","emailAddress":{"address":"x@example.test"}},`+
			attendeeJSON("Bob@Example.test", "optional", "futureStatus")+`,`+
			attendeeJSON("bob@example.test", "required", "accepted")+`]}`)
		attendees := updated.Attendees()
		if err != nil || len(attendees) != 1 || attendees[0].Type() != calendar.AttendeeOptional ||
			attendees[0].Status().IsSome() {
			t.Fatalf("attendees = %v, err = %v", attendees, err)
		}
	})
	t.Run("the list is capped at the domain limit", func(t *testing.T) {
		t.Parallel()
		entries := make([]string, 0, calendar.MaxEventAttendees+20)
		for i := range calendar.MaxEventAttendees + 20 {
			entries = append(entries, attendeeJSON(fmt.Sprintf("user%d@example.test", i), "required", "none"))
		}
		updated, err := apply(t, `{"id":"evt-1","type":"singleInstance","attendees":[`+strings.Join(entries, ",")+`]}`)
		if err != nil || len(updated.Attendees()) != calendar.MaxEventAttendees {
			t.Fatalf("attendees = %d, err = %v", len(updated.Attendees()), err)
		}
	})
	t.Run("an unknown cancellation state is invalid", func(t *testing.T) {
		t.Parallel()
		if _, err := apply(t, `{"id":"evt-1","type":"singleInstance","isCancelled":null}`); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("err = %v, want ErrInvalidRecord", err)
		}
		change, err := decodeEvent(t, `{"id":"evt-1","type":"singleInstance","isCancelled":null}`).ToDeltaChange()
		if !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("ToDeltaChange = (%v, %v), want ErrInvalidRecord", change, err)
		}
	})
	t.Run("a cancelled event is flagged", func(t *testing.T) {
		t.Parallel()
		updated, err := apply(t, `{"id":"evt-1","type":"singleInstance","isCancelled":true}`)
		if err != nil || !updated.IsCancelled() {
			t.Fatalf("cancelled = %t, err = %v", updated.IsCancelled(), err)
		}
	})
}

func TestToVersionedEvent_MeetingShapeFailsClosed(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	valid := attendeeJSON("ada@example.test", "required", "none")
	tooMany := make([]string, calendar.MaxEventAttendees+1)
	for i := range tooMany {
		tooMany[i] = attendeeJSON(fmt.Sprintf("user%d@example.test", i), "required", "none")
	}
	exactly := tooMany[:calendar.MaxEventAttendees]
	tests := []struct {
		name     string
		extra    string
		editable bool
		kept     int
	}{
		{"organizer with attendees", `,"isOrganizer":true,"attendees":[` + valid + `]`, true, 1},
		{"organizer with resources and optional attendees", `,"isOrganizer":true,"attendees":[` + valid + `,` +
			attendeeJSON("room@example.test", "resource", "accepted") + `,` + attendeeJSON("opt@example.test", "optional", "none") + `]`, true, 3},
		{"organizer with no attendees", `,"isOrganizer":true,"attendees":[]`, true, 0},
		{"organizer at the attendee limit", `,"isOrganizer":true,"attendees":[` + strings.Join(exactly, ",") + `]`, true, calendar.MaxEventAttendees},
		{"organizer over the attendee limit", `,"isOrganizer":true,"attendees":[` + strings.Join(tooMany, ",") + `]`, false, 0},
		{"an invitation", `,"isOrganizer":false,"attendees":[` + valid + `]`, false, 0},
		{"unknown organizer", `,"attendees":[` + valid + `]`, false, 0},
		{"cancelled", `,"isOrganizer":true,"isCancelled":true,"attendees":[` + valid + `]`, false, 0},
		{"hidden attendees", `,"isOrganizer":true,"hideAttendees":true,"attendees":[]`, false, 0},
		{"attendees not returned", `,"isOrganizer":true`, false, 0},
		{"attendees null", `,"isOrganizer":true,"attendees":null`, false, 0},
		{"empty attendee entry", `,"isOrganizer":true,"attendees":[{}]`, false, 0},
		{"unknown attendee type", `,"isOrganizer":true,"attendees":[` + attendeeJSON("ada@example.test", "mystery", "none") + `]`, false, 0},
		{"invalid attendee address", `,"isOrganizer":true,"attendees":[` + attendeeJSON("not an address", "required", "none") + `]`, false, 0},
		{"repeated attendee address", `,"isOrganizer":true,"attendees":[` + valid + `,` + attendeeJSON("ADA@example.test", "optional", "none") + `]`, false, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			versioned, err := decodeEvent(t, meetingEvent(test.extra)).ToVersionedEvent(view)
			if !test.editable {
				if !errors.Is(err, transport.ErrCalendarEventNotEditable) {
					t.Fatalf("ToVersionedEvent error = %v, want ErrCalendarEventNotEditable", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ToVersionedEvent: %v", err)
			}
			if got := len(versioned.Occurrence().Attendees()); got != test.kept {
				t.Errorf("attendees = %d, want %d preserved", got, test.kept)
			}
		})
	}
}

func TestEncodeCalendarEvent_AttendeesAreSentOnlyWhenTheyChange(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	source := decodeEvent(t, meetingEvent(`,"isOrganizer":true,"attendees":[`+
		attendeeJSON("ada@example.test", "required", "accepted")+`,`+
		attendeeJSON("room@example.test", "resource", "accepted")+`]`))
	versioned, err := source.ToVersionedEvent(view)
	if err != nil {
		t.Fatal(err)
	}
	start, end, _ := versioned.Occurrence().Time().Timed()
	update := func(t *testing.T, attendees []calendar.Attendee, subject string) calendar.EventUpdate {
		t.Helper()
		draft, err := calendar.NewTimedEventUpdateDraft(subject, start, end)
		if err != nil {
			t.Fatal(err)
		}
		if attendees != nil {
			if draft, err = draft.WithAttendees(attendees); err != nil {
				t.Fatal(err)
			}
		}
		result, err := calendar.NewEventUpdate(versioned, draft)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	encode := func(t *testing.T, update calendar.EventUpdate) map[string]any {
		t.Helper()
		payload, err := wire.EncodeCalendarEventUpdateRequest(update)
		if err != nil {
			t.Fatalf("EncodeCalendarEventUpdateRequest: %v", err)
		}
		return decodeJSONObject(t, payload)
	}
	same := versioned.Occurrence().Attendees()

	t.Run("an unspecified list is not sent", func(t *testing.T) {
		t.Parallel()
		if body, want := encode(t, update(t, nil, "Renamed")), map[string]any{"subject": "Renamed"}; !reflect.DeepEqual(body, want) {
			t.Fatalf("body = %v, want %v", body, want)
		}
	})
	t.Run("an unchanged list is not sent", func(t *testing.T) {
		t.Parallel()
		if body, want := encode(t, update(t, same, "Renamed")), map[string]any{"subject": "Renamed"}; !reflect.DeepEqual(body, want) {
			t.Fatalf("body = %v, want %v", body, want)
		}
	})
	t.Run("a changed list is sent whole, with the preserved resource", func(t *testing.T) {
		t.Parallel()
		next := append(append([]calendar.Attendee{}, same...), draftAttendee(t, "grace@example.test", calendar.AttendeeOptional))
		body := encode(t, update(t, next, "Synthetic review"))
		want := map[string]any{"attendees": []any{
			map[string]any{"emailAddress": map[string]any{"address": "ada@example.test", "name": "Synthetic required"}, "type": "required"},
			map[string]any{"emailAddress": map[string]any{"address": "room@example.test", "name": "Synthetic resource"}, "type": "resource"},
			map[string]any{"emailAddress": map[string]any{"address": "grace@example.test"}, "type": "optional"},
		}}
		if !reflect.DeepEqual(body, want) {
			t.Fatalf("body = %v, want %v", body, want)
		}
	})
	t.Run("clearing the list sends an empty array, never null", func(t *testing.T) {
		t.Parallel()
		payload, err := wire.EncodeCalendarEventUpdateRequest(update(t, []calendar.Attendee{}, "Synthetic review"))
		if err != nil {
			t.Fatal(err)
		}
		if string(payload) != `{"attendees":[]}` {
			t.Fatalf("payload = %s", payload)
		}
	})
}

func TestEncodeCreateCalendarEventRequest_AttendeesAreOmittedWhenEmpty(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	plain := allDayCreationFor(t, view, mustDate(t, 2030, 1, 8), mustDate(t, 2030, 1, 9))
	payload, err := wire.EncodeCreateCalendarEventRequest(plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := decodeJSONObject(t, payload)["attendees"]; present {
		t.Fatalf("a creation without attendees sent them: %s", payload)
	}
	draft, err := plain.Draft().WithAttendees([]calendar.Attendee{
		draftAttendee(t, "ada@example.test", calendar.AttendeeRequired),
		draftAttendee(t, "grace@example.test", calendar.AttendeeOptional),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	payload, err = wire.EncodeCreateCalendarEventRequest(creation)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"emailAddress": map[string]any{"address": "ada@example.test"}, "type": "required"},
		map[string]any{"emailAddress": map[string]any{"address": "grace@example.test"}, "type": "optional"},
	}
	if got := decodeJSONObject(t, payload)["attendees"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("attendees = %v, want %v", got, want)
	}
}

func invitationEvent(extra string) string {
	return `{"id":"evt-1","type":"singleInstance","subject":"Synthetic review",` + meetingTimes +
		`"isOnlineMeeting":false,"isReminderOn":false,"changeKey":"ck-1","isOrganizer":false,` +
		`"organizer":{"emailAddress":{"name":"Synthetic Organizer","address":"organizer@example.test"}},` +
		`"responseStatus":{"response":"notResponded"},"attendees":[]` + extra + `}`
}

func TestToVersionedInvitation(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	id, _ := shared.NewEventID("evt-1")
	t.Run("an invitation carries its organizer, response and version", func(t *testing.T) {
		t.Parallel()
		invitation, err := decodeEvent(t, invitationEvent(`,"responseRequested":false`)).ToVersionedInvitation(view, id, false)
		if err != nil {
			t.Fatalf("ToVersionedInvitation: %v", err)
		}
		organizer, _ := invitation.Organizer().Get()
		if invitation.Version().Value() != "ck-1" || invitation.EventID() != id || invitation.IsSeriesMaster() ||
			organizer.Address().Value() != "organizer@example.test" ||
			invitation.MyResponse() != shared.Some(calendar.ResponseNotResponded) || invitation.ResponseRequested() {
			t.Fatalf("invitation fields differ: %+v", invitation.Version())
		}
	})
	t.Run("a response is requested unless the organizer says otherwise", func(t *testing.T) {
		t.Parallel()
		invitation, err := decodeEvent(t, invitationEvent("")).ToVersionedInvitation(view, id, false)
		if err != nil || !invitation.ResponseRequested() {
			t.Fatalf("ResponseRequested = %t, err = %v", invitation.ResponseRequested(), err)
		}
	})
	notRespondable := map[string]string{
		"organized by the user": strings.Replace(invitationEvent(""), `"isOrganizer":false`, `"isOrganizer":true`, 1),
		"organizer unknown":     strings.Replace(invitationEvent(""), `"isOrganizer":false,`, ``, 1),
		"cancelled":             invitationEvent(`,"isCancelled":true`),
		"a series master":       strings.Replace(invitationEvent(""), `"singleInstance"`, `"seriesMaster"`, 1),
		"no changeKey":          strings.Replace(invitationEvent(""), `"changeKey":"ck-1",`, ``, 1),
		"an unknown event type": strings.Replace(invitationEvent(""), `"singleInstance"`, `"mystery"`, 1),
	}
	for name, raw := range notRespondable {
		t.Run(name+" is not respondable", func(t *testing.T) {
			t.Parallel()
			if _, err := decodeEvent(t, raw).ToVersionedInvitation(view, id, false); !errors.Is(err, transport.ErrCalendarEventNotRespondable) {
				t.Fatalf("err = %v, want ErrCalendarEventNotRespondable", err)
			}
		})
	}
	t.Run("a single event is not a series master load", func(t *testing.T) {
		t.Parallel()
		if _, err := decodeEvent(t, invitationEvent("")).ToVersionedInvitation(view, id, true); !errors.Is(err, transport.ErrCalendarEventNotRespondable) {
			t.Fatalf("err = %v, want ErrCalendarEventNotRespondable", err)
		}
	})
	t.Run("another event id is an invalid record", func(t *testing.T) {
		t.Parallel()
		other, _ := shared.NewEventID("evt-2")
		if _, err := decodeEvent(t, invitationEvent("")).ToVersionedInvitation(view, other, false); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("err = %v, want ErrInvalidRecord", err)
		}
	})
	t.Run("an unknown cancellation state is an invalid record", func(t *testing.T) {
		t.Parallel()
		if _, err := decodeEvent(t, invitationEvent(`,"isCancelled":null`)).ToVersionedInvitation(view, id, false); !errors.Is(err, transport.ErrInvalidRecord) {
			t.Fatalf("err = %v, want ErrInvalidRecord", err)
		}
	})
	t.Run("an occurrence and an exception are respondable events", func(t *testing.T) {
		t.Parallel()
		for _, kind := range []string{"occurrence", "exception"} {
			raw := strings.Replace(invitationEvent(`,"seriesMasterId":"series-1"`), `"singleInstance"`, `"`+kind+`"`, 1)
			if _, err := decodeEvent(t, raw).ToVersionedInvitation(view, id, false); err != nil {
				t.Errorf("%s: %v", kind, err)
			}
		}
	})
}

func TestEncodeMeetingResponseRequest(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	id, _ := shared.NewEventID("evt-1")
	invitation, err := decodeEvent(t, invitationEvent("")).ToVersionedInvitation(view, id, false)
	if err != nil {
		t.Fatal(err)
	}
	comment, err := calendar.ParseResponseComment("Synthetic note")
	if err != nil {
		t.Fatal(err)
	}
	build := func(send bool, comment calendar.ResponseComment) calendar.MeetingResponseRequest {
		request, err := calendar.NewMeetingResponseRequest(invitation, calendar.MeetingResponseAccept, send, comment)
		if err != nil {
			t.Fatal(err)
		}
		return request
	}
	for _, test := range []struct {
		name    string
		request calendar.MeetingResponseRequest
		want    string
	}{
		{"send with a comment", build(true, comment), `{"sendResponse":true,"comment":"Synthetic note"}`},
		{"send without a comment omits it", build(true, calendar.ResponseComment{}), `{"sendResponse":true}`},
		{"not sending writes false explicitly", build(false, calendar.ResponseComment{}), `{"sendResponse":false}`},
	} {
		got, err := wire.EncodeMeetingResponseRequest(test.request)
		if err != nil || string(got) != test.want {
			t.Errorf("%s: payload = %s, err = %v, want %s", test.name, got, err, test.want)
		}
	}
	if _, err := wire.EncodeMeetingResponseRequest(calendar.MeetingResponseRequest{}); !errors.Is(err, transport.ErrInvalidRecord) {
		t.Errorf("an empty request err = %v, want ErrInvalidRecord", err)
	}
}

type responseServer struct {
	event  string
	status int
	gets   atomic.Int32
	posts  atomic.Int32
	path   string
	body   string
	prefer string
}

func (s *responseServer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.gets.Add(1)
			_, _ = w.Write([]byte(s.event))
		case http.MethodPost:
			s.posts.Add(1)
			raw, _ := io.ReadAll(r.Body)
			s.path, s.body, s.prefer = r.URL.Path, string(raw), r.Header.Get("Prefer")
			w.WriteHeader(s.status)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

func TestAPI_RespondToInvitation(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	id, _ := shared.NewEventID("evt-1")
	build := func(t *testing.T, event string) calendar.MeetingResponseRequest {
		t.Helper()
		invitation, err := decodeEvent(t, event).ToVersionedInvitation(view, id, false)
		if err != nil {
			t.Fatal(err)
		}
		request, err := calendar.NewMeetingResponseRequest(
			invitation, calendar.MeetingResponseTentativelyAccept, false, calendar.ResponseComment{})
		if err != nil {
			t.Fatal(err)
		}
		return request
	}
	respond := func(t *testing.T, server *responseServer, request calendar.MeetingResponseRequest) error {
		t.Helper()
		_, api := newWireTLSFixture(t, server.handler())
		return api.RespondToInvitation(context.Background(), request, syntheticToken(t))
	}

	t.Run("a current invitation is answered once", func(t *testing.T) {
		t.Parallel()
		server := &responseServer{event: invitationEvent(""), status: http.StatusAccepted}
		if err := respond(t, server, build(t, invitationEvent(""))); err != nil {
			t.Fatalf("RespondToInvitation: %v", err)
		}
		if server.gets.Load() != 1 || server.posts.Load() != 1 ||
			server.path != "/v1.0/me/events/evt-1/tentativelyAccept" ||
			server.body != `{"sendResponse":false}` || server.prefer != `IdType="ImmutableId"` {
			t.Fatalf("gets=%d posts=%d path=%s body=%s prefer=%s",
				server.gets.Load(), server.posts.Load(), server.path, server.body, server.prefer)
		}
	})
	t.Run("a changed changeKey sends nothing", func(t *testing.T) {
		t.Parallel()
		server := &responseServer{event: strings.Replace(invitationEvent(""), `"ck-1"`, `"ck-2"`, 1), status: http.StatusAccepted}
		if err := respond(t, server, build(t, invitationEvent(""))); !errors.Is(err, transport.ErrCalendarEventChanged) {
			t.Fatalf("err = %v, want ErrCalendarEventChanged", err)
		}
		if server.posts.Load() != 0 {
			t.Fatal("a response was sent for a changed invitation")
		}
	})
	t.Run("an invitation cancelled meanwhile sends nothing", func(t *testing.T) {
		t.Parallel()
		server := &responseServer{event: invitationEvent(`,"isCancelled":true`), status: http.StatusAccepted}
		if err := respond(t, server, build(t, invitationEvent(""))); !errors.Is(err, transport.ErrCalendarEventNotRespondable) {
			t.Fatalf("err = %v, want ErrCalendarEventNotRespondable", err)
		}
		if server.posts.Load() != 0 {
			t.Fatal("a response was sent for a cancelled invitation")
		}
	})
	t.Run("an uncertain answer is not retried", func(t *testing.T) {
		t.Parallel()
		server := &responseServer{event: invitationEvent(""), status: http.StatusServiceUnavailable}
		if err := respond(t, server, build(t, invitationEvent(""))); !errors.Is(err, transport.ErrCalendarEventResponseOutcomeUnknown) {
			t.Fatalf("err = %v, want an unknown outcome", err)
		}
		if server.posts.Load() != 1 {
			t.Fatalf("posts = %d, want exactly 1", server.posts.Load())
		}
	})
}

func TestSeriesMaster_MeetingShapeEncodeAndInvitation(t *testing.T) {
	t.Parallel()
	view := sampleCalendarView(t)
	fixture := &seriesFixture{changeKey: "ck-1"}
	ada := attendeeJSON("ada@example.test", "required", "none")
	withAttendees := func(extra string) wire.WireCalendarEvent {
		return decodeEvent(t, strings.Replace(fixture.master(extra), `"attendees":[]`, `"attendees":[`+ada+`]`, 1))
	}

	t.Run("an organized master with attendees is editable and keeps them", func(t *testing.T) {
		t.Parallel()
		versioned, err := withAttendees("").ToVersionedSeriesMaster(view)
		if err != nil || len(versioned.Master().Attendees()) != 1 {
			t.Fatalf("ToVersionedSeriesMaster = (%d attendees, %v)", len(versioned.Master().Attendees()), err)
		}
	})
	for name, extra := range map[string]string{
		"cancelled":        `,"isCancelled":true`,
		"hidden attendees": `,"hideAttendees":true`,
		"not organized":    `,"isOrganizer":false`,
	} {
		t.Run(name+" master is not editable", func(t *testing.T) {
			t.Parallel()
			if _, err := withAttendees(extra).ToVersionedSeriesMaster(view); !errors.Is(err, transport.ErrCalendarEventNotEditable) {
				t.Fatalf("err = %v, want ErrCalendarEventNotEditable", err)
			}
		})
	}
	t.Run("a malformed attendee makes a master not editable", func(t *testing.T) {
		t.Parallel()
		event := decodeEvent(t, strings.Replace(fixture.master(""), `"attendees":[]`, `"attendees":[{}]`, 1))
		if _, err := event.ToVersionedSeriesMaster(view); !errors.Is(err, transport.ErrCalendarEventNotEditable) {
			t.Fatalf("err = %v, want ErrCalendarEventNotEditable", err)
		}
	})

	versioned, err := withAttendees("").ToVersionedSeriesMaster(view)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("a template update sends attendees only when they change", func(t *testing.T) {
		t.Parallel()
		unchanged, err := calendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Renamed")
		if err != nil {
			t.Fatal(err)
		}
		if unchanged, err = unchanged.WithAttendees(versioned.Master().Attendees()); err != nil {
			t.Fatal(err)
		}
		update, err := calendar.NewSeriesMasterUpdate(versioned, unchanged)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := wire.EncodeSeriesMasterUpdateRequest(update)
		if err != nil || string(payload) != `{"subject":"Renamed"}` {
			t.Fatalf("unchanged: payload = %s, err = %v", payload, err)
		}

		cleared, err := calendar.NewSeriesMasterTemplateUpdateDraft(versioned.Master(), "Synthetic standup")
		if err != nil {
			t.Fatal(err)
		}
		if cleared, err = cleared.WithAttendees([]calendar.Attendee{}); err != nil {
			t.Fatal(err)
		}
		update, err = calendar.NewSeriesMasterUpdate(versioned, cleared)
		if err != nil {
			t.Fatal(err)
		}
		if payload, err = wire.EncodeSeriesMasterUpdateRequest(update); err != nil || string(payload) != `{"attendees":[]}` {
			t.Fatalf("cleared: payload = %s, err = %v", payload, err)
		}
	})
	t.Run("a recurring creation sends its attendees", func(t *testing.T) {
		t.Parallel()
		creation := recurringCreationFor(t, view)
		draft, err := creation.Draft().WithAttendees([]calendar.Attendee{draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)})
		if err != nil {
			t.Fatal(err)
		}
		creation, err = calendar.NewEventCreation(view, draft)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := wire.EncodeCreateRecurringCalendarEventRequest(creation)
		if err != nil {
			t.Fatal(err)
		}
		want := []any{map[string]any{"emailAddress": map[string]any{"address": "ada@example.test"}, "type": "required"}}
		if got := decodeJSONObject(t, payload)["attendees"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("attendees = %v, want %v", got, want)
		}
	})
	t.Run("a delta series master carries its attendees into the template", func(t *testing.T) {
		t.Parallel()
		change, err := withAttendees(`,"isCancelled":false,"responseStatus":{"response":"organizer"}`).ToDeltaChange()
		if err != nil {
			t.Fatal(err)
		}
		if _, isMaster := change.SeriesMaster(); !isMaster {
			t.Fatal("not a series master change")
		}
	})
	t.Run("an invitation series master loads with its version", func(t *testing.T) {
		t.Parallel()
		raw := strings.NewReplacer(`"isOrganizer":true`, `"isOrganizer":false`).Replace(fixture.master(
			`,"organizer":{"emailAddress":{"address":"organizer@example.test"}},"responseStatus":{"response":"accepted"}`))
		id, _ := shared.NewEventID("series-1")
		invitation, err := decodeEvent(t, raw).ToVersionedInvitation(view, id, true)
		if err != nil || !invitation.IsSeriesMaster() || invitation.Version().Value() != "ck-1" ||
			invitation.MyResponse() != shared.Some(calendar.ResponseAccepted) {
			t.Fatalf("ToVersionedInvitation = (%+v, %v)", invitation.MyResponse(), err)
		}
	})
}
