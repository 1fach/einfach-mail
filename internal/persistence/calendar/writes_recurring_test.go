package calendar_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

type cachedMembership struct {
	kind     domaincalendar.OccurrenceKind
	masterID string
	subject  string
	location string
}

func memberships(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference) map[string]cachedMembership {
	t.Helper()
	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	got := make(map[string]cachedMembership, len(events))
	for _, event := range events {
		masterID, _ := event.SeriesMasterID().Get()
		subject, _ := event.Subject().Get()
		location, _ := event.Location().Get()
		got[event.ID().Value()] = cachedMembership{event.Kind(), masterID.Value(), subject, location}
	}
	return got
}

func requireMembership(t *testing.T, got map[string]cachedMembership, id string, want cachedMembership) {
	t.Helper()
	if got[id] != want {
		t.Errorf("event %s = %+v, want %+v", id, got[id], want)
	}
}

func syncedSeries(t *testing.T) (*calendarTestEnv, domaincalendar.ViewReference) {
	t.Helper()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	start := view.Range().Start().Add(9 * time.Hour)
	commitPages(t, env, view, finalPage("1", seriesWithException(t, start)...))
	return env, view
}

func masterOf(t *testing.T, view domaincalendar.ViewReference) domaincalendar.VersionedSeriesMaster {
	t.Helper()
	return applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, eventIDOf(t, "master-1"), "Weekly sync"))
}

func TestListEventsReportsSeriesMembership(t *testing.T) {
	t.Parallel()
	env, view := syncedSeries(t)
	got := memberships(t, env, view)
	requireMembership(t, got, "occ-2", cachedMembership{domaincalendar.OccurrenceSeriesInstance, "master-1", "Weekly sync", "Room A"})
	requireMembership(t, got, "exc-1", cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Weekly sync (moved)", "Room A"})
	requireMembership(t, got, "single-1", cachedMembership{domaincalendar.OccurrenceSingle, "", "One-off", "Room A"})
}

func TestAnOccurrenceThatBecomesAnExceptionStopsBeingAnInstance(t *testing.T) {
	t.Parallel()
	env, view := syncedSeries(t)
	start := view.Range().Start().Add(9*time.Hour + 24*time.Hour)
	commitPages(t, env, view, finalPage("2", exceptionChange(t, "occ-2", "master-1", "Moved elsewhere", start, start.Add(time.Hour))))
	var rename domaincalendar.SeriesTemplatePatch
	rename.SetSubject(domainshared.Some("Renamed series"))
	commitPages(t, env, view, finalPage("3", domaincalendar.NewSeriesMasterChange(eventIDOf(t, "master-1"), rename)))

	requireMembership(t, memberships(t, env, view), "occ-2",
		cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Moved elsewhere", "Room A"})
}

func TestCommitRecurringEventCreationStoresNoOccurrenceAndMarksViewsForSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := applicationtest.RecurringCreation(view, "Standup")
	master := applicationtest.CreatedSeriesMaster(creation, "new")

	if stage, err := env.cache.StageEventCreation(ctx, creation); err != nil || stage == 0 {
		t.Fatalf("StageEventCreation() = %v, %v", stage, err)
	}
	env.reopen(t)
	pending, found, err := env.cache.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("PendingEventCreation() = %v, %v", found, err)
	}
	restored, _ := pending.Creation().Draft().Recurrence().Get()
	want, _ := creation.Draft().Recurrence().Get()
	if !restored.Equal(want) {
		t.Fatal("a pending recurring creation lost its recurrence across a reopen")
	}

	if err := env.cache.CommitRecurringEventCreation(ctx, creation, master); err != nil {
		t.Fatalf("CommitRecurringEventCreation() error = %v", err)
	}
	if _, found, _ := env.cache.PendingEventCreation(ctx, env.accountID); found {
		t.Error("the committed creation kept its marker")
	}
	if marked, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || !marked {
		t.Errorf("write sync required = %v, %v; the views must refresh for the series", marked, err)
	}
	if events, err := env.cache.ListEvents(ctx, view); err != nil || len(events) != 0 {
		t.Errorf("cached events = %d, %v; the creation must not insert a series master row", len(events), err)
	}
	if err := env.cache.CommitRecurringEventCreation(ctx, creation, master); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("committing a creation twice: error = %v", err)
	}
}

func TestCommitRecurringEventCreationConfirmsAMasterInTheSameZoneUnderAnotherName(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := applicationtest.RecurringCreation(view, "Standup")
	if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
		t.Fatal(err)
	}
	created := applicationtest.CreatedSeriesMaster(creation, "new")
	elsewhere := applicationtest.WithRecurrenceZone(created, "W. Europe Standard Time")
	if err := env.cache.CommitRecurringEventCreation(ctx, creation, elsewhere); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("a master in another zone: error = %v, want ErrCacheInvalidData", err)
	}
	renamed := applicationtest.WithRecurrenceZone(created, "Coordinated Universal Time")
	if err := env.cache.CommitRecurringEventCreation(ctx, creation, renamed); err != nil {
		t.Fatalf("the same zone under its Windows name: error = %v", err)
	}
}

func TestCommitRecurringEventCreationRejectsUnconfirmedMasters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := applicationtest.RecurringCreation(view, "Standup")
	if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
		t.Fatal(err)
	}
	other := applicationtest.SeriesMaster(view, eventIDOf(t, "master-x"), "Another subject")
	if err := env.cache.CommitRecurringEventCreation(ctx, creation, other); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("a master for another subject: error = %v", err)
	}
	oneOff := applicationtest.Creation(view, "One-off")
	if err := env.cache.CommitRecurringEventCreation(ctx, oneOff, other); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("a one-off creation: error = %v", err)
	}
	if _, found, _ := env.cache.PendingEventCreation(ctx, env.accountID); !found {
		t.Error("a rejected commit removed the marker")
	}
}

func TestPendingRecurrenceSurvivesEveryPatternAndRange(t *testing.T) {
	t.Parallel()
	start := time.Date(2030, 1, 8, 0, 0, 0, 0, time.UTC)
	startDate := domaincalendar.DateOf(start)
	days := []time.Weekday{time.Tuesday, time.Thursday}
	patterns := map[string]domaincalendar.RecurrencePattern{
		"daily":           applicationtest.Must(domaincalendar.NewDailyRecurrencePattern(2)),
		"weekly":          applicationtest.Must(domaincalendar.NewWeeklyRecurrencePattern(3, days, time.Monday)),
		"absoluteMonthly": applicationtest.Must(domaincalendar.NewAbsoluteMonthlyRecurrencePattern(1, 31)),
		"relativeMonthly": applicationtest.Must(domaincalendar.NewRelativeMonthlyRecurrencePattern(2, domaincalendar.WeekIndexLast, days)),
		"absoluteYearly":  applicationtest.Must(domaincalendar.NewAbsoluteYearlyRecurrencePattern(1, 2, 29)),
		"relativeYearly":  applicationtest.Must(domaincalendar.NewRelativeYearlyRecurrencePattern(1, 11, domaincalendar.WeekIndexFourth, days)),
	}
	ranges := map[string]domaincalendar.RecurrenceRange{
		"noEnd":    applicationtest.Must(domaincalendar.NewNoEndRecurrenceRange(startDate, "W. Europe Standard Time")),
		"endDate":  applicationtest.Must(domaincalendar.NewEndDateRecurrenceRange(startDate, domaincalendar.DateOf(start.AddDate(1, 0, 0)), "UTC")),
		"numbered": applicationtest.Must(domaincalendar.NewNumberedRecurrenceRange(startDate, 999, "UTC")),
	}
	for patternName, pattern := range patterns {
		for rangeName, span := range ranges {
			t.Run(patternName+"/"+rangeName, func(t *testing.T) {
				t.Parallel()
				env := newCalendarTestEnv(t)
				view := applicationtest.View(env.accountID)
				// Windows zone names are not valid draft zones, so only UTC ranges can be staged.
				if span.TimeZone() != "UTC" {
					span = applicationtest.Must(domaincalendar.NewNoEndRecurrenceRange(startDate, "UTC"))
				}
				recurrence := applicationtest.Must(domaincalendar.NewRecurrence(pattern, span))
				creation := recurringCreationWith(t, view, recurrence)
				ctx := context.Background()
				if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
					t.Fatalf("StageEventCreation() error = %v", err)
				}
				pending, found, err := env.cache.PendingEventCreation(ctx, env.accountID)
				if err != nil || !found {
					t.Fatalf("PendingEventCreation() = %v, %v", found, err)
				}
				got, _ := pending.Creation().Draft().Recurrence().Get()
				if !got.Equal(recurrence) {
					t.Errorf("restored recurrence differs from the staged one")
				}
			})
		}
	}
}

func recurringCreationWith(t *testing.T, view domaincalendar.ViewReference, recurrence domaincalendar.Recurrence) domaincalendar.EventCreation {
	t.Helper()
	day := recurrence.Range().StartDate()
	localStart := applicationtest.Must(domaincalendar.NewLocalDateTime(day, 9, 0, 0))
	localEnd := applicationtest.Must(domaincalendar.NewLocalDateTime(day, 10, 0, 0))
	draft := applicationtest.Must(domaincalendar.NewTimedEventDraft(domaincalendar.TimedEventInput{
		Subject: "Standup", LocalStart: localStart, LocalEnd: localEnd,
		TimeZone: applicationtest.Must(domaincalendar.NewTimeZoneID("UTC")),
		Start:    localStart.AssumeUTC(), End: localEnd.AssumeUTC(),
	}))
	return applicationtest.Must(domaincalendar.NewEventCreation(view, applicationtest.Must(draft.WithRecurrence(recurrence))))
}

func TestCorruptPendingRecurrenceFailsClosed(t *testing.T) {
	t.Parallel()
	valid := `{"pattern":{"type":"weekly","interval":1,"daysOfWeek":[1],"firstDayOfWeek":0,"dayOfMonth":0,"month":0,"index":""},` +
		`"range":{"type":"noEnd","startDate":"2030-01-08","endDate":"","occurrences":0,"timeZone":"UTC"}}`
	corrupt := map[string]string{
		"not json":            `{`,
		"trailing document":   valid + `{}`,
		"unknown field":       `{"pattern":{},"range":{},"extra":1}`,
		"interval zero":       replaceOnce(valid, `"interval":1`, `"interval":0`),
		"interval too large":  replaceOnce(valid, `"interval":1`, `"interval":1000`),
		"unused day of month": replaceOnce(valid, `"dayOfMonth":0`, `"dayOfMonth":5`),
		"unknown pattern":     replaceOnce(valid, `"weekly"`, `"hourly"`),
		"no weekdays":         replaceOnce(valid, `"daysOfWeek":[1]`, `"daysOfWeek":[]`),
		"duplicate weekdays":  replaceOnce(valid, `"daysOfWeek":[1]`, `"daysOfWeek":[1,1]`),
		"unsorted weekdays":   replaceOnce(valid, `"daysOfWeek":[1]`, `"daysOfWeek":[3,1]`),
		"unused occurrences":  replaceOnce(valid, `"occurrences":0`, `"occurrences":4`),
		"bad start date":      replaceOnce(valid, `2030-01-08`, `2030-02-31`),
		"other start date":    replaceOnce(valid, `2030-01-08`, `2030-01-09`),
		"other time zone":     replaceOnce(valid, `"timeZone":"UTC"`, `"timeZone":"Europe/Berlin"`),
		"unknown range":       replaceOnce(valid, `"noEnd"`, `"forever"`),
		"empty time zone":     replaceOnce(valid, `"timeZone":"UTC"`, `"timeZone":""`),
	}
	for name, document := range corrupt {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			env := newCalendarTestEnv(t)
			view := applicationtest.View(env.accountID)
			if _, err := env.cache.StageEventCreation(ctx, applicationtest.RecurringCreation(view, "Standup")); err != nil {
				t.Fatal(err)
			}
			if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE calendar_pending_event_creation SET recurrence_json = ?1`, document); err != nil {
				t.Fatal(err)
			}
			if _, _, err := env.cache.PendingEventCreation(ctx, env.accountID); !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Errorf("PendingEventCreation() error = %v, want ErrCacheInvalidData", err)
			}
		})
	}
}

func replaceOnce(s, old, replacement string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + replacement + s[i+len(old):]
		}
	}
	panic("fixture does not contain " + old)
}

func occurrenceByID(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference, id string) domaincalendar.Occurrence {
	t.Helper()
	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.ID().Value() == id {
			return event
		}
	}
	t.Fatalf("event %s is not cached", id)
	return domaincalendar.Occurrence{}
}

func TestEditingAnOccurrencePromotesItToAnExceptionTheSeriesUpdateKeeps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	instance := occurrenceByID(t, env, view, "occ-2")
	update := applicationtest.Update(applicationtest.Versioned(instance), "Moved occurrence")
	updated := applicationtest.UpdatedOccurrence(update)
	if err := env.cache.CommitEventUpdate(ctx, update, updated); err != nil {
		t.Fatalf("CommitEventUpdate() error = %v", err)
	}
	requireMembership(t, memberships(t, env, view), "occ-2",
		cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Moved occurrence", "Room A"})

	rename := applicationtest.SeriesMasterUpdate(masterOf(t, view), "Renamed series")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, rename, applicationtest.UpdatedSeriesMaster(rename)); err != nil {
		t.Fatalf("CommitSeriesMasterUpdate() error = %v", err)
	}
	requireMembership(t, memberships(t, env, view), "occ-2",
		cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Moved occurrence", "Room A"})
}

func TestCommitEventUpdateRefusesToLeaveOrJoinASeries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	instance := occurrenceByID(t, env, view, "occ-2")
	update := applicationtest.Update(applicationtest.Versioned(instance), "Moved occurrence")
	asSingle, _ := applicationtest.UpdatedOccurrence(update).WithSeriesMembership(
		domaincalendar.OccurrenceSingle, domainshared.None[domainshared.EventID]())
	if err := env.cache.CommitEventUpdate(ctx, update, asSingle); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("a series occurrence confirmed as a one-off: error = %v", err)
	}
	asOtherSeries, _ := applicationtest.UpdatedOccurrence(update).WithSeriesMembership(
		domaincalendar.OccurrenceSeriesException, domainshared.Some(eventIDOf(t, "master-other")))
	if err := env.cache.CommitEventUpdate(ctx, update, asOtherSeries); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("a series occurrence confirmed in another series: error = %v", err)
	}
	single := occurrenceByID(t, env, view, "single-1")
	singleUpdate := applicationtest.Update(applicationtest.Versioned(single), "Moved")
	asException, _ := applicationtest.UpdatedOccurrence(singleUpdate).WithSeriesMembership(
		domaincalendar.OccurrenceSeriesException, domainshared.Some(eventIDOf(t, "master-1")))
	if err := env.cache.CommitEventUpdate(ctx, singleUpdate, asException); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("a one-off confirmed as an exception: error = %v", err)
	}
	if got := memberships(t, env, view); got["occ-2"].kind != domaincalendar.OccurrenceSeriesInstance {
		t.Error("a refused update changed the cached occurrence")
	}
}

func TestDeletingAnOccurrenceKeepsItDeletedAcrossSeriesUpdates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	instance := occurrenceByID(t, env, view, "occ-2")
	if err := env.cache.CommitEventDeletion(ctx, applicationtest.Versioned(instance)); err != nil {
		t.Fatalf("CommitEventDeletion() error = %v", err)
	}
	rename := applicationtest.SeriesMasterUpdate(masterOf(t, view), "Renamed series")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, rename, applicationtest.UpdatedSeriesMaster(rename)); err != nil {
		t.Fatal(err)
	}
	got := memberships(t, env, view)
	if _, resurrected := got["occ-2"]; resurrected {
		t.Error("a series update resurrected a deleted occurrence")
	}
	requireMembership(t, got, "exc-1", cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Weekly sync (moved)", "Room A"})
}

func TestSeriesMasterTemplateUpdateRewritesInstancesAndKeepsExceptionsAndLocation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view); err != nil {
		t.Fatal(err)
	}
	update := applicationtest.SeriesMasterUpdate(masterOf(t, view), "Weekly planning")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)); err != nil {
		t.Fatalf("CommitSeriesMasterUpdate() error = %v", err)
	}
	got := memberships(t, env, view)
	requireMembership(t, got, "occ-2", cachedMembership{domaincalendar.OccurrenceSeriesInstance, "master-1", "Weekly planning", "Room A"})
	requireMembership(t, got, "exc-1", cachedMembership{domaincalendar.OccurrenceSeriesException, "master-1", "Weekly sync (moved)", "Room A"})
	requireMembership(t, got, "single-1", cachedMembership{domaincalendar.OccurrenceSingle, "", "One-off", "Room A"})
	if marked, _ := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); marked {
		t.Error("a template update left the views marked for a sync")
	}
}

func TestSeriesMasterTemplateUpdateReachesEveryCachedView(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	nextStart := view.Range().End()
	nextEnd := nextStart.AddDate(0, 0, 7)
	nextView := domaincalendar.NewViewReference(env.accountID,
		applicationtest.Must(domaincalendar.NewViewRange(nextStart, nextEnd, domaincalendar.DateOf(nextStart), domaincalendar.DateOf(nextEnd))))
	first := nextStart.Add(9 * time.Hour)
	commitPages(t, env, nextView, finalPage("next",
		masterChange(t, "master-1", "Weekly sync", false),
		instanceChange(t, "occ-next", "master-1", first, first.Add(30*time.Minute)),
	))

	update := applicationtest.SeriesMasterUpdate(masterOf(t, view), "Weekly planning")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)); err != nil {
		t.Fatal(err)
	}
	requireMembership(t, memberships(t, env, nextView), "occ-next",
		cachedMembership{domaincalendar.OccurrenceSeriesInstance, "master-1", "Weekly planning", "Room A"})
}

func TestSeriesMasterScheduleUpdateKeepsViewsMarkedForSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	source := masterOf(t, view)
	start, end, _ := source.Master().Time().Timed()
	startDate := source.Master().Recurrence().Range().StartDate()
	draft := applicationtest.Must(domaincalendar.NewTimedSeriesMasterUpdateDraft(domaincalendar.TimedSeriesMasterUpdateInput{
		Subject:    "Weekly sync",
		LocalStart: applicationtest.Must(domaincalendar.NewLocalDateTime(startDate, 11, 0, 0)),
		LocalEnd:   applicationtest.Must(domaincalendar.NewLocalDateTime(startDate, 12, 0, 0)),
		TimeZone:   "UTC",
		Start:      start.Add(2 * time.Hour),
		End:        end.Add(2 * time.Hour),
		Recurrence: source.Master().Recurrence(),
	}))
	update := applicationtest.Must(domaincalendar.NewSeriesMasterUpdate(source, draft))
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)); err != nil {
		t.Fatal(err)
	}
	if marked, _ := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); !marked {
		t.Error("a schedule update cleared the sync marker before the occurrences were refreshed")
	}
	requireMembership(t, memberships(t, env, view), "occ-2",
		cachedMembership{domaincalendar.OccurrenceSeriesInstance, "master-1", "Weekly sync", "Room A"})
}

func TestSeriesMasterDeletionRemovesTheWholeSeries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env, view := syncedSeries(t)
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.CommitSeriesMasterDeletion(ctx, masterOf(t, view)); err != nil {
		t.Fatalf("CommitSeriesMasterDeletion() error = %v", err)
	}
	requireShown(t, listShown(t, env, view), shownEvent{"single-1", "One-off"})
	if marked, _ := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); marked {
		t.Error("a confirmed deletion left the views marked")
	}
	var rows int
	if err := env.accountDB.DB().QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM calendar_series_template)
		     + (SELECT COUNT(*) FROM calendar_series_instance)
		     + (SELECT COUNT(*) FROM calendar_series_exception)`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("series rows after deletion = %d, %v", rows, err)
	}
}

func TestSeriesCommitsRequireACachedSourceView(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newCalendarTestEnv(t)
	view := applicationtest.View(env.accountID)
	source := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(view, eventIDOf(t, "master-1"), "Weekly sync"))
	update := applicationtest.SeriesMasterUpdate(source, "Renamed")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, applicationtest.UpdatedSeriesMaster(update)); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("CommitSeriesMasterUpdate() error = %v", err)
	}
	if err := env.cache.CommitSeriesMasterDeletion(ctx, source); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("CommitSeriesMasterDeletion() error = %v", err)
	}
	unconfirmed := applicationtest.SeriesMaster(view, eventIDOf(t, "master-1"), "Not what was asked")
	if err := env.cache.CommitSeriesMasterUpdate(ctx, update, unconfirmed); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Errorf("an unconfirmed master: error = %v", err)
	}
	foreign := applicationtest.View(applicationtest.AccountID("other"))
	otherSource := applicationtest.VersionedSeriesMaster(applicationtest.SeriesMaster(foreign, eventIDOf(t, "master-1"), "x"))
	if err := env.cache.CommitSeriesMasterDeletion(ctx, otherSource); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Errorf("a foreign account: error = %v", err)
	}
}

func TestCalendarWriteSyncRequiredViewsListsOnlyMarkedViewsChronologically(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	views := januaryPeriodViews(env.accountID)
	if got, err := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("CalendarWriteSyncRequiredViews on an empty cache = %v, %v; want none", got, err)
	}
	// Sync in an order unlike the chronological one.
	for _, view := range []domaincalendar.ViewReference{views.week, views.day, views.month, views.workWeek} {
		syncViewDelta(t, env, view)
	}
	if got, err := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID); err != nil || len(got) != 0 {
		t.Fatalf("CalendarWriteSyncRequiredViews before a write = %v, %v; want none", got, err)
	}
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, views.week); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired: %v", err)
	}

	want := []domaincalendar.ViewReference{views.month, views.workWeek, views.week, views.day}
	requireViews := func(step string, want []domaincalendar.ViewReference) {
		t.Helper()
		got, err := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID)
		if err != nil || len(got) != len(want) {
			t.Fatalf("%s: views = %d, %v; want %d", step, len(got), err, len(want))
		}
		for i := range want {
			if !got[i].Equal(want[i]) {
				t.Fatalf("%s: view %d = %v, want %v", step, i, got[i].Range(), want[i].Range())
			}
		}
	}
	requireViews("after the write", want)

	// Each sync clears only its own view.
	syncViewDelta(t, env, views.month)
	requireViews("after the month", want[1:])
	syncViewDelta(t, env, views.workWeek)
	requireViews("after the work week", []domaincalendar.ViewReference{views.week, views.day})
	syncViewDelta(t, env, views.day)
	requireViews("after the day", []domaincalendar.ViewReference{views.week})
	syncViewDelta(t, env, views.week)
	requireViews("after every view", nil)

	// A view that never synced is not marked by a write.
	unsynced := applicationtest.ViewBetween(env.accountID, time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2031, 1, 2, 0, 0, 0, 0, time.UTC))
	if _, err := env.cache.EnsureView(ctx, unsynced); err != nil {
		t.Fatalf("EnsureView: %v", err)
	}
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, views.day); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired: %v", err)
	}
	if got, _ := env.cache.CalendarWriteSyncRequiredViews(ctx, env.accountID); slices.ContainsFunc(got, func(v domaincalendar.ViewReference) bool { return v.Equal(unsynced) }) {
		t.Error("a view that never synced was listed as needing a sync")
	}
}

func TestCalendarWriteSyncRequiredViewsRefusesAForeignAccount(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	if _, err := env.cache.CalendarWriteSyncRequiredViews(context.Background(), env.otherID); !errors.Is(err, appshared.ErrCacheAccountMismatch) {
		t.Fatalf("CalendarWriteSyncRequiredViews(foreign) = %v, want ErrCacheAccountMismatch", err)
	}
}
