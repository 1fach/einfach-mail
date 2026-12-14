package calendar_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared/redacttest"
)

func local(t *testing.T, year int, month time.Month, day, hour, minute int) calendar.LocalDateTime {
	t.Helper()
	value, err := calendar.NewLocalDateTime(date(t, year, month, day), hour, minute, 0)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func timeZone(t *testing.T, value string) calendar.TimeZoneID {
	t.Helper()
	zone, err := calendar.NewTimeZoneID(value)
	if err != nil {
		t.Fatalf("synthetic time zone %q: %v", value, err)
	}
	return zone
}

func weekView(t *testing.T, offsetHours int) calendar.ViewReference {
	t.Helper()
	startDate, endDate := date(t, 2030, time.January, 7), date(t, 2030, time.January, 14)
	shift := time.Duration(offsetHours) * time.Hour
	return calendar.NewViewReference(
		accountID(t, "synthetic-account"),
		viewRange(t, startDate.MidnightUTC().Add(-shift), endDate.MidnightUTC().Add(-shift), startDate, endDate),
	)
}

func draftAssumingUTC(t *testing.T, subject string, start, end calendar.LocalDateTime) calendar.EventDraft {
	t.Helper()
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    subject,
		LocalStart: start,
		LocalEnd:   end,
		TimeZone:   timeZone(t, "UTC"),
		Start:      start.AssumeUTC(),
		End:        end.AssumeUTC(),
	})
	if err != nil {
		t.Fatalf("synthetic draft: %v", err)
	}
	return draft
}

func TestEventDraftKeepsSourceLocalValuesAndResolvedUTCRangeSeparate(t *testing.T) {
	t.Parallel()
	view := weekView(t, 0)
	localStart := local(t, 2030, time.January, 7, 9, 30)
	localEnd := local(t, 2030, time.January, 7, 10, 0)
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    "  Planning  ",
		LocalStart: localStart,
		LocalEnd:   localEnd,
		TimeZone:   timeZone(t, "Europe/Berlin"),
		Start:      localStart.AssumeUTC(),
		End:        localEnd.AssumeUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	creation, err := calendar.NewEventCreation(view, draft)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := calendar.RestoreEventCreation(creation.ID(), view, draft)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored, creation) || restored.IsLegacyPending() {
		t.Error("restored creation differs from the original")
	}
	if restored.Draft().Subject() != "Planning" || restored.Draft().LocalStart() != localStart {
		t.Errorf("draft subject = %q", restored.Draft().Subject())
	}
	if restored.Draft().TimeZone().Value() != "Europe/Berlin" {
		t.Errorf("time zone = %q", restored.Draft().TimeZone().Value())
	}
	if start, _, _ := restored.Draft().Time().Timed(); !start.Equal(localStart.AssumeUTC()) {
		t.Errorf("resolved start = %v", start)
	}
}

func TestTimeZoneIdentifierFormattingIsRedacted(t *testing.T) {
	t.Parallel()
	zone := timeZone(t, "Pacific/Chatham")
	if zone.Value() != "Pacific/Chatham" {
		t.Errorf("Value() = %q", zone.Value())
	}
	redacttest.AssertHides(t, zone, "Pacific/Chatham")
	if !strings.Contains(redacttest.Format(zone), "<redacted>") {
		t.Error("output omitted the redaction marker")
	}
}

func TestRejectsCreationEndpointsOutsideLocalDatesOrUTCViewInstants(t *testing.T) {
	t.Parallel()
	crossesLocalWeekEnd := draftAssumingUTC(t, "Planning",
		local(t, 2030, time.January, 13, 23, 30), local(t, 2030, time.January, 14, 0, 30))
	afterUTCViewEnd := draftAssumingUTC(t, "Planning",
		local(t, 2030, time.January, 13, 20, 30), local(t, 2030, time.January, 13, 21, 30))
	cases := []struct {
		name  string
		view  calendar.ViewReference
		draft calendar.EventDraft
	}{
		{"local end date outside view", weekView(t, -3), crossesLocalWeekEnd},
		{"UTC end after view end", weekView(t, 3), afterUTCViewEnd},
	}
	for _, tc := range cases {
		if _, err := calendar.NewEventCreation(tc.view, tc.draft); !errors.Is(err, calendar.ErrInvalidEventCreation) {
			t.Errorf("%s: NewEventCreation error = %v", tc.name, err)
		}
		if _, err := calendar.RestoreEventCreation(calendar.NewEventCreationID(), tc.view, tc.draft); !errors.Is(err, calendar.ErrInvalidEventCreation) {
			t.Errorf("%s: RestoreEventCreation error = %v", tc.name, err)
		}
	}
}

func TestCreationViewBoundsAreInclusiveStartAndExclusiveEnd(t *testing.T) {
	t.Parallel()
	view := weekView(t, 0)
	atViewStart := draftAssumingUTC(t, "Planning",
		local(t, 2030, time.January, 7, 0, 0), local(t, 2030, time.January, 7, 1, 0))
	if _, err := calendar.NewEventCreation(view, atViewStart); err != nil {
		t.Errorf("draft at the view start was rejected: %v", err)
	}
	beforeViewStart := draftAssumingUTC(t, "Planning",
		local(t, 2030, time.January, 6, 23, 0), local(t, 2030, time.January, 7, 1, 0))
	if _, err := calendar.NewEventCreation(view, beforeViewStart); !errors.Is(err, calendar.ErrInvalidEventCreation) {
		t.Errorf("draft before the view start error = %v", err)
	}
	lastLocalDate := local(t, 2030, time.January, 13, 23, 0)
	endingAtViewEnd, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    "Planning",
		LocalStart: lastLocalDate,
		LocalEnd:   local(t, 2030, time.January, 13, 23, 59),
		TimeZone:   timeZone(t, "UTC"),
		Start:      lastLocalDate.AssumeUTC(),
		End:        date(t, 2030, time.January, 14).MidnightUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewEventCreation(view, endingAtViewEnd); !errors.Is(err, calendar.ErrInvalidEventCreation) {
		t.Errorf("draft ending exactly at the view end error = %v", err)
	}
}

func TestLegacyPendingCreationCanBeRestoredOutsideItsView(t *testing.T) {
	t.Parallel()
	view := weekView(t, 0)
	localStart := local(t, 2030, time.January, 7, 0, 30)
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject:    "Planning",
		LocalStart: localStart,
		LocalEnd:   local(t, 2030, time.January, 7, 1, 0),
		TimeZone:   timeZone(t, "Pacific/Kiritimati"),
		Start:      local(t, 2030, time.January, 6, 10, 30).AssumeUTC(),
		End:        local(t, 2030, time.January, 6, 11, 0).AssumeUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	id := calendar.NewEventCreationID()
	if _, err := calendar.RestoreEventCreation(id, view, draft); !errors.Is(err, calendar.ErrInvalidEventCreation) {
		t.Errorf("bounded restore error = %v", err)
	}
	restored := calendar.RestoreLegacyPendingEventCreation(id, view, draft)
	if restored.ID() != id || !restored.IsLegacyPending() || restored.Draft().LocalStart() != localStart {
		t.Error("legacy restore lost its values")
	}
	if !restored.View().Equal(view) {
		t.Error("legacy restore lost its view")
	}
}

func TestRejectsBlankOrControlSubjectsAndUnorderedValues(t *testing.T) {
	t.Parallel()
	start := local(t, 2030, time.January, 7, 9, 30)
	end := local(t, 2030, time.January, 7, 10, 0)
	inputs := map[string]calendar.TimedEventInput{
		"blank subject":    {Subject: "   ", LocalStart: start, LocalEnd: end, Start: start.AssumeUTC(), End: end.AssumeUTC()},
		"control subject":  {Subject: "Plan\tning", LocalStart: start, LocalEnd: end, Start: start.AssumeUTC(), End: end.AssumeUTC()},
		"reversed local":   {Subject: "Planning", LocalStart: end, LocalEnd: start, Start: start.AssumeUTC(), End: end.AssumeUTC()},
		"empty local":      {Subject: "Planning", LocalStart: start, LocalEnd: start, Start: start.AssumeUTC(), End: end.AssumeUTC()},
		"reversed UTC":     {Subject: "Planning", LocalStart: start, LocalEnd: end, Start: end.AssumeUTC(), End: start.AssumeUTC()},
		"non-UTC instants": {Subject: "Planning", LocalStart: start, LocalEnd: end, Start: start.AssumeUTC().In(time.FixedZone("plus", 3600)), End: end.AssumeUTC()},
	}
	for name, input := range inputs {
		input.TimeZone = timeZone(t, "UTC")
		if _, err := calendar.NewTimedEventDraft(input); !errors.Is(err, calendar.ErrInvalidEventDraft) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestTimeZoneIdentifierValidation(t *testing.T) {
	t.Parallel()
	invalid := []string{"", "Europe/Bad Zone", "Europe/\tBerlin", "Zone\u00A0Name", "Zone\x00", strings.Repeat("z", 256)}
	for _, value := range invalid {
		if _, err := calendar.NewTimeZoneID(value); !errors.Is(err, calendar.ErrInvalidEventTimeZone) {
			t.Errorf("NewTimeZoneID(%q) error = %v", value, err)
		}
	}
	if _, err := calendar.NewTimeZoneID(strings.Repeat("z", 255)); err != nil {
		t.Errorf("255-byte identifier rejected: %v", err)
	}
	if _, err := calendar.NewTimeZoneID(strings.Repeat("é", 128)); !errors.Is(err, calendar.ErrInvalidEventTimeZone) {
		t.Errorf("256-byte multibyte identifier error = %v", err)
	}
}

func TestEventCreationIDParsesPersistedUUIDs(t *testing.T) {
	t.Parallel()
	id := calendar.NewEventCreationID()
	parsed, err := calendar.ParseEventCreationID(id.UUID().String())
	if err != nil || parsed != id {
		t.Errorf("round trip = %v, %v", parsed, err)
	}
	if _, err := calendar.ParseEventCreationID("not-a-uuid"); !errors.Is(err, calendar.ErrInvalidEventCreationID) {
		t.Errorf("invalid ID error = %v", err)
	}
}

func TestPendingEventCreationKeepsItsOutcome(t *testing.T) {
	t.Parallel()
	creation, err := calendar.NewEventCreation(weekView(t, 0), draftAssumingUTC(t, "Planning",
		local(t, 2030, time.January, 8, 9, 0), local(t, 2030, time.January, 8, 10, 0)))
	if err != nil {
		t.Fatal(err)
	}
	unresolved := calendar.UnresolvedEventCreation(creation)
	rejected := calendar.RejectedEventCreation(creation)
	if unresolved.IsRejected() || !rejected.IsRejected() || !reflect.DeepEqual(unresolved.Creation(), creation) {
		t.Error("pending creation lost its outcome or operation")
	}
	for _, value := range []any{unresolved, rejected, creation, creation.Draft()} {
		redacttest.AssertHides(t, value, "Planning", "synthetic-account", "UTC", "2030")
	}
}

func weeklyRecurrence(t *testing.T, start calendar.Date, zone string) calendar.Recurrence {
	t.Helper()
	pattern, err := calendar.NewWeeklyRecurrencePattern(1, []time.Weekday{time.Monday}, time.Sunday)
	if err != nil {
		t.Fatal(err)
	}
	span, err := calendar.NewNoEndRecurrenceRange(start, zone)
	if err != nil {
		t.Fatal(err)
	}
	recurrence, err := calendar.NewRecurrence(pattern, span)
	if err != nil {
		t.Fatal(err)
	}
	return recurrence
}

func TestEventDraftWithRecurrenceRequiresTheDraftsStartDateAndZone(t *testing.T) {
	t.Parallel()
	localStart, localEnd := local(t, 2030, time.January, 8, 9, 0), local(t, 2030, time.January, 8, 10, 0)
	draft, err := calendar.NewTimedEventDraft(calendar.TimedEventInput{
		Subject: "Standup", LocalStart: localStart, LocalEnd: localEnd, TimeZone: timeZone(t, "Europe/Berlin"),
		Start: localStart.AssumeUTC(), End: localEnd.AssumeUTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if draft.IsRecurring() || draft.Recurrence().IsSome() {
		t.Fatal("a new draft must not recur")
	}
	recurrence := weeklyRecurrence(t, date(t, 2030, time.January, 8), "Europe/Berlin")
	recurring, err := draft.WithRecurrence(recurrence)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := recurring.Recurrence().Get(); !ok || !got.Equal(recurrence) || !recurring.IsRecurring() {
		t.Errorf("recurrence = %v, %v", got, ok)
	}
	if draft.IsRecurring() {
		t.Error("WithRecurrence changed the receiver")
	}
	for name, bad := range map[string]calendar.Recurrence{
		"other start date": weeklyRecurrence(t, date(t, 2030, time.January, 9), "Europe/Berlin"),
		"other zone":       weeklyRecurrence(t, date(t, 2030, time.January, 8), "UTC"),
		"zero":             {},
	} {
		if _, err := draft.WithRecurrence(bad); !errors.Is(err, calendar.ErrInvalidRecurrence) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestAllDayEventDraftRecursInUTC(t *testing.T) {
	t.Parallel()
	start := date(t, 2030, time.January, 8)
	draft, err := calendar.NewAllDayEventDraft("Holiday", start, date(t, 2030, time.January, 9))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := draft.WithRecurrence(weeklyRecurrence(t, start, "Europe/Berlin")); !errors.Is(err, calendar.ErrInvalidRecurrence) {
		t.Errorf("a non-UTC all-day recurrence: error = %v", err)
	}
	recurring, err := draft.WithRecurrence(weeklyRecurrence(t, start, "UTC"))
	if err != nil || !recurring.IsRecurring() {
		t.Fatalf("recurring = %v, error = %v", recurring.IsRecurring(), err)
	}
}
