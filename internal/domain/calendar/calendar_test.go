package calendar_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

var epoch = time.Unix(0, 0).UTC()

func date(t *testing.T, year int, month time.Month, day int) calendar.Date {
	t.Helper()
	value, err := calendar.NewDate(year, month, day)
	if err != nil {
		t.Fatalf("synthetic date %d-%d-%d: %v", year, month, day, err)
	}
	return value
}

func accountID(t *testing.T, value string) shared.AccountID {
	t.Helper()
	id, err := shared.NewAccountID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func eventID(t *testing.T, value string) shared.EventID {
	t.Helper()
	id, err := shared.NewEventID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func viewRange(t *testing.T, start, end time.Time, startDate, endDate calendar.Date) calendar.ViewRange {
	t.Helper()
	value, err := calendar.NewViewRange(start, end, startDate, endDate)
	if err != nil {
		t.Fatalf("synthetic view range: %v", err)
	}
	return value
}

func epochReference(t *testing.T) calendar.ViewReference {
	t.Helper()
	return calendar.NewViewReference(
		accountID(t, "synthetic-account"),
		viewRange(t, epoch, epoch.Add(24*time.Hour), date(t, 2026, time.October, 26), date(t, 2026, time.November, 2)),
	)
}

func timePatch(start, end time.Time, allDay bool) calendar.OccurrenceTimePatch {
	var patch calendar.OccurrenceTimePatch
	patch.SetStart(start)
	patch.SetEnd(end)
	patch.SetIsAllDay(allDay)
	return patch
}

func newOccurrence(t *testing.T, patch calendar.OccurrencePatch) calendar.Occurrence {
	t.Helper()
	occurrence, err := patch.NewOccurrence(epochReference(t), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatalf("synthetic occurrence: %v", err)
	}
	return occurrence
}

func TestValidatesNonEmptyInstantAndDateRanges(t *testing.T) {
	t.Parallel()
	start, end := date(t, 2026, time.October, 26), date(t, 2026, time.November, 2)
	invalidRanges := []struct {
		name                       string
		startAt, endAt             time.Time
		startDate, endDateExcluded calendar.Date
	}{
		{"empty instants", epoch, epoch, start, end},
		{"reversed instants", epoch.Add(time.Second), epoch, start, end},
		{"empty dates", epoch, epoch.Add(time.Second), start, start},
		{"reversed dates", epoch, epoch.Add(10 * time.Second), end, start},
		{"non-UTC start", epoch.In(time.FixedZone("plus", 3600)), epoch.Add(time.Hour), start, end},
		{"non-UTC end", epoch, epoch.Add(time.Hour).In(time.FixedZone("minus", -60)), start, end},
	}
	for _, tc := range invalidRanges {
		if _, err := calendar.NewViewRange(tc.startAt, tc.endAt, tc.startDate, tc.endDateExcluded); !errors.Is(err, calendar.ErrInvalidViewRange) {
			t.Errorf("%s: error = %v", tc.name, err)
		}
	}
	if _, err := calendar.NewTimedOccurrence(epoch.Add(10*time.Second), epoch); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Errorf("reversed timed occurrence error = %v", err)
	}
	if _, err := calendar.NewTimedOccurrence(epoch, epoch); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Errorf("empty timed occurrence error = %v", err)
	}
	if _, err := calendar.NewTimedOccurrence(epoch.In(time.FixedZone("plus", 3600)), epoch.Add(time.Hour)); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Errorf("non-UTC timed occurrence error = %v", err)
	}
	if _, err := calendar.NewAllDayOccurrence(end, start); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Errorf("reversed all-day occurrence error = %v", err)
	}
	if _, err := calendar.NewAllDayOccurrence(start, start); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Errorf("empty all-day occurrence error = %v", err)
	}
}

func TestZeroOffsetZonesCountAsUTC(t *testing.T) {
	t.Parallel()
	zeroOffset := time.FixedZone("zero", 0)
	occurrence, err := calendar.NewTimedOccurrence(epoch.In(zeroOffset), epoch.Add(time.Hour).In(zeroOffset))
	if err != nil {
		t.Fatal(err)
	}
	start, _, _ := occurrence.Timed()
	if start.Location() != time.UTC {
		t.Errorf("start stored in %v, want UTC", start.Location())
	}
}

func TestEventRangesOverlapTheCorrectLocalWeekBounds(t *testing.T) {
	t.Parallel()
	viewRange := epochReference(t).Range()
	timed, err := calendar.NewTimedOccurrence(epoch.Add(86_300*time.Second), epoch.Add(86_500*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	allDay, err := calendar.NewAllDayOccurrence(date(t, 2026, time.November, 1), date(t, 2026, time.November, 3))
	if err != nil {
		t.Fatal(err)
	}
	beforeView, err := calendar.NewAllDayOccurrence(date(t, 2026, time.October, 24), date(t, 2026, time.October, 26))
	if err != nil {
		t.Fatal(err)
	}
	afterView, err := calendar.NewTimedOccurrence(epoch.Add(24*time.Hour), epoch.Add(25*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !timed.Overlaps(viewRange) || !allDay.Overlaps(viewRange) {
		t.Error("overlapping occurrences do not overlap")
	}
	if beforeView.Overlaps(viewRange) || afterView.Overlaps(viewRange) {
		t.Error("occurrences touching the half-open bounds overlap")
	}
}

func TestSparsePatchPreservesOmittedFieldsAndClearsExplicitNulls(t *testing.T) {
	t.Parallel()
	var initial calendar.OccurrencePatch
	initial.SetSubject(shared.Some("Planning"))
	initial.SetLocation(shared.Some("Room A"))
	initial.SetTime(timePatch(epoch, epoch.Add(time.Hour), false))
	initial.SetOriginalStartTimeZone(shared.Some("Custom/Source"))
	cached := newOccurrence(t, initial)

	var sparse calendar.OccurrencePatch
	sparse.SetLocation(shared.None[string]())
	if err := sparse.ApplyTo(&cached); err != nil {
		t.Fatal(err)
	}
	if subject, _ := cached.Subject().Get(); subject != "Planning" {
		t.Errorf("Subject() = %q", subject)
	}
	if cached.Location().IsSome() {
		t.Error("explicit null did not clear the location")
	}
	if zone, _ := cached.OriginalStartTimeZone().Get(); zone != "Custom/Source" {
		t.Errorf("OriginalStartTimeZone() = %q", zone)
	}
	if cached.OriginalEndTimeZone().IsSome() {
		t.Error("an unset patch field became a value")
	}
}

func TestSparseTimePatchMergesWithTheCachedTime(t *testing.T) {
	t.Parallel()
	var initial calendar.OccurrencePatch
	initial.SetTime(timePatch(epoch, epoch.Add(time.Hour), false))
	cached := newOccurrence(t, initial)

	var endOnly calendar.OccurrenceTimePatch
	endOnly.SetEnd(epoch.Add(2 * time.Hour))
	var patch calendar.OccurrencePatch
	patch.SetTime(endOnly)
	if err := patch.ApplyTo(&cached); err != nil {
		t.Fatal(err)
	}
	if start, end, ok := cached.Time().Timed(); !ok || !start.Equal(epoch) || !end.Equal(epoch.Add(2*time.Hour)) {
		t.Errorf("merged time = %v..%v", start, end)
	}

	var toAllDay calendar.OccurrenceTimePatch
	toAllDay.SetEnd(epoch.Add(48 * time.Hour))
	toAllDay.SetIsAllDay(true)
	patch.SetTime(toAllDay)
	if err := patch.ApplyTo(&cached); err != nil {
		t.Fatal(err)
	}
	start, end, ok := cached.Time().AllDay()
	if !ok || start != date(t, 1970, time.January, 1) || end != date(t, 1970, time.January, 3) {
		t.Errorf("all-day time = %v..%v, %v", start, end, ok)
	}

	var shorten calendar.OccurrenceTimePatch
	shorten.SetEnd(epoch.Add(24 * time.Hour))
	patch.SetTime(shorten)
	if err := patch.ApplyTo(&cached); err != nil {
		t.Fatal(err)
	}
	if _, end, _ := cached.Time().AllDay(); end != date(t, 1970, time.January, 2) {
		t.Errorf("all-day end = %v", end)
	}
}

func TestInvalidTimePatchLeavesTheOccurrenceUnchanged(t *testing.T) {
	t.Parallel()
	var initial calendar.OccurrencePatch
	initial.SetSubject(shared.Some("Planning"))
	initial.SetTime(timePatch(epoch, epoch.Add(time.Hour), false))
	cached := newOccurrence(t, initial)
	original := cached

	invalid := []calendar.OccurrenceTimePatch{
		timePatch(epoch.Add(time.Hour), epoch, false),
		timePatch(epoch, epoch.Add(25*time.Hour), true),
		timePatch(epoch.In(time.FixedZone("plus", 3600)), epoch.Add(time.Hour), false),
	}
	for _, timeChange := range invalid {
		var patch calendar.OccurrencePatch
		patch.SetSubject(shared.Some("Changed"))
		patch.SetTime(timeChange)
		if err := patch.ApplyTo(&cached); !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
			t.Errorf("ApplyTo error = %v", err)
		}
		if cached != original {
			t.Error("a failed patch changed the occurrence")
		}
	}
}

func TestIncompleteNewEventIsRejectedAndFormattingHidesPrivateValues(t *testing.T) {
	t.Parallel()
	incompletePatches := []calendar.OccurrencePatch{{}}
	for _, missing := range []string{"start", "end", "all-day"} {
		var timeChange calendar.OccurrenceTimePatch
		if missing != "start" {
			timeChange.SetStart(epoch)
		}
		if missing != "end" {
			timeChange.SetEnd(epoch.Add(time.Hour))
		}
		if missing != "all-day" {
			timeChange.SetIsAllDay(false)
		}
		var patch calendar.OccurrencePatch
		patch.SetTime(timeChange)
		incompletePatches = append(incompletePatches, patch)
	}
	for _, patch := range incompletePatches {
		patch.SetSubject(shared.Some("Synthetic private subject"))
		if _, err := patch.NewOccurrence(epochReference(t), eventID(t, "synthetic-event")); !errors.Is(err, calendar.ErrIncompleteNewOccurrence) {
			t.Errorf("NewOccurrence error = %v, want ErrIncompleteNewOccurrence", err)
		}
	}

	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("Synthetic private subject"))
	patch.SetLocation(shared.Some("Synthetic private location"))
	patch.SetOriginalStartTimeZone(shared.Some("Private/Zone"))
	patch.SetTime(timePatch(
		date(t, 2026, time.October, 28).MidnightUTC(),
		date(t, 2026, time.October, 29).MidnightUTC(),
		true,
	))
	change := calendar.NewUpsertChange(eventID(t, "synthetic-event"), patch)
	occurrence, err := patch.NewOccurrence(epochReference(t), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatal(err)
	}
	link := calendar.NewDeltaLink("https://example.test/secret-token")
	page := calendar.NewDeltaPage(
		[]calendar.DeltaChange{change, calendar.NewRemovedChange(eventID(t, "removed-event"))},
		calendar.CompletedDeltaRound(link),
	)
	markers := []string{
		"Synthetic private subject", "Synthetic private location", "Private/Zone",
		"synthetic-event", "removed-event", "synthetic-account", "secret-token", "2026", "1970",
	}
	for _, value := range []any{change, patch, occurrence, page, link, epochReference(t), occurrence.Time()} {
		redacttest.AssertHides(t, value, markers...)
	}
	if got := redacttest.Format(link); !strings.HasPrefix(got, "DeltaLink(<redacted>)") {
		t.Errorf("link output = %q", got)
	}
	if got := redacttest.Format(calendar.CompletedDeltaRound(link)); !strings.HasPrefix(got, "Complete(<redacted>)") {
		t.Errorf("progress output = %q", got)
	}
	if got := redacttest.Format(patch); !strings.Contains(got, "location: <redacted>") {
		t.Errorf("patch output = %q", got)
	}
}

func TestInvalidNewEventTimeIsReportedSeparatelyFromMissingFields(t *testing.T) {
	t.Parallel()
	invalid := []calendar.OccurrenceTimePatch{
		timePatch(date(t, 2026, time.October, 29).MidnightUTC(), date(t, 2026, time.October, 28).MidnightUTC(), true),
		timePatch(epoch.Add(time.Minute), epoch.Add(24*time.Hour), true),
		timePatch(epoch, epoch.Add(24*time.Hour+time.Nanosecond), true),
		timePatch(epoch, epoch, false),
		timePatch(epoch.In(time.FixedZone("plus", 3600)), epoch.Add(24*time.Hour), true),
	}
	for _, timeChange := range invalid {
		var patch calendar.OccurrencePatch
		patch.SetTime(timeChange)
		_, err := patch.NewOccurrence(epochReference(t), eventID(t, "synthetic-event"))
		if !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
			t.Errorf("NewOccurrence error = %v, want ErrInvalidOccurrenceTime", err)
		}
		if err == nil || err.Error() != "calendar occurrence bounds must be non-empty and ordered" {
			t.Errorf("message = %v", err)
		}
	}
}

func TestNewOccurrenceKeepsReferenceAndOverlapsItsView(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetTime(timePatch(epoch.Add(time.Hour), epoch.Add(2*time.Hour), false))
	occurrence := newOccurrence(t, patch)
	if !occurrence.Reference().Equal(epochReference(t)) || occurrence.ID() != eventID(t, "synthetic-event") {
		t.Error("occurrence lost its reference or ID")
	}
	if !occurrence.OverlapsView() {
		t.Error("occurrence inside its view does not overlap it")
	}
	if occurrence.Subject().IsSome() || occurrence.Location().IsSome() {
		t.Error("unset fields became values")
	}
}

func TestDeltaChangesExposeTheirParts(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some("subject"))
	upsert := calendar.NewUpsertChange(eventID(t, "e1"), patch)
	if got, ok := upsert.Upsert(); !ok || got != patch || upsert.IsRemoved() {
		t.Error("upsert lost its patch")
	}
	removed := calendar.NewRemovedChange(eventID(t, "e2"))
	if _, ok := removed.Upsert(); ok || !removed.IsRemoved() || removed.ID() != eventID(t, "e2") {
		t.Error("removal is not a removal")
	}
	link := calendar.NewDeltaLink("opaque")
	page := calendar.NewDeltaPage([]calendar.DeltaChange{upsert}, calendar.NextDeltaPage(link))
	if page.Progress().IsComplete() || page.Progress().Link().Value() != "opaque" || len(page.Changes()) != 1 {
		t.Error("page lost its progress or changes")
	}
}

func TestDateAndLocalDateTime(t *testing.T) {
	t.Parallel()
	if _, err := calendar.NewDate(2030, time.February, 29); !errors.Is(err, calendar.ErrInvalidDate) {
		t.Errorf("invalid date error = %v", err)
	}
	if _, err := calendar.NewDate(2028, time.February, 29); err != nil {
		t.Errorf("leap day error = %v", err)
	}
	day := date(t, 2030, time.January, 7)
	for _, clock := range [][3]int{{24, 0, 0}, {0, 60, 0}, {0, 0, 60}, {-1, 0, 0}} {
		if _, err := calendar.NewLocalDateTime(day, clock[0], clock[1], clock[2]); !errors.Is(err, calendar.ErrInvalidClockTime) {
			t.Errorf("clock %v error = %v", clock, err)
		}
	}
	local, err := calendar.NewLocalDateTime(day, 9, 30, 15)
	if err != nil {
		t.Fatal(err)
	}
	if local.String() != "2030-01-07T09:30:15" || !local.AssumeUTC().Equal(time.Date(2030, time.January, 7, 9, 30, 15, 0, time.UTC)) {
		t.Errorf("local = %s", local)
	}
	if day.String() != "2030-01-07" || day.Compare(date(t, 2030, time.January, 8)) >= 0 {
		t.Errorf("date ordering or format is wrong: %s", day)
	}

}

func TestCalendarErrorMessages(t *testing.T) {
	t.Parallel()
	messages := map[error]string{
		calendar.ErrInvalidViewRange:        "calendar view bounds must be non-empty and ordered",
		calendar.ErrInvalidOccurrenceTime:   "calendar occurrence bounds must be non-empty and ordered",
		calendar.ErrIncompleteNewOccurrence: "a new calendar occurrence is missing required time fields",
		calendar.ErrInvalidEventVersion:     "calendar event version must be bounded and control-free",
		calendar.ErrInvalidVersionedEvent:   "versioned calendar event must use timed values",
		calendar.ErrInvalidEventUpdateDraft: "calendar event update must contain a title and ordered UTC times",
		calendar.ErrNoEventChanges:          "calendar event update must change at least one value",
		calendar.ErrInvalidEventCreationID:  "calendar creation identifier must be a UUID",
		calendar.ErrInvalidEventTimeZone:    "calendar event time zone must be a non-empty identifier",
		calendar.ErrInvalidEventCreation:    "calendar event endpoints must fit the selected view",
		calendar.ErrInvalidEventDraft:       "calendar event draft must contain a title and ordered timed values",
	}
	for err, want := range messages {
		if err.Error() != want {
			t.Errorf("message = %q, want %q", err.Error(), want)
		}
	}
}
