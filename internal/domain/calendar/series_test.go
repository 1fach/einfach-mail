package calendar_test

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/shared"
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
