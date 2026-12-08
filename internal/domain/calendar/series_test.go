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

func seriesTemplate(t *testing.T, subject string, allDay bool) calendar.SeriesTemplate {
	t.Helper()
	var patch calendar.SeriesTemplatePatch
	patch.SetSubject(shared.Some(subject))
	patch.SetLocation(shared.Some("Room A"))
	patch.SetIsAllDay(allDay)
	patch.SetOriginalStartTimeZone(shared.Some("Europe/Berlin"))
	patch.SetOriginalEndTimeZone(shared.Some("Europe/Berlin"))
	template, err := patch.NewTemplate()
	if err != nil {
		t.Fatalf("NewTemplate: %v", err)
	}
	return template
}

func seriesInstance(t *testing.T, master string, start, end time.Time) calendar.SeriesInstance {
	t.Helper()
	instance, err := calendar.NewSeriesInstance(eventID(t, master), start, end)
	if err != nil {
		t.Fatalf("NewSeriesInstance: %v", err)
	}
	return instance
}

func TestSeriesTemplateInstanceInheritsMasterFields(t *testing.T) {
	t.Parallel()

	reference := epochReference(t)
	start := epoch.Add(9 * time.Hour)
	template := seriesTemplate(t, "Weekly sync", false)

	occurrence, err := template.Instance(reference, eventID(t, "occ-1"), seriesInstance(t, "master-1", start, start.Add(30*time.Minute)))
	if err != nil {
		t.Fatalf("Instance: %v", err)
	}

	if subject, _ := occurrence.Subject().Get(); subject != "Weekly sync" {
		t.Fatalf("subject = %q, want series subject", subject)
	}
	if location, _ := occurrence.Location().Get(); location != "Room A" {
		t.Fatalf("location = %q, want series location", location)
	}
	if zone, _ := occurrence.OriginalStartTimeZone().Get(); zone != "Europe/Berlin" {
		t.Fatalf("original start zone = %q, want series zone", zone)
	}
	gotStart, gotEnd, timed := occurrence.Time().Timed()
	if !timed || !gotStart.Equal(start) || !gotEnd.Equal(start.Add(30*time.Minute)) {
		t.Fatalf("time = %v, want the Graph-supplied instants", occurrence.Time())
	}
}

func TestSeriesTemplateAllDayInstance(t *testing.T) {
	t.Parallel()

	reference := epochReference(t)
	template := seriesTemplate(t, "Company holiday", true)
	midnight := epoch

	occurrence, err := template.Instance(
		reference,
		eventID(t, "occ-1"),
		seriesInstance(t, "master-1", midnight, midnight.Add(24*time.Hour)),
	)
	if err != nil {
		t.Fatalf("Instance: %v", err)
	}
	if !occurrence.Time().IsAllDay() {
		t.Fatal("instance of an all-day series must be all-day")
	}

	_, err = template.Instance(
		reference,
		eventID(t, "occ-2"),
		seriesInstance(t, "master-1", midnight.Add(time.Hour), midnight.Add(25*time.Hour)),
	)
	if !errors.Is(err, calendar.ErrInvalidOccurrenceTime) {
		t.Fatalf("non-midnight all-day instance error = %v, want ErrInvalidOccurrenceTime", err)
	}
}

func TestSeriesTemplatePatch(t *testing.T) {
	t.Parallel()

	template := seriesTemplate(t, "Weekly sync", false)
	var rename calendar.SeriesTemplatePatch
	rename.SetSubject(shared.Some("Weekly planning"))
	rename.ApplyTo(&template)

	if subject, _ := template.Subject().Get(); subject != "Weekly planning" {
		t.Fatalf("subject = %q, want renamed", subject)
	}
	if location, _ := template.Location().Get(); location != "Room A" {
		t.Fatalf("location = %q, want unchanged", location)
	}
	if template.IsAllDay() {
		t.Fatal("all-day flag changed by a rename")
	}

	var incomplete calendar.SeriesTemplatePatch
	incomplete.SetSubject(shared.Some("No all-day flag"))
	if _, err := incomplete.NewTemplate(); !errors.Is(err, calendar.ErrIncompleteSeriesTemplate) {
		t.Fatalf("NewTemplate without all-day flag error = %v, want ErrIncompleteSeriesTemplate", err)
	}
}

func TestSeriesChangesAreNotPlainUpserts(t *testing.T) {
	t.Parallel()

	var patch calendar.SeriesTemplatePatch
	patch.SetIsAllDay(false)
	master := calendar.NewSeriesMasterChange(eventID(t, "master-1"), patch)
	instance := calendar.NewSeriesInstanceChange(
		eventID(t, "occ-1"),
		seriesInstance(t, "master-1", epoch.Add(time.Hour), epoch.Add(2*time.Hour)),
	)

	for name, change := range map[string]calendar.DeltaChange{"master": master, "instance": instance} {
		if _, ok := change.Upsert(); ok {
			t.Errorf("%s change reports a plain upsert", name)
		}
		if change.IsRemoved() {
			t.Errorf("%s change reports removal", name)
		}
	}
	if _, ok := master.SeriesMaster(); !ok {
		t.Error("master change does not expose its template patch")
	}
	if got, ok := instance.SeriesInstance(); !ok || got.MasterID().Value() != "master-1" {
		t.Error("instance change does not expose its series instance")
	}
}

func TestOccurrenceSeriesMembership(t *testing.T) {
	t.Parallel()
	view := viewForAccount(t, "synthetic-account")
	single := timedOccurrence(t, view, "synthetic-event", "Planning", timestamp(9), timestamp(10))
	if single.Kind() != calendar.OccurrenceSingle || single.IsRecurring() || single.SeriesMasterID().IsSome() {
		t.Fatal("a new occurrence must be a single event")
	}

	masterID := eventID(t, "synthetic-master")
	instance, err := seriesTemplate(t, "Standup", false).Instance(view, eventID(t, "synthetic-instance"),
		seriesInstance(t, "synthetic-master", timestamp(9), timestamp(10)))
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := instance.SeriesMasterID().Get(); instance.Kind() != calendar.OccurrenceSeriesInstance || !instance.IsRecurring() || !ok || got != masterID {
		t.Errorf("instance kind = %v, master = %v", instance.Kind(), got)
	}

	var patch calendar.OccurrencePatch
	patch.SetSeriesException(masterID)
	if err := patch.ApplyTo(&instance); err != nil {
		t.Fatal(err)
	}
	if instance.Kind() != calendar.OccurrenceSeriesException {
		t.Errorf("kind after an exception patch = %v", instance.Kind())
	}
	patch.ClearSeriesMembership()
	if err := patch.ApplyTo(&instance); err != nil || instance.IsRecurring() || instance.SeriesMasterID().IsSome() {
		t.Errorf("cleared membership: recurring = %v, error = %v", instance.IsRecurring(), err)
	}
	var untouched calendar.OccurrencePatch
	untouched.SetSubject(shared.Some("Renamed"))
	recurring, _ := single.WithSeriesMembership(calendar.OccurrenceSeriesInstance, shared.Some(masterID))
	if err := untouched.ApplyTo(&recurring); err != nil || recurring.Kind() != calendar.OccurrenceSeriesInstance {
		t.Errorf("a patch without membership changed the kind to %v (%v)", recurring.Kind(), err)
	}
}

func TestOccurrenceWithSeriesMembershipRejectsMismatches(t *testing.T) {
	t.Parallel()
	single := timedOccurrence(t, viewForAccount(t, "synthetic-account"), "synthetic-event", "Planning", timestamp(9), timestamp(10))
	masterID := shared.Some(eventID(t, "synthetic-master"))
	for name, test := range map[string]struct {
		kind     calendar.OccurrenceKind
		masterID shared.Option[shared.EventID]
	}{
		"single with a master":       {calendar.OccurrenceSingle, masterID},
		"instance without a master":  {calendar.OccurrenceSeriesInstance, shared.None[shared.EventID]()},
		"exception without a master": {calendar.OccurrenceSeriesException, shared.None[shared.EventID]()},
		"unknown kind":               {calendar.OccurrenceKind(9), masterID},
	} {
		if _, err := single.WithSeriesMembership(test.kind, test.masterID); !errors.Is(err, calendar.ErrInvalidSeriesMembership) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if _, err := single.WithSeriesMembership(calendar.OccurrenceSeriesException, masterID); err != nil {
		t.Errorf("valid exception: %v", err)
	}
}

func TestSeriesMembershipIsRedactedInFormatting(t *testing.T) {
	t.Parallel()
	masterID := eventID(t, "synthetic-master")
	var patch calendar.OccurrencePatch
	patch.SetSeriesInstance(masterID)
	occurrence, err := patch.NewOccurrence(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-event"))
	if err == nil {
		t.Fatalf("a patch without time created %v", occurrence)
	}
	instance, _ := seriesTemplate(t, "Standup", false).Instance(viewForAccount(t, "synthetic-account"), eventID(t, "synthetic-instance"),
		seriesInstance(t, "synthetic-master", timestamp(9), timestamp(10)))
	redacttest.AssertHides(t, instance, "synthetic-master")
	redacttest.AssertHides(t, patch, "synthetic-master")
	if got := instance.String(); !strings.Contains(got, "series_master_id: Some(<redacted>)") {
		t.Errorf("String() = %q", got)
	}
	if got := patch.String(); !strings.Contains(got, "series_master_id: Some(<redacted>)") {
		t.Errorf("patch String() = %q", got)
	}
}
