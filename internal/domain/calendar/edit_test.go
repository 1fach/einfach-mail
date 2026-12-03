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

func timestamp(hour int) time.Time {
	return time.Date(2030, time.January, 8, hour, 0, 0, 0, time.UTC)
}

func viewForAccount(t *testing.T, account string) calendar.ViewReference {
	t.Helper()
	startDate, endDate := date(t, 2030, time.January, 7), date(t, 2030, time.January, 14)
	return calendar.NewViewReference(
		accountID(t, account),
		viewRange(t, startDate.MidnightUTC(), endDate.MidnightUTC(), startDate, endDate),
	)
}

func viewWithShiftedRange(t *testing.T) calendar.ViewReference {
	t.Helper()
	source := viewForAccount(t, "synthetic-account")
	sourceRange := source.Range()
	return calendar.NewViewReference(
		source.AccountID(),
		viewRange(t, sourceRange.Start().Add(time.Hour), sourceRange.End(), sourceRange.StartDate(), sourceRange.EndDateExclusive()),
	)
}

func timedOccurrence(
	t *testing.T,
	reference calendar.ViewReference,
	id, subject string,
	start, end time.Time,
) calendar.Occurrence {
	t.Helper()
	var patch calendar.OccurrencePatch
	patch.SetSubject(shared.Some(subject))
	patch.SetTime(timePatch(start, end, false))
	occurrence, err := patch.NewOccurrence(reference, eventID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	return occurrence
}

func version(t *testing.T, value string) calendar.EventVersion {
	t.Helper()
	v, err := calendar.NewEventVersion(value)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func versionedPlanning(t *testing.T) calendar.VersionedEvent {
	t.Helper()
	occurrence := timedOccurrence(t, viewForAccount(t, "synthetic-account"), "synthetic-event", "Planning", timestamp(9), timestamp(10))
	event, err := calendar.NewVersionedEvent(occurrence, version(t, "version-1"))
	if err != nil {
		t.Fatal(err)
	}
	return event
}

func updateDraft(t *testing.T, subject string, start, end time.Time) calendar.EventUpdateDraft {
	t.Helper()
	draft, err := calendar.NewTimedEventUpdateDraft(subject, start, end)
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func eventUpdate(t *testing.T) calendar.EventUpdate {
	t.Helper()
	update, err := calendar.NewEventUpdate(versionedPlanning(t), updateDraft(t, "Updated planning", timestamp(11), timestamp(12)))
	if err != nil {
		t.Fatal(err)
	}
	return update
}

func TestValidatesEventVersionsAndHidesThemInFormatting(t *testing.T) {
	t.Parallel()
	v := version(t, "version-1")
	if v.Value() != "version-1" {
		t.Errorf("Value() = %q", v.Value())
	}
	redacttest.AssertHides(t, v, "version-1")
	for _, value := range []string{"", strings.Repeat("v", 4097), "version\n1", "version\x7f"} {
		if _, err := calendar.NewEventVersion(value); !errors.Is(err, calendar.ErrInvalidEventVersion) {
			t.Errorf("NewEventVersion(%.20q) error = %v", value, err)
		}
	}
	if _, err := calendar.NewEventVersion(strings.Repeat("v", 4096)); err != nil {
		t.Errorf("4096-byte version rejected: %v", err)
	}
	if _, err := calendar.NewEventVersion(" W/\"etag\" "); err != nil {
		t.Errorf("version with spaces and quotes rejected: %v", err)
	}
}

func TestVersionedEventRequiresATimedOccurrence(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetTime(timePatch(date(t, 2030, time.January, 8).MidnightUTC(), date(t, 2030, time.January, 9).MidnightUTC(), true))
	allDay, err := patch.NewOccurrence(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewVersionedEvent(allDay, version(t, "version-1")); !errors.Is(err, calendar.ErrInvalidVersionedEvent) {
		t.Errorf("all-day versioned event error = %v", err)
	}
}

func TestUpdateDraftRejectsInvalidSubjectsAndTimes(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		subject    string
		start, end time.Time
	}{
		"control character": {"Planning\tmeeting", timestamp(9), timestamp(10)},
		"blank subject":     {" \n ", timestamp(9), timestamp(10)},
		"reversed range":    {"Planning", timestamp(10), timestamp(9)},
		"empty range":       {"Planning", timestamp(9), timestamp(9)},
		"non-UTC endpoint":  {"Planning", timestamp(9).In(time.FixedZone("plus", 3600)), timestamp(10)},
	}
	for name, tc := range cases {
		if _, err := calendar.NewTimedEventUpdateDraft(tc.subject, tc.start, tc.end); !errors.Is(err, calendar.ErrInvalidEventUpdateDraft) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	draft := updateDraft(t, "  Planning  ", timestamp(9), timestamp(10))
	if draft.Subject() != "Planning" {
		t.Errorf("Subject() = %q", draft.Subject())
	}
}

func TestUpdateRequiresAChangedSubjectOrTimedRange(t *testing.T) {
	t.Parallel()
	unchanged := updateDraft(t, " Planning ", timestamp(9), timestamp(10))
	if _, err := calendar.NewEventUpdate(versionedPlanning(t), unchanged); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("unchanged update error = %v", err)
	}
	for _, draft := range []calendar.EventUpdateDraft{
		updateDraft(t, "Replanning", timestamp(9), timestamp(10)),
		updateDraft(t, "Planning", timestamp(9), timestamp(11)),
	} {
		if _, err := calendar.NewEventUpdate(versionedPlanning(t), draft); err != nil {
			t.Errorf("changed update error = %v", err)
		}
	}
}

func TestUpdateWithoutCapturedSubjectCountsAsAChange(t *testing.T) {
	t.Parallel()
	var patch calendar.OccurrencePatch
	patch.SetTime(timePatch(timestamp(9), timestamp(10), false))
	untitled, err := patch.NewOccurrence(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-event"))
	if err != nil {
		t.Fatal(err)
	}
	source, err := calendar.NewVersionedEvent(untitled, version(t, "version-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewEventUpdate(source, updateDraft(t, "Planning", timestamp(9), timestamp(10))); err != nil {
		t.Errorf("adding a subject was not a change: %v", err)
	}
}

func TestVersionedEventPreservesIdentityAndVersionInAnUpdate(t *testing.T) {
	t.Parallel()
	update := eventUpdate(t)
	if update.Source().Occurrence().ID() != eventID(t, "synthetic-event") {
		t.Error("update lost the event ID")
	}
	if update.Source().Version().Value() != "version-1" {
		t.Errorf("version = %q", update.Source().Version().Value())
	}
	if update.Draft().Subject() != "Updated planning" {
		t.Errorf("draft subject = %q", update.Draft().Subject())
	}
	for _, value := range []any{update, update.Source(), update.Draft()} {
		redacttest.AssertHides(t, value, "Planning", "planning", "version-1", "synthetic", "2030")
	}
}

func TestConfirmation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		reference calendar.ViewReference
		id        string
		subject   string
		start     time.Time
		end       time.Time
		want      bool
	}{
		{"different account", viewForAccount(t, "synthetic-other-account"), "synthetic-event", "Updated planning", timestamp(11), timestamp(12), false},
		{"different view range", viewWithShiftedRange(t), "synthetic-event", "Updated planning", timestamp(11), timestamp(12), false},
		{"different event ID", viewForAccount(t, "synthetic-account"), "synthetic-other-event", "Updated planning", timestamp(11), timestamp(12), false},
		{"different subject", viewForAccount(t, "synthetic-account"), "synthetic-event", "Different planning", timestamp(11), timestamp(12), false},
		{"different time range", viewForAccount(t, "synthetic-account"), "synthetic-event", "Updated planning", timestamp(9), timestamp(10), false},
		{"same event and requested values", viewForAccount(t, "synthetic-account"), "synthetic-event", "Updated planning", timestamp(11), timestamp(12), true},
	}
	update := eventUpdate(t)
	for _, tc := range cases {
		event := timedOccurrence(t, tc.reference, tc.id, tc.subject, tc.start, tc.end)
		if got := update.Confirms(event); got != tc.want {
			t.Errorf("%s: Confirms() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
