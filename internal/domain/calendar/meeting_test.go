package calendar_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func recipient(t *testing.T, address string) mail.Recipient {
	t.Helper()
	parsed, err := mail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func draftAttendee(t *testing.T, address string, kind calendar.AttendeeType) calendar.Attendee {
	t.Helper()
	attendee, err := calendar.NewDraftAttendee(recipient(t, address), shared.None[string](), kind)
	if err != nil {
		t.Fatal(err)
	}
	return attendee
}

func TestWireValuesParseIgnoringCaseWithoutTrimming(t *testing.T) {
	t.Parallel()
	for kind := calendar.AttendeeRequired; kind <= calendar.AttendeeResource; kind++ {
		parsed, ok := calendar.ParseAttendeeType(strings.ToUpper(kind.WireValue()))
		if !ok || parsed != kind || !kind.Valid() {
			t.Errorf("attendee type %v did not round trip", kind)
		}
	}
	for status := calendar.ResponseNone; status <= calendar.ResponseNotResponded; status++ {
		parsed, ok := calendar.ParseResponseStatus(strings.ToUpper(status.WireValue()))
		if !ok || parsed != status || !status.Valid() {
			t.Errorf("response status %v did not round trip", status)
		}
	}
	for _, value := range []string{"", " required", "required ", "chair"} {
		if _, ok := calendar.ParseAttendeeType(value); ok {
			t.Errorf("ParseAttendeeType(%q) accepted", value)
		}
	}
	for _, value := range []string{"", " accepted", "accepted\n", "maybe"} {
		if _, ok := calendar.ParseResponseStatus(value); ok {
			t.Errorf("ParseResponseStatus(%q) accepted", value)
		}
	}
	if calendar.AttendeeType(0).Valid() || calendar.AttendeeType(4).Valid() || calendar.AttendeeType(0).WireValue() != "" {
		t.Error("an out-of-range attendee type is valid")
	}
	if calendar.ResponseStatus(0).Valid() || calendar.ResponseStatus(7).Valid() || calendar.ResponseStatus(0).WireValue() != "" {
		t.Error("an out-of-range response status is valid")
	}
}

func TestMeetingResponseActionsMapToGraphPathsAndResults(t *testing.T) {
	t.Parallel()
	cases := map[calendar.MeetingResponseAction][2]string{
		calendar.MeetingResponseAccept:            {"accept", "accepted"},
		calendar.MeetingResponseTentativelyAccept: {"tentativelyAccept", "tentativelyAccepted"},
		calendar.MeetingResponseDecline:           {"decline", "declined"},
	}
	for action, want := range cases {
		if !action.Valid() || action.ActionPath() != want[0] || action.ResultStatus().WireValue() != want[1] {
			t.Errorf("action %d = %q/%q", action, action.ActionPath(), action.ResultStatus().WireValue())
		}
	}
	invalid := calendar.MeetingResponseAction(0)
	if invalid.Valid() || invalid.ActionPath() != "" || invalid.ResultStatus().Valid() {
		t.Error("an unknown action is valid")
	}
}

func TestParticipantNamesAreSanitized(t *testing.T) {
	t.Parallel()
	address := recipient(t, "ada@example.test")
	cases := map[string]string{
		"  Ada \t Lovelace\n":         "Ada Lovelace",
		"Ada\u202eevol\u2069":         "Adaevol",
		"Ada\x00\x07":                 "Ada",
		"Ada\xffLovelace":             "AdaLovelace",
		strings.Repeat("a", 300):      strings.Repeat("a", calendar.MaxParticipantNameRunes),
		strings.Repeat("é", 300):      strings.Repeat("é", calendar.MaxParticipantNameRunes),
		"Ada\u2028Lovelace\u200fKing": "Ada LovelaceKing",
	}
	for raw, want := range cases {
		got, _ := calendar.NewParticipant(address, shared.Some(raw)).Name().Get()
		if got != want {
			t.Errorf("name %.20q = %.20q, want %.20q", raw, got, want)
		}
	}
	for _, raw := range []string{"", " \t ", "\u202e"} {
		if calendar.NewParticipant(address, shared.Some(raw)).Name().IsSome() {
			t.Errorf("name %q should be absent", raw)
		}
	}
	participant := calendar.NewParticipant(address, shared.Some("Ada Lovelace"))
	redacttest.AssertHides(t, participant, "Ada", "ada@example.test")
	if got := fmt.Sprintf("%#v", participant); strings.Contains(got, "Ada") {
		t.Errorf("GoString leaked: %s", got)
	}
	if calendar.NewParticipant(mail.Recipient{}, shared.None[string]()).IsZero() == false || participant.IsZero() {
		t.Error("IsZero is wrong")
	}
}

func TestNewAttendeeRejectsInvalidValues(t *testing.T) {
	t.Parallel()
	address := recipient(t, "ada@example.test")
	for name, build := range map[string]func() (calendar.Attendee, error){
		"zero address": func() (calendar.Attendee, error) {
			return calendar.NewDraftAttendee(mail.Recipient{}, shared.None[string](), calendar.AttendeeRequired)
		},
		"bad type": func() (calendar.Attendee, error) {
			return calendar.NewDraftAttendee(address, shared.None[string](), calendar.AttendeeType(9))
		},
		"bad status": func() (calendar.Attendee, error) {
			return calendar.NewAttendee(address, shared.None[string](), calendar.AttendeeRequired,
				shared.Some(calendar.ResponseStatus(99)))
		},
	} {
		if _, err := build(); !errors.Is(err, calendar.ErrInvalidAttendee) {
			t.Errorf("%s error = %v", name, err)
		}
	}
	attendee, err := calendar.NewAttendee(address, shared.Some("Ada"), calendar.AttendeeOptional,
		shared.Some(calendar.ResponseAccepted))
	if err != nil || attendee.Type() != calendar.AttendeeOptional || attendee.Address() != address {
		t.Fatalf("attendee = %v, error = %v", attendee, err)
	}
	if status, _ := attendee.Status().Get(); status != calendar.ResponseAccepted {
		t.Errorf("status = %v", status)
	}
	redacttest.AssertHides(t, attendee, "Ada", "ada@example.test")
	if got := fmt.Sprintf("%#v", attendee); strings.Contains(got, "ada@example.test") {
		t.Errorf("GoString leaked: %s", got)
	}
}

func TestNormalizeAttendeesDeduplicatesAndBounds(t *testing.T) {
	t.Parallel()
	first := draftAttendee(t, "Ada@Example.test", calendar.AttendeeRequired)
	duplicate := draftAttendee(t, "ada@example.test", calendar.AttendeeOptional)
	other := draftAttendee(t, "grace@example.test", calendar.AttendeeResource)
	got, err := calendar.NormalizeAttendees([]calendar.Attendee{first, duplicate, other})
	if err != nil || len(got) != 2 || got[0].Type() != calendar.AttendeeRequired || got[1].Type() != calendar.AttendeeResource {
		t.Fatalf("normalized = %v, error = %v", got, err)
	}
	if empty, err := calendar.NormalizeAttendees(nil); err != nil || empty != nil {
		t.Errorf("empty = %v, error = %v", empty, err)
	}
	if _, err := calendar.NormalizeAttendees([]calendar.Attendee{{}}); !errors.Is(err, calendar.ErrInvalidAttendee) {
		t.Errorf("zero attendee error = %v", err)
	}
	atLimit := make([]calendar.Attendee, calendar.MaxEventAttendees)
	for i := range atLimit {
		atLimit[i] = draftAttendee(t, fmt.Sprintf("person%d@example.test", i), calendar.AttendeeRequired)
	}
	if list, err := calendar.NormalizeAttendees(atLimit); err != nil || len(list) != calendar.MaxEventAttendees {
		t.Errorf("limit list = %d, error = %v", len(list), err)
	}
	over := append(atLimit, draftAttendee(t, "extra@example.test", calendar.AttendeeRequired))
	if _, err := calendar.NormalizeAttendees(over); !errors.Is(err, calendar.ErrTooManyAttendees) {
		t.Errorf("over-limit error = %v", err)
	}
}

func TestAttendeesCompareByAddressAndTypeOnly(t *testing.T) {
	t.Parallel()
	required := draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)
	confirmed, _ := calendar.NewAttendee(recipient(t, "ADA@example.test"), shared.Some("Ada Lovelace"),
		calendar.AttendeeRequired, shared.Some(calendar.ResponseAccepted))
	grace := draftAttendee(t, "grace@example.test", calendar.AttendeeOptional)
	optionalAda := draftAttendee(t, "ada@example.test", calendar.AttendeeOptional)

	if !calendar.AttendeesMatch([]calendar.Attendee{required, grace}, []calendar.Attendee{grace, confirmed}) {
		t.Error("a reorder, a display name and a response status must not break a match")
	}
	if !calendar.AttendeesEqualTarget(nil, []calendar.Attendee{}) {
		t.Error("nil and empty differ")
	}
	for name, other := range map[string][]calendar.Attendee{
		"missing":      {required},
		"extra":        {required, grace, draftAttendee(t, "alan@example.test", calendar.AttendeeRequired)},
		"changed type": {optionalAda, grace},
		"replaced":     {required, draftAttendee(t, "alan@example.test", calendar.AttendeeOptional)},
	} {
		if calendar.AttendeesMatch([]calendar.Attendee{required, grace}, other) ||
			calendar.AttendeesEqualTarget([]calendar.Attendee{required, grace}, other) {
			t.Errorf("%s matched", name)
		}
	}
}

func TestResponseCommentValidation(t *testing.T) {
	t.Parallel()
	comment, err := calendar.ParseResponseComment("  line one\r\nline\ttwo\rthree \n")
	if err != nil || comment.Value() != "line one\nline\ttwo\nthree" || comment.IsEmpty() {
		t.Fatalf("comment = %q, error = %v", comment.Value(), err)
	}
	if empty, err := calendar.ParseResponseComment(" \n "); err != nil || !empty.IsEmpty() {
		t.Errorf("blank comment = %q, error = %v", empty.Value(), err)
	}
	if _, err := calendar.ParseResponseComment(strings.Repeat("é", calendar.MaxResponseCommentRunes)); err != nil {
		t.Errorf("comment at the limit: %v", err)
	}
	for name, value := range map[string]string{
		"too long":    strings.Repeat("a", calendar.MaxResponseCommentRunes+1),
		"bad utf8":    "a\xffb",
		"control":     "a\x07b",
		"nul":         "a\x00b",
		"separator":   "a\u2028b",
		"paragraph":   "a\u2029b",
		"bidi":        "a\u202eb",
		"isolate":     "a\u2066b",
		"left mark":   "a\u200eb",
		"vertical":    "a\vb",
		"form feed":   "a\fb",
		"delete char": "a\x7fb",
	} {
		if _, err := calendar.ParseResponseComment(value); !errors.Is(err, calendar.ErrInvalidResponseComment) {
			t.Errorf("%s error = %v", name, err)
		}
	}
	redacttest.AssertHides(t, comment, "line one")
}

func invitation(t *testing.T) calendar.VersionedInvitation {
	t.Helper()
	input := calendar.VersionedInvitationInput{
		View:       viewForAccount(t, "synthetic-account"),
		EventID:    eventID(t, "synthetic-invite"),
		Subject:    shared.Some("Planning"),
		Time:       mustTimed(t, timestamp(9), timestamp(10)),
		Organizer:  shared.Some(calendar.NewParticipant(recipient(t, "boss@example.test"), shared.Some("Boss"))),
		MyResponse: shared.Some(calendar.ResponseNotResponded),
		Version:    version(t, "version-1"),
	}
	got, err := calendar.NewVersionedInvitation(input)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestVersionedInvitationAndResponseRequest(t *testing.T) {
	t.Parallel()
	got := invitation(t)
	if got.IsSeriesMaster() || got.Version().Value() != "version-1" || !got.Organizer().IsSome() {
		t.Error("invitation lost its values")
	}
	redacttest.AssertHides(t, got, "Planning", "boss@example.test", "version-1")
	if _, err := calendar.NewVersionedInvitation(calendar.VersionedInvitationInput{
		Time: mustTimed(t, timestamp(9), timestamp(10)),
	}); !errors.Is(err, calendar.ErrInvalidInvitation) {
		t.Errorf("unversioned invitation error = %v", err)
	}
	if _, err := calendar.NewVersionedInvitation(calendar.VersionedInvitationInput{
		Version: version(t, "version-1"),
	}); !errors.Is(err, calendar.ErrInvalidInvitation) {
		t.Errorf("untimed invitation error = %v", err)
	}

	comment, _ := calendar.ParseResponseComment("running late")
	request, err := calendar.NewMeetingResponseRequest(got, calendar.MeetingResponseDecline, true, comment)
	if err != nil || request.Action() != calendar.MeetingResponseDecline || !request.SendResponse() ||
		request.Comment().Value() != "running late" || request.Invitation().EventID() != got.EventID() {
		t.Fatalf("request = %v, error = %v", request, err)
	}
	redacttest.AssertHides(t, request, "running late", "Planning")
	if _, err := calendar.NewMeetingResponseRequest(got, calendar.MeetingResponseDecline, false, comment); !errors.Is(
		err, calendar.ErrResponseCommentRequiresSend) {
		t.Errorf("comment without send error = %v", err)
	}
	if _, err := calendar.NewMeetingResponseRequest(got, calendar.MeetingResponseAction(0), true,
		calendar.ResponseComment{}); !errors.Is(err, calendar.ErrInvalidMeetingResponse) {
		t.Errorf("unknown action error = %v", err)
	}
	if _, err := calendar.NewMeetingResponseRequest(got, calendar.MeetingResponseAccept, false,
		calendar.ResponseComment{}); err != nil {
		t.Errorf("silent response without a comment: %v", err)
	}
}

func TestOccurrencePatchCarriesMeetingState(t *testing.T) {
	t.Parallel()
	organizer := calendar.NewParticipant(recipient(t, "boss@example.test"), shared.Some("Boss"))
	ada := draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)

	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Planning"))
	patch.SetTime(timePatch(timestamp(9), timestamp(10), false))
	patch.SetIsOrganizer(shared.Some(false))
	patch.SetOrganizer(shared.Some(organizer))
	patch.SetAttendees([]calendar.Attendee{ada})
	patch.SetMyResponse(shared.Some(calendar.ResponseNotResponded))
	patch.SetResponseRequested(shared.Some(true))
	occurrence := newOccurrence(t, patch)
	if !occurrence.IsMeetingInvitation() || !occurrence.CanRespond() || occurrence.IsCancelled() ||
		!occurrence.HasAttendees() || len(occurrence.Attendees()) != 1 {
		t.Fatal("a new invitation lost its meeting state")
	}
	if requested, _ := occurrence.ResponseRequested().Get(); !requested {
		t.Error("response requested lost")
	}
	redacttest.AssertHides(t, occurrence, "ada@example.test", "boss@example.test", "Boss")
	redacttest.AssertHides(t, patch, "ada@example.test", "boss@example.test", "Boss")

	// An omitted attendees key leaves the list; an empty list clears it.
	var untouched calendar.OccurrencePatch
	untouched.SetIsCancelled(true)
	if err := untouched.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	if !occurrence.HasAttendees() || !occurrence.IsCancelled() || occurrence.CanRespond() {
		t.Error("a sparse patch cleared the attendees or kept a cancelled event respondable")
	}
	var cleared calendar.OccurrencePatch
	cleared.SetAttendees(nil)
	cleared.SetMyResponse(shared.None[calendar.ResponseStatus]())
	if err := cleared.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	if occurrence.HasAttendees() || occurrence.MyResponse().IsSome() {
		t.Error("an explicit empty list or None did not clear")
	}

	// Attendees() is a copy.
	copied := occurrence.Attendees()
	if copied != nil {
		t.Errorf("attendees = %v", copied)
	}
	var again calendar.OccurrencePatch
	again.SetAttendees([]calendar.Attendee{ada})
	if err := again.ApplyTo(&occurrence); err != nil {
		t.Fatal(err)
	}
	occurrence.Attendees()[0] = calendar.Attendee{}
	if occurrence.Attendees()[0].Address() != ada.Address() {
		t.Error("Attendees() returned the cached slice")
	}
}

func TestMeetingInvitationKnowledge(t *testing.T) {
	t.Parallel()
	build := func(isOrganizer shared.Option[bool]) calendar.Occurrence {
		var patch calendar.OccurrencePatch
		patch.SetTime(timePatch(timestamp(9), timestamp(10), false))
		patch.SetIsOrganizer(isOrganizer)
		return newOccurrence(t, patch)
	}
	if build(shared.None[bool]()).IsMeetingInvitation() || build(shared.Some(true)).IsMeetingInvitation() {
		t.Error("an unknown or own event counts as an invitation")
	}
	if !build(shared.Some(false)).IsMeetingInvitation() {
		t.Error("an event somebody else organizes is not an invitation")
	}
}

func TestSeriesTemplateInstancesInheritMeetingState(t *testing.T) {
	t.Parallel()
	ada := draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)
	var patch calendar.SeriesTemplatePatch
	patch.SetIsAllDay(false)
	patch.SetIsOrganizer(shared.Some(false))
	patch.SetAttendees([]calendar.Attendee{ada})
	patch.SetMyResponse(shared.Some(calendar.ResponseTentativelyAccepted))
	patch.SetIsCancelled(true)
	template, err := patch.NewTemplate()
	if err != nil {
		t.Fatal(err)
	}
	instance, err := template.Instance(viewForAccount(t, "synthetic-account"), eventID(t, "occ"),
		seriesInstance(t, "master", timestamp(9), timestamp(10)))
	if err != nil {
		t.Fatal(err)
	}
	if !instance.IsMeetingInvitation() || !instance.IsCancelled() || len(instance.Attendees()) != 1 ||
		!reflect.DeepEqual(instance.MyResponse(), shared.Some(calendar.ResponseTentativelyAccepted)) {
		t.Error("an instance did not inherit the template's meeting state")
	}

	var update calendar.SeriesTemplatePatch
	update.SetIsCancelled(false)
	update.SetAttendees(nil)
	update.ApplyTo(&template)
	if template.IsCancelled() || template.HasAttendees() {
		t.Error("a template patch did not apply")
	}
	redacttest.AssertHides(t, patch, "ada@example.test")
}

func TestEventDraftsAndUpdatesCarryAttendees(t *testing.T) {
	t.Parallel()
	ada := draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)
	grace := draftAttendee(t, "grace@example.test", calendar.AttendeeOptional)

	draft, err := draftAssumingUTC(t, "Planning", local(t, 2030, time.January, 8, 9, 0),
		local(t, 2030, time.January, 8, 10, 0)).WithAttendees([]calendar.Attendee{ada, ada, grace})
	if err != nil || len(draft.Attendees()) != 2 {
		t.Fatalf("draft attendees = %v, error = %v", draft.Attendees(), err)
	}
	if _, err := draft.WithAttendees([]calendar.Attendee{{}}); !errors.Is(err, calendar.ErrInvalidAttendee) {
		t.Errorf("invalid draft attendee error = %v", err)
	}

	source := versionedPlanning(t)
	base := updateDraft(t, "Planning", timestamp(9), timestamp(10))
	if base.AttendeesSpecified() {
		t.Error("a new update draft specifies attendees")
	}
	if _, err := calendar.NewEventUpdate(source, base); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("unspecified attendees must not count as a change: %v", err)
	}
	withNone, err := base.WithAttendees(nil)
	if err != nil || !withNone.AttendeesSpecified() {
		t.Fatalf("empty specified list = %v", err)
	}
	if _, err := calendar.NewEventUpdate(source, withNone); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("clearing no attendees is no change: %v", err)
	}
	withAda, _ := base.WithAttendees([]calendar.Attendee{ada})
	update, err := calendar.NewEventUpdate(source, withAda)
	if err != nil || !update.ChangesAttendees() {
		t.Fatalf("adding an attendee = %v", err)
	}
	renamed, _ := updateDraft(t, "Renamed", timestamp(9), timestamp(10)).WithAttendees(nil)
	renameUpdate, err := calendar.NewEventUpdate(source, renamed)
	if err != nil || renameUpdate.ChangesAttendees() {
		t.Errorf("a rename must not change attendees: %v", err)
	}
	noAttendeeUpdate, _ := calendar.NewEventUpdate(source, updateDraft(t, "Renamed", timestamp(9), timestamp(10)))
	if noAttendeeUpdate.ChangesAttendees() {
		t.Error("an unspecified list changes attendees")
	}

	confirmed := timedOccurrence(t, viewForAccount(t, "synthetic-account"), "synthetic-event", "Planning",
		timestamp(9), timestamp(10))
	var patch calendar.OccurrencePatch
	patch.SetAttendees([]calendar.Attendee{ada})
	if err := patch.ApplyTo(&confirmed); err != nil {
		t.Fatal(err)
	}
	if !update.Confirms(confirmed) {
		t.Error("the update was not confirmed by the matching attendees")
	}
	var wrong calendar.OccurrencePatch
	wrong.SetAttendees([]calendar.Attendee{grace})
	if err := wrong.ApplyTo(&confirmed); err != nil {
		t.Fatal(err)
	}
	if update.Confirms(confirmed) {
		t.Error("the update was confirmed by different attendees")
	}
}

func TestSeriesMastersAndUpdatesCarryAttendees(t *testing.T) {
	t.Parallel()
	ada := draftAttendee(t, "ada@example.test", calendar.AttendeeRequired)
	master, err := calendar.NewSeriesMaster(calendar.SeriesMasterInput{
		Reference:  viewForAccount(t, "synthetic-account"),
		ID:         eventID(t, "synthetic-master"),
		Subject:    "Standup",
		Time:       mustTimed(t, timestamp(9), timestamp(10)),
		Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC"),
		Attendees:  []calendar.Attendee{ada, ada},
	})
	if err != nil || len(master.Attendees()) != 1 {
		t.Fatalf("master = %v, error = %v", master.Attendees(), err)
	}
	if _, err := calendar.NewSeriesMaster(calendar.SeriesMasterInput{
		Reference:  viewForAccount(t, "synthetic-account"),
		Subject:    "Standup",
		Time:       mustTimed(t, timestamp(9), timestamp(10)),
		Recurrence: weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC"),
		Attendees:  []calendar.Attendee{{}},
	}); !errors.Is(err, calendar.ErrInvalidSeriesMaster) {
		t.Errorf("invalid attendee error = %v", err)
	}

	source := calendar.NewVersionedSeriesMaster(master, version(t, "version-1"))
	draft, err := calendar.NewSeriesMasterTemplateUpdateDraft(master, "Standup")
	if err != nil || draft.AttendeesSpecified() {
		t.Fatalf("template draft = %v", err)
	}
	if _, err := calendar.NewSeriesMasterUpdate(source, draft); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("unspecified attendees: %v", err)
	}
	grace := draftAttendee(t, "grace@example.test", calendar.AttendeeOptional)
	changed, err := draft.WithAttendees([]calendar.Attendee{ada, grace})
	if err != nil || len(changed.Attendees()) != 2 {
		t.Fatal(err)
	}
	update, err := calendar.NewSeriesMasterUpdate(source, changed)
	if err != nil || !update.ChangesAttendees() || update.ChangesSchedule() {
		t.Fatalf("update = %v", err)
	}
	confirmed, _ := calendar.NewSeriesMaster(calendar.SeriesMasterInput{
		Reference:  master.Reference(),
		ID:         master.ID(),
		Subject:    "Standup",
		Time:       master.Time(),
		Recurrence: master.Recurrence(),
		Attendees:  []calendar.Attendee{grace, ada},
	})
	if !update.Confirms(confirmed) || update.Confirms(master) {
		t.Error("series confirmation does not check attendees")
	}
	if _, err := draft.WithAttendees(make([]calendar.Attendee, calendar.MaxEventAttendees+1)); !errors.Is(err,
		calendar.ErrTooManyAttendees) {
		t.Errorf("too many error = %v", err)
	}
}
