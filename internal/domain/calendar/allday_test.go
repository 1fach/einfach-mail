package calendar_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
)

func someSubject(value string) shared.Option[string] { return shared.Some(value) }

func allDayDraft(t *testing.T, subject string, start, endExclusive calendar.Date) calendar.EventDraft {
	t.Helper()
	draft, err := calendar.NewAllDayEventDraft(subject, start, endExclusive)
	if err != nil {
		t.Fatalf("synthetic all-day draft: %v", err)
	}
	return draft
}

func allDayOccurrence(t *testing.T, start, endExclusive calendar.Date) calendar.Occurrence {
	t.Helper()
	var patch calendar.OccurrencePatch
	patch.SetSubject(someSubject("Synthetic offsite"))
	patch.SetTime(timePatch(start.MidnightUTC(), endExclusive.MidnightUTC(), true))
	return newOccurrence(t, patch)
}

func TestAllDayEventDraftKeepsDatesWithoutAnyZoneConversion(t *testing.T) {
	t.Parallel()
	start, endExclusive := date(t, 2030, time.January, 8), date(t, 2030, time.January, 10)
	draft := allDayDraft(t, "  Offsite  ", start, endExclusive)

	if draft.Subject() != "Offsite" {
		t.Errorf("Subject() = %q, want trimmed subject", draft.Subject())
	}
	gotStart, gotEnd, ok := draft.Time().AllDay()
	if !ok || gotStart != start || gotEnd != endExclusive {
		t.Errorf("Time().AllDay() = (%v, %v, %v), want (%v, %v, true)", gotStart, gotEnd, ok, start, endExclusive)
	}
	if draft.LocalStart().Date() != start || draft.LocalEnd().Date() != endExclusive {
		t.Errorf("local dates = %v..%v", draft.LocalStart().Date(), draft.LocalEnd().Date())
	}
	if draft.LocalStart().AssumeUTC() != start.MidnightUTC() || draft.LocalEnd().AssumeUTC() != endExclusive.MidnightUTC() {
		t.Errorf("local values must be date midnights: %v..%v", draft.LocalStart(), draft.LocalEnd())
	}
	if draft.TimeZone().Value() != "UTC" {
		t.Errorf("TimeZone() = %q, want UTC, the zone all-day midnights are written in", draft.TimeZone().Value())
	}
}

func TestAllDayEventDraftRejectsInvalidSubjectsAndDates(t *testing.T) {
	t.Parallel()
	start := date(t, 2030, time.January, 8)
	for name, tc := range map[string]struct {
		subject string
		start   calendar.Date
		end     calendar.Date
	}{
		"blank subject":    {" \t ", start, date(t, 2030, time.January, 9)},
		"control in title": {"Off\nsite", start, date(t, 2030, time.January, 9)},
		"empty range":      {"Offsite", start, start},
		"reversed range":   {"Offsite", start, date(t, 2030, time.January, 7)},
	} {
		if _, err := calendar.NewAllDayEventDraft(tc.subject, tc.start, tc.end); !errors.Is(err, calendar.ErrInvalidEventDraft) {
			t.Errorf("%s: error = %v, want ErrInvalidEventDraft", name, err)
		}
	}
}

func TestAllDayCreationMustFitTheViewByDateAtAnyZoneOffset(t *testing.T) {
	t.Parallel()
	for _, offsetHours := range []int{-8, 0, 9} {
		view := weekView(t, offsetHours)
		for name, tc := range map[string]struct {
			start, end calendar.Date
			fits       bool
		}{
			"first day":                        {date(t, 2030, time.January, 7), date(t, 2030, time.January, 8), true},
			"last day ends on exclusive bound": {date(t, 2030, time.January, 13), date(t, 2030, time.January, 14), true},
			"whole week":                       {date(t, 2030, time.January, 7), date(t, 2030, time.January, 14), true},
			"starts before the week":           {date(t, 2030, time.January, 6), date(t, 2030, time.January, 8), false},
			"ends after the week":              {date(t, 2030, time.January, 13), date(t, 2030, time.January, 15), false},
		} {
			_, err := calendar.NewEventCreation(view, allDayDraft(t, "Offsite", tc.start, tc.end))
			if tc.fits && err != nil {
				t.Errorf("offset %d, %s: unexpected error %v", offsetHours, name, err)
			}
			if !tc.fits && !errors.Is(err, calendar.ErrInvalidEventCreation) {
				t.Errorf("offset %d, %s: error = %v, want ErrInvalidEventCreation", offsetHours, name, err)
			}
		}
	}
}

func TestVersionedEventAcceptsAnAllDayOccurrence(t *testing.T) {
	t.Parallel()
	allDay := allDayOccurrence(t, date(t, 2026, time.October, 27), date(t, 2026, time.October, 28))
	versioned, err := calendar.NewVersionedEvent(allDay, version(t, "version-1"))
	if err != nil {
		t.Fatalf("NewVersionedEvent(all-day) error = %v", err)
	}
	if !versioned.Occurrence().Time().IsAllDay() {
		t.Error("versioned occurrence lost its all-day shape")
	}
}

func TestAllDayUpdateDraftRejectsInvalidSubjectsAndDates(t *testing.T) {
	t.Parallel()
	start := date(t, 2030, time.January, 8)
	for name, tc := range map[string]struct {
		subject string
		end     calendar.Date
	}{
		"blank subject":  {"  ", date(t, 2030, time.January, 9)},
		"control":        {"Off\x00site", date(t, 2030, time.January, 9)},
		"empty range":    {"Offsite", start},
		"reversed range": {"Offsite", date(t, 2030, time.January, 7)},
	} {
		if _, err := calendar.NewAllDayEventUpdateDraft(tc.subject, start, tc.end); !errors.Is(err, calendar.ErrInvalidEventUpdateDraft) {
			t.Errorf("%s: error = %v, want ErrInvalidEventUpdateDraft", name, err)
		}
	}
}

func TestEventUpdateBetweenTimedAndAllDayIsAChange(t *testing.T) {
	t.Parallel()
	day, next := date(t, 2026, time.October, 27), date(t, 2026, time.October, 28)

	var timedPatch calendar.OccurrencePatch
	timedPatch.SetSubject(someSubject("Synthetic offsite"))
	timedPatch.SetTime(timePatch(day.MidnightUTC(), day.MidnightUTC().Add(24*time.Hour), false))
	timed, err := calendar.NewVersionedEvent(newOccurrence(t, timedPatch), version(t, "v1"))
	if err != nil {
		t.Fatal(err)
	}
	// A timed event spanning exactly one UTC day is not the same value as the
	// all-day event on that date.
	toAllDay, err := calendar.NewAllDayEventUpdateDraft("Synthetic offsite", day, next)
	if err != nil {
		t.Fatal(err)
	}
	update, err := calendar.NewEventUpdate(timed, toAllDay)
	if err != nil {
		t.Fatalf("timed to all-day update error = %v, want a change", err)
	}
	if update.Confirms(newOccurrence(t, timedPatch)) {
		t.Error("the unchanged timed event must not confirm an all-day update")
	}
	if !update.Confirms(allDayOccurrence(t, day, next)) {
		t.Error("the all-day event on the requested dates must confirm the update")
	}

	allDay, err := calendar.NewVersionedEvent(allDayOccurrence(t, day, next), version(t, "v2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewEventUpdate(allDay, toAllDay); !errors.Is(err, calendar.ErrNoEventChanges) {
		t.Errorf("same all-day dates error = %v, want ErrNoEventChanges", err)
	}
	moved, err := calendar.NewAllDayEventUpdateDraft("Synthetic offsite", day, date(t, 2026, time.October, 29))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewEventUpdate(allDay, moved); err != nil {
		t.Errorf("changed all-day dates error = %v", err)
	}
	backToTimed, err := calendar.NewTimedEventUpdateDraft("Synthetic offsite", day.MidnightUTC().Add(9*time.Hour), day.MidnightUTC().Add(10*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := calendar.NewEventUpdate(allDay, backToTimed); err != nil {
		t.Errorf("all-day to timed update error = %v, want a change", err)
	}
}
