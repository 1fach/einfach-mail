package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

// allDayEvent returns a synthetic all-day event on the view's second day.
func (f *calendarFixture) allDayEvent() domaincalendar.Occurrence {
	day := domaincalendar.DateOf(f.view.Range().Start().AddDate(0, 0, 1))
	return applicationtest.AllDayOccurrence(f.view, "all-day", "Synthetic offsite", day, domaincalendar.DateOf(day.MidnightUTC().AddDate(0, 0, 1)))
}

func (f *calendarFixture) allDayUpdateOf(source domaincalendar.VersionedEvent, subject string) domaincalendar.EventUpdate {
	start, _, _ := source.Occurrence().Time().AllDay()
	moved := domaincalendar.DateOf(start.MidnightUTC().AddDate(0, 0, 2))
	draft := applicationtest.Must(domaincalendar.NewAllDayEventUpdateDraft(subject, start, moved))
	return applicationtest.Must(domaincalendar.NewEventUpdate(source, draft))
}

func TestCreateAllDayEventSendsOneMarkedRequestAndCachesIt(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := applicationtest.AllDayCreation(f.view, "Synthetic offsite")
	markedAtDispatch := false
	f.provider.CreateFn = func(sent domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		_, markedAtDispatch = f.cache.Pending()
		return applicationtest.CreatedOccurrence(sent, "created"), nil
	}
	outcome, err := f.workflow.CreateEvent(context.Background(), creation)
	if err != nil || outcome.Kind != appcalendar.CreationCached {
		t.Fatalf("CreateEvent() = (%v, %v), want cached", outcome.Kind, err)
	}
	if !markedAtDispatch {
		t.Fatal("creation marker was not committed before dispatch")
	}
	if !outcome.Event.Time().IsAllDay() || f.provider.Count("CreateEvent") != 1 {
		t.Fatalf("event all-day = %v, CreateEvent calls = %d", outcome.Event.Time().IsAllDay(), f.provider.Count("CreateEvent"))
	}
}

func TestUnknownAllDayCreationIsRecoveredNotResent(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := applicationtest.AllDayCreation(f.view, "Synthetic offsite")
	f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventCreationOutcomeUnknown
	}
	if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrEventCreationOutcomeUnknown) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	if _, found := f.cache.Pending(); !found {
		t.Fatal("an uncertain all-day creation must keep its marker")
	}
	outcome, err := f.workflow.RecoverEventCreation(context.Background(), creation)
	if err != nil || outcome.Kind != appcalendar.CreationCached || !outcome.Event.Time().IsAllDay() {
		t.Fatalf("RecoverEventCreation() = (%+v, %v)", outcome, err)
	}
	if f.provider.Count("CreateEvent") != 1 {
		t.Fatalf("CreateEvent calls = %d, an uncertain write must not be replayed", f.provider.Count("CreateEvent"))
	}
}

func TestAllDayWritesNeedTheAllDayCapabilityAndDispatchNothingWithoutIt(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()

	timedSource := applicationtest.Versioned(f.event(t))
	allDaySource := applicationtest.Versioned(f.allDayEvent())
	start := f.view.Range().Start().Add(34 * time.Hour)
	toAllDay := applicationtest.Must(domaincalendar.NewAllDayEventUpdateDraft(
		"Synthetic event", domaincalendar.DateOf(start), domaincalendar.DateOf(start.AddDate(0, 0, 1))))
	timedToAllDay := applicationtest.Must(domaincalendar.NewEventUpdate(timedSource, toAllDay))

	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.AllDayCreation(f.view, "New")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("all-day CreateEvent() error = %v", err)
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), timedToAllDay); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("timed to all-day UpdateEvent() error = %v", err)
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), f.allDayUpdateOf(allDaySource, "Moved")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("all-day UpdateEvent() error = %v", err)
	}
	if _, found := f.cache.Pending(); found || f.cache.Marked(f.view) || f.writes() != 0 {
		t.Fatal("an unsupported all-day write left a marker or reached the provider")
	}

	// Timed writes stay available without the all-day capability.
	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "Timed")); err != nil {
		t.Fatalf("timed CreateEvent() error = %v", err)
	}
}

func TestAllDayUpdateKeepsTheMarkerAndIsNeverRetriedWhenUncertain(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	source := applicationtest.Versioned(f.allDayEvent())
	markedAtDispatch := false
	f.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		markedAtDispatch = f.cache.Marked(f.view)
		return domaincalendar.Occurrence{}, appcalendar.ErrUpdateOutcomeUnknown
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), f.allDayUpdateOf(source, "Moved")); !errors.Is(err, appcalendar.ErrUpdateOutcomeUnknown) {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if !markedAtDispatch || !f.cache.Marked(f.view) {
		t.Fatalf("marker at dispatch = %v, after = %v; both must hold", markedAtDispatch, f.cache.Marked(f.view))
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), f.allDayUpdateOf(source, "Again")); !errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired) || f.provider.Count("UpdateEvent") != 1 {
		t.Fatalf("retry error = %v; an uncertain all-day update must not be retried", err)
	}
}

func TestUpdateConvertsTimedToAllDayAndAcceptsOnlyTheRequestedShape(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	timed := f.event(t)
	timedStart, _, _ := timed.Time().Timed()
	day := domaincalendar.DateOf(timedStart)
	toAllDay := applicationtest.Must(domaincalendar.NewAllDayEventUpdateDraft(
		"Synthetic event", day, domaincalendar.DateOf(day.MidnightUTC().AddDate(0, 0, 1))))
	update := applicationtest.Must(domaincalendar.NewEventUpdate(applicationtest.Versioned(timed), toAllDay))

	outcome, err := f.workflow.UpdateEvent(context.Background(), update)
	if err != nil || outcome.CacheErr != nil || !outcome.Event.Time().IsAllDay() {
		t.Fatalf("UpdateEvent() = (%+v, %v), want an all-day event", outcome, err)
	}

	g := newCalendarFixture(t).synced(t)
	g.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		return g.event(t), nil // the server still reports the timed event
	}
	_, err = g.workflow.UpdateEvent(context.Background(), applicationtest.Must(domaincalendar.NewEventUpdate(applicationtest.Versioned(g.event(t)), toAllDay)))
	if !errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation) {
		t.Fatalf("UpdateEvent() error = %v, want ErrInvalidUpdateConfirmation", err)
	}
}
