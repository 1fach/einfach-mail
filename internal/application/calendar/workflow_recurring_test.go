package calendar_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *calendarFixture) master(t *testing.T) domaincalendar.VersionedSeriesMaster {
	t.Helper()
	return applicationtest.VersionedSeriesMaster(
		applicationtest.SeriesMaster(f.view, applicationtest.Must(domainshared.NewEventID("series-existing")), "Synthetic series"))
}

func (f *calendarFixture) instance(t *testing.T) domaincalendar.Occurrence {
	t.Helper()
	masterID := f.master(t).Master().ID()
	start := f.view.Range().Start().AddDate(0, 0, 1).Add(9 * time.Hour)
	event := applicationtest.Occurrence(f.view, "instance", "Synthetic series", start, start.Add(time.Hour))
	return applicationtest.Must(event.WithSeriesMembership(domaincalendar.OccurrenceSeriesInstance, domainshared.Some(masterID)))
}

func TestCreateRecurringEventStoresNoOccurrenceAndAsksForASync(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := applicationtest.RecurringCreation(f.view, "Standup")
	stagedAtDispatch := false
	f.provider.CreateRecurringFn = func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
		_, stagedAtDispatch = f.cache.Pending()
		return applicationtest.CreatedSeriesMaster(creation, "new"), nil
	}
	outcome, err := f.workflow.CreateEvent(context.Background(), creation)
	if err != nil || outcome.Kind != appcalendar.CreationCached || outcome.CacheErr != nil {
		t.Fatalf("CreateEvent() = %+v, %v", outcome, err)
	}
	if _, ok := outcome.SeriesMaster.Get(); !ok || !outcome.NeedsSync {
		t.Errorf("series master present = %t, needs sync = %t", ok, outcome.NeedsSync)
	}
	if !stagedAtDispatch {
		t.Error("the creation marker was not durable before dispatch")
	}
	if _, found := f.cache.Pending(); found {
		t.Error("a confirmed creation kept its marker")
	}
	if !f.cache.Marked(f.view) {
		t.Error("the view was not marked for a sync")
	}
	if f.provider.Count("CreateRecurringEvent") != 1 || f.provider.Count("CreateEvent") != 0 {
		t.Errorf("CreateRecurringEvent = %d, CreateEvent = %d", f.provider.Count("CreateRecurringEvent"), f.provider.Count("CreateEvent"))
	}
	if snapshot, _ := f.workflow.LoadCachedView(context.Background(), f.view); len(snapshot.Events) != 0 {
		t.Errorf("the creation stored %d events; occurrences must come from a sync", len(snapshot.Events))
	}
}

func TestCreateRecurringEventNeedsTheRecurringCapability(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
	_, err := f.workflow.CreateEvent(context.Background(), applicationtest.RecurringCreation(f.view, "Standup"))
	if !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	if _, found := f.cache.Pending(); found || f.provider.Count("CreateRecurringEvent") != 0 {
		t.Fatal("an unsupported recurring creation staged a marker or reached the provider")
	}
}

func TestCreateRecurringEventOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("a master with another recurrence is not a confirmation", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		creation := applicationtest.RecurringCreation(f.view, "Standup")
		other := applicationtest.CreatedSeriesMaster(creation, "x")
		f.provider.CreateRecurringFn = func(domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			pattern := applicationtest.Must(domaincalendar.NewDailyRecurrencePattern(3))
			recurrence := applicationtest.Must(domaincalendar.NewRecurrence(pattern, other.Recurrence().Range()))
			return applicationtest.Must(domaincalendar.NewSeriesMaster(domaincalendar.SeriesMasterInput{
				Reference: other.Reference(), ID: other.ID(), Subject: other.Subject(), Time: other.Time(), Recurrence: recurrence,
			})), nil
		}
		if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrInvalidConfirmation) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if _, found := f.cache.Pending(); !found {
			t.Error("an unconfirmed creation dropped its marker")
		}
	})
	t.Run("a master in the same zone under its Windows name is a confirmation", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		creation := applicationtest.RecurringCreation(f.view, "Standup")
		f.provider.CreateRecurringFn = func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			return applicationtest.WithRecurrenceZone(applicationtest.CreatedSeriesMaster(creation, "new"), "Coordinated Universal Time"), nil
		}
		outcome, err := f.workflow.CreateEvent(context.Background(), creation)
		if err != nil || outcome.Kind != appcalendar.CreationCached {
			t.Fatalf("CreateEvent() = %+v, %v", outcome, err)
		}
	})
	t.Run("a master in another zone is not a confirmation", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateRecurringFn = func(creation domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			return applicationtest.WithRecurrenceZone(applicationtest.CreatedSeriesMaster(creation, "new"), "W. Europe Standard Time"), nil
		}
		if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.RecurringCreation(f.view, "Standup")); !errors.Is(err, appcalendar.ErrInvalidConfirmation) {
			t.Fatalf("CreateEvent() error = %v, want ErrInvalidConfirmation", err)
		}
	})
	t.Run("a cache failure keeps the marker", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.cache.Fail("CommitRecurringEventCreation", appshared.ErrCacheUnavailable)
		outcome, err := f.workflow.CreateEvent(context.Background(), applicationtest.RecurringCreation(f.view, "Standup"))
		if err != nil || outcome.Kind != appcalendar.CreationConfirmedButNotCached || !errors.Is(outcome.CacheErr, appshared.ErrCacheUnavailable) {
			t.Fatalf("CreateEvent() = %+v, %v", outcome, err)
		}
		if _, found := f.cache.Pending(); !found {
			t.Error("the marker must stay until the cache confirms the creation")
		}
	})
	t.Run("a rejection removes the marker", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateRecurringFn = func(domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			return domaincalendar.SeriesMaster{}, appcalendar.ErrEventCreationRejected
		}
		outcome, err := f.workflow.CreateEvent(context.Background(), applicationtest.RecurringCreation(f.view, "Standup"))
		if err != nil || outcome.Kind != appcalendar.CreationRejected {
			t.Fatalf("CreateEvent() = %+v, %v", outcome, err)
		}
		if _, found := f.cache.Pending(); found {
			t.Error("a rejected creation kept its marker")
		}
	})
	t.Run("an unknown outcome keeps the marker and is not retried", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateRecurringFn = func(domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
			return domaincalendar.SeriesMaster{}, appcalendar.ErrCreationOutcomeUnknown
		}
		creation := applicationtest.RecurringCreation(f.view, "Standup")
		if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if _, found := f.cache.Pending(); !found || f.provider.Count("CreateRecurringEvent") != 1 {
			t.Fatal("an uncertain creation lost its marker")
		}
		f.provider.CreateRecurringFn = nil
		outcome, err := f.workflow.RecoverEventCreation(context.Background(), creation)
		if err != nil || outcome.Kind != appcalendar.CreationCached {
			t.Fatalf("RecoverEventCreation() = %+v, %v", outcome, err)
		}
		if f.provider.Count("CreateRecurringEvent") != 1 || f.provider.Count("RecoverRecurringEventCreation") != 1 {
			t.Errorf("recovery created %d times and recovered %d times",
				f.provider.Count("CreateRecurringEvent"), f.provider.Count("RecoverRecurringEventCreation"))
		}
	})
}

func TestUpdateSeriesMasterMarkerRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantMarker bool
	}{
		{"confirmed", nil, false},
		{"rejected", appcalendar.ErrEventUpdateRejected, false},
		{"changed", appcalendar.ErrEventChanged, true},
		{"unknown", appcalendar.ErrUpdateOutcomeUnknown, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newCalendarFixture(t).synced(t)
			markedAtDispatch := false
			f.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
				markedAtDispatch = f.cache.Marked(f.view)
				if test.err != nil {
					return domaincalendar.SeriesMaster{}, test.err
				}
				return applicationtest.UpdatedSeriesMaster(update), nil
			}
			outcome, err := f.workflow.UpdateSeriesMaster(context.Background(), applicationtest.SeriesMasterUpdate(f.master(t), "Renamed"))
			if !errors.Is(err, test.err) || (test.err == nil) != (err == nil) {
				t.Fatalf("UpdateSeriesMaster() error = %v, want %v", err, test.err)
			}
			if !markedAtDispatch || f.cache.Marked(f.view) != test.wantMarker {
				t.Fatalf("marked at dispatch = %t, after = %t, want after %t", markedAtDispatch, f.cache.Marked(f.view), test.wantMarker)
			}
			if err == nil && (outcome.NeedsSync || outcome.CacheErr != nil || outcome.Master.Subject() != "Renamed") {
				t.Errorf("a template update returned %+v", outcome)
			}
		})
	}
}

func TestUpdateSeriesMasterScheduleChangeKeepsTheSyncMarker(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	source := f.master(t)
	start, end, _ := source.Master().Time().Timed()
	draft := applicationtest.Must(domaincalendar.NewTimedSeriesMasterUpdateDraft(domaincalendar.TimedSeriesMasterUpdateInput{
		Subject:    source.Master().Subject(),
		LocalStart: applicationtest.Must(domaincalendar.NewLocalDateTime(source.Master().Recurrence().Range().StartDate(), 11, 0, 0)),
		LocalEnd:   applicationtest.Must(domaincalendar.NewLocalDateTime(source.Master().Recurrence().Range().StartDate(), 12, 0, 0)),
		TimeZone:   "UTC",
		Start:      start.Add(2 * time.Hour),
		End:        end.Add(2 * time.Hour),
		Recurrence: source.Master().Recurrence(),
	}))
	update := applicationtest.Must(domaincalendar.NewSeriesMasterUpdate(source, draft))
	outcome, err := f.workflow.UpdateSeriesMaster(context.Background(), update)
	if err != nil || !outcome.NeedsSync || outcome.CacheErr != nil {
		t.Fatalf("UpdateSeriesMaster() = %+v, %v", outcome, err)
	}
	if !f.cache.Marked(f.view) {
		t.Error("a schedule change cleared the sync marker before the views refreshed")
	}
}

func TestUpdateSeriesMasterRejectsMismatchedConfirmation(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.UpdateSeriesFn = func(domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
		return f.master(t).Master(), nil
	}
	if _, err := f.workflow.UpdateSeriesMaster(context.Background(), applicationtest.SeriesMasterUpdate(f.master(t), "Renamed")); !errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation) {
		t.Fatalf("UpdateSeriesMaster() error = %v", err)
	}
	if !f.cache.Marked(f.view) {
		t.Fatal("an unconfirmed update cleared its marker")
	}
}

func TestDeleteSeriesMasterMarkerRules(t *testing.T) {
	t.Parallel()
	t.Run("confirmed removes the series occurrences", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		other := f.event(t)
		for _, cached := range []domaincalendar.Occurrence{f.instance(t), other} {
			if err := f.cache.CommitEventCreation(context.Background(), applicationtest.Creation(f.view, "x"), cached); err != nil {
				t.Fatal(err)
			}
		}
		outcome, err := f.workflow.DeleteSeriesMaster(context.Background(), f.master(t))
		if err != nil || outcome.CacheErr != nil || f.cache.Marked(f.view) {
			t.Fatalf("DeleteSeriesMaster() = %+v, %v, marker %t", outcome, err, f.cache.Marked(f.view))
		}
		snapshot, _ := f.workflow.LoadCachedView(context.Background(), f.view)
		if len(snapshot.Events) != 1 || snapshot.Events[0].ID() != other.ID() {
			t.Errorf("the cache holds %d events after the series was deleted", len(snapshot.Events))
		}
	})
	t.Run("unknown keeps the marker", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.DeleteSeriesFn = func(domaincalendar.VersionedSeriesMaster) error { return appcalendar.ErrDeleteOutcomeUnknown }
		if _, err := f.workflow.DeleteSeriesMaster(context.Background(), f.master(t)); !errors.Is(err, appcalendar.ErrDeleteOutcomeUnknown) {
			t.Fatalf("DeleteSeriesMaster() error = %v", err)
		}
		if !f.cache.Marked(f.view) {
			t.Fatal("an uncertain delete cleared its marker")
		}
	})
	t.Run("needs the recurring capability", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
		if _, err := f.workflow.DeleteSeriesMaster(context.Background(), f.master(t)); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("DeleteSeriesMaster() error = %v", err)
		}
		if f.provider.Count("DeleteSeriesMaster") != 0 || f.cache.Marked(f.view) {
			t.Fatal("an unsupported series deletion marked the view or reached the provider")
		}
	})
}

func TestLoadVersionedSeriesMasterValidatesIdentityAndCapability(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	masterID := f.master(t).Master().ID()
	if loaded, err := f.workflow.LoadVersionedSeriesMaster(context.Background(), f.view, masterID); err != nil || loaded.Master().ID() != masterID {
		t.Fatalf("LoadVersionedSeriesMaster() error = %v", err)
	}
	f.provider.LoadSeriesFn = func(view domaincalendar.ViewReference, _ domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error) {
		return applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, applicationtest.Must(domainshared.NewEventID("other")), "x")), nil
	}
	if _, err := f.workflow.LoadVersionedSeriesMaster(context.Background(), f.view, masterID); !errors.Is(err, appcalendar.ErrInvalidVersionedEvent) {
		t.Fatalf("LoadVersionedSeriesMaster(other) error = %v", err)
	}
	f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
	if _, err := f.workflow.LoadVersionedSeriesMaster(context.Background(), f.view, masterID); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("LoadVersionedSeriesMaster() without capability error = %v", err)
	}
}

func TestRecurringOccurrenceWritesNeedTheRecurringCapability(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Capabilities = domainaccount.TimedCalendarCapabilities()
	instance := f.instance(t)
	versioned := applicationtest.Versioned(instance)
	if _, err := f.workflow.LoadVersionedEvent(context.Background(), instance); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("LoadVersionedEvent() error = %v", err)
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(versioned, "Moved")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("UpdateEvent() error = %v", err)
	}
	if _, err := f.workflow.DeleteEvent(context.Background(), versioned); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("DeleteEvent() error = %v", err)
	}
	if f.writes() != 0 || f.provider.Count("LoadVersionedEvent") != 0 || f.cache.Marked(f.view) {
		t.Fatal("an unsupported recurring write marked the view or reached the provider")
	}
}

func TestLoadVersionedEventRejectsAChangedSeriesMembership(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	instance := f.instance(t)
	f.provider.LoadFn = func(event domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error) {
		single := applicationtest.Occurrence(f.view, "instance", "x", f.view.Range().Start(), f.view.Range().Start().Add(time.Hour))
		return applicationtest.Versioned(single), nil
	}
	if _, err := f.workflow.LoadVersionedEvent(context.Background(), instance); !errors.Is(err, appcalendar.ErrInvalidVersionedEvent) {
		t.Fatalf("LoadVersionedEvent() error = %v", err)
	}
}

func TestUpdatingARecurringOccurrenceCachesAnException(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	instance := f.instance(t)
	outcome, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(applicationtest.Versioned(instance), "Moved"))
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("UpdateEvent() = %+v, %v", outcome, err)
	}
	if outcome.Event.Kind() != domaincalendar.OccurrenceSeriesException || outcome.Event.SeriesMasterID() != instance.SeriesMasterID() {
		t.Errorf("updated occurrence kind = %v", outcome.Event.Kind())
	}
}

func TestRequiredRecurringActions(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	wantRecurring := func(t *testing.T, name string, actions []domainaccount.CalendarAction, want bool) {
		t.Helper()
		if got := slices.Contains(actions, domainaccount.CalendarActionWriteRecurringEvents); got != want {
			t.Errorf("%s recurring action = %t, want %t", name, got, want)
		}
	}
	wantRecurring(t, "recurring create", appcalendar.RequiredCreateActions(applicationtest.RecurringCreation(f.view, "x")), true)
	wantRecurring(t, "one-off create", appcalendar.RequiredCreateActions(applicationtest.Creation(f.view, "x")), false)
	wantRecurring(t, "occurrence update", appcalendar.RequiredUpdateActions(applicationtest.Update(applicationtest.Versioned(f.instance(t)), "x")), true)
	wantRecurring(t, "one-off update", appcalendar.RequiredUpdateActions(applicationtest.Update(applicationtest.Versioned(f.event(t)), "x")), false)
	series := appcalendar.RequiredSeriesMasterUpdateActions(applicationtest.SeriesMasterUpdate(f.master(t), "x"))
	wantRecurring(t, "series update", series, true)
	if !slices.Contains(series, domainaccount.CalendarActionUpdateEvent) {
		t.Error("a series update must also require the update action")
	}
}

// syncedPeriods syncs a day, a work week, a week, and a month of the fixture's
// account, as browsing every period does.
func (f *calendarFixture) syncedPeriods(t *testing.T) (day, workWeek, week, month domaincalendar.ViewReference) {
	t.Helper()
	utc := func(m time.Month, d int) time.Time { return time.Date(2030, m, d, 0, 0, 0, 0, time.UTC) }
	day = applicationtest.ViewBetween(f.account, utc(1, 9), utc(1, 10))
	workWeek = applicationtest.ViewBetween(f.account, utc(1, 7), utc(1, 12))
	week = applicationtest.ViewBetween(f.account, utc(1, 7), utc(1, 14))
	month = applicationtest.ViewBetween(f.account, utc(1, 1), utc(2, 1))
	for _, view := range []domaincalendar.ViewReference{day, workWeek, week, month} {
		if _, err := f.workflow.SyncView(context.Background(), view); err != nil {
			t.Fatalf("SyncView() error = %v", err)
		}
	}
	return day, workWeek, week, month
}

func (f *calendarFixture) dirtyViews(t *testing.T) []domaincalendar.ViewReference {
	t.Helper()
	views, err := f.cache.CalendarWriteSyncRequiredViews(context.Background(), f.account)
	if err != nil {
		t.Fatalf("CalendarWriteSyncRequiredViews() error = %v", err)
	}
	return views
}

// Creating a series from one period marks every synced period. Syncing only
// that period leaves the others blocking writes; SyncWriteRequiredViews syncs
// them all.
func TestSyncWriteRequiredViewsClearsTheMarkerOfEveryPeriodAfterACreation(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	ctx := context.Background()
	day, workWeek, week, month := f.syncedPeriods(t)
	if _, err := f.workflow.CreateEvent(ctx, applicationtest.RecurringCreation(week, "Standup")); err != nil {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	if got := f.dirtyViews(t); len(got) != 4 {
		t.Fatalf("dirty views after the creation = %d, want 4", len(got))
	}

	if _, err := f.workflow.SyncView(ctx, week); err != nil {
		t.Fatalf("SyncView(week) error = %v", err)
	}
	if blocked, _ := f.cache.AccountHasCalendarWriteSyncRequired(ctx, f.account); !blocked {
		t.Fatal("syncing one period cleared the other periods' markers; the single-view sync contract changed")
	}

	if _, err := f.workflow.SyncWriteRequiredViews(ctx, week); err != nil {
		t.Fatalf("SyncWriteRequiredViews() error = %v", err)
	}
	if blocked, _ := f.cache.AccountHasCalendarWriteSyncRequired(ctx, f.account); blocked {
		t.Fatal("a view is still marked after syncing every marked view")
	}
	for name, view := range map[string]domaincalendar.ViewReference{"day": day, "work week": workWeek, "week": week, "month": month} {
		snapshot, err := f.workflow.LoadCachedView(ctx, view)
		if err != nil || snapshot.WriteReadiness != appshared.CalendarWriteReady {
			t.Errorf("%s readiness = %v, %v; want ready", name, snapshot.WriteReadiness, err)
		}
	}
}

func TestSyncWriteRequiredViewsClearsTheMarkerOfEveryPeriodAfterAScheduleUpdate(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	ctx := context.Background()
	_, _, week, _ := f.syncedPeriods(t)
	master := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(week, applicationtest.Must(domainshared.NewEventID("series-existing")), "Synthetic series"))
	start, end, _ := master.Master().Time().Timed()
	date := domaincalendar.DateOf(start)
	draft := applicationtest.Must(domaincalendar.NewTimedSeriesMasterUpdateDraft(domaincalendar.TimedSeriesMasterUpdateInput{
		Subject:    "Synthetic series",
		LocalStart: applicationtest.Must(domaincalendar.NewLocalDateTime(date, start.Hour()+1, 0, 0)),
		LocalEnd:   applicationtest.Must(domaincalendar.NewLocalDateTime(date, end.Hour()+1, 0, 0)),
		TimeZone:   "UTC",
		Start:      start.Add(time.Hour),
		End:        end.Add(time.Hour),
		Recurrence: master.Master().Recurrence(),
	}))
	update := applicationtest.Must(domaincalendar.NewSeriesMasterUpdate(master, draft))
	f.provider.UpdateSeriesFn = func(update domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
		return applicationtest.UpdatedSeriesMaster(update), nil
	}
	outcome, err := f.workflow.UpdateSeriesMaster(ctx, update)
	if err != nil || !outcome.NeedsSync {
		t.Fatalf("UpdateSeriesMaster() = %+v, %v; want a result that needs a sync", outcome, err)
	}
	if len(f.dirtyViews(t)) == 0 {
		t.Fatal("the schedule update marked no view")
	}
	if _, err := f.workflow.SyncWriteRequiredViews(ctx, week); err != nil {
		t.Fatalf("SyncWriteRequiredViews() error = %v", err)
	}
	if got := f.dirtyViews(t); len(got) != 0 {
		t.Fatalf("%d views are still marked", len(got))
	}
	if snapshot, err := f.workflow.LoadCachedView(ctx, week); err != nil || snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("week readiness = %v, %v; want ready", snapshot.WriteReadiness, err)
	}
}

// A period that fails to sync keeps its marker, so writes stay blocked and the
// next Sync tries it again.
func TestSyncWriteRequiredViewsStopsAtAFailingViewAndKeepsItMarked(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	ctx := context.Background()
	_, _, week, month := f.syncedPeriods(t)
	if _, err := f.workflow.CreateEvent(ctx, applicationtest.RecurringCreation(week, "Standup")); err != nil {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	failure := errors.New("synthetic sync failure")
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{
		page("week", true, 10, upsert(t, week, "w")),
		{Err: failure},
	}
	if _, err := f.workflow.SyncWriteRequiredViews(ctx, week); !errors.Is(err, failure) {
		t.Fatalf("SyncWriteRequiredViews() error = %v, want the sync failure", err)
	}
	dirty := f.dirtyViews(t)
	if len(dirty) == 0 || !slices.ContainsFunc(dirty, func(v domaincalendar.ViewReference) bool { return v.Equal(month) }) {
		t.Fatalf("the failing month is not marked among %d views", len(dirty))
	}
	if slices.ContainsFunc(dirty, func(v domaincalendar.ViewReference) bool { return v.Equal(week) }) {
		t.Error("the synced week is still marked")
	}
}

func TestSyncWriteRequiredViewsRejectsAnotherAccount(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	foreign := applicationtest.View(applicationtest.AccountID("other"))
	if _, err := f.workflow.SyncWriteRequiredViews(context.Background(), foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SyncWriteRequiredViews(foreign) error = %v, want ErrAccountMismatch", err)
	}
	if f.provider.Count("CalendarDeltaPage") != 0 {
		t.Error("a foreign view reached the provider")
	}
}
