package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// periodViews are the four periods of January 2030 that share Wednesday the
// 9th: a day, the Monday–Friday work week, the seven-day week and the month.
type periodViews struct {
	day, workWeek, week, month domaincalendar.ViewReference
}

func (p periodViews) all() []domaincalendar.ViewReference {
	return []domaincalendar.ViewReference{p.day, p.workWeek, p.week, p.month}
}

func januaryPeriodViews(account domainshared.AccountID) periodViews {
	utc := func(day int, month time.Month) time.Time { return time.Date(2030, month, day, 0, 0, 0, 0, time.UTC) }
	return periodViews{
		day:      applicationtest.ViewBetween(account, utc(9, time.January), utc(10, time.January)),
		workWeek: applicationtest.ViewBetween(account, utc(7, time.January), utc(12, time.January)),
		week:     applicationtest.ViewBetween(account, utc(7, time.January), utc(14, time.January)),
		month:    applicationtest.ViewBetween(account, utc(1, time.January), utc(1, time.February)),
	}
}

func listIDs(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference) []string {
	t.Helper()
	events, err := env.cache.ListEvents(context.Background(), view)
	if err != nil {
		t.Fatalf("ListEvents failed: %v", err)
	}
	ids := make([]string, len(events))
	for i, event := range events {
		ids[i] = event.ID().Value()
	}
	return ids
}

func requireIDs(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s events = %v, want %v", name, got, want)
	}
	seen := map[string]bool{}
	for _, id := range got {
		seen[id] = true
	}
	for _, id := range want {
		if !seen[id] {
			t.Fatalf("%s events = %v, want %v", name, got, want)
		}
	}
}

// Each period caches its own events: syncing one must not evict, replace or
// widen another, whether the period syncs by delta or by snapshot.
func TestPeriodViewsCoexistInTheCache(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	views := januaryPeriodViews(env.accountID)
	at := func(day, hour int) time.Time { return time.Date(2030, time.January, day, hour, 0, 0, 0, time.UTC) }

	syncViewDelta(t, env, views.day, timedUpsert(t, "event-wed", "Wednesday", at(9, 10), at(9, 11)))
	syncViewDelta(t, env, views.workWeek,
		timedUpsert(t, "event-wed", "Wednesday", at(9, 10), at(9, 11)),
		timedUpsert(t, "event-fri", "Friday", at(11, 10), at(11, 11)))
	week := []domaincalendar.Occurrence{
		applicationtest.Occurrence(views.week, "wed", "Wednesday", at(9, 10), at(9, 11)),
		applicationtest.Occurrence(views.week, "fri", "Friday", at(11, 10), at(11, 11)),
		applicationtest.Occurrence(views.week, "sat", "Saturday", at(12, 10), at(12, 11)),
	}
	if _, err := env.cache.ReplaceCalendarSnapshot(ctx, views.week, week, at(7, 12)); err != nil {
		t.Fatalf("ReplaceCalendarSnapshot(week) failed: %v", err)
	}
	month := append([]domaincalendar.Occurrence{}, applicationtest.Occurrence(views.month, "late", "Late January", at(29, 10), at(29, 11)))
	month = append(month, applicationtest.Occurrence(views.month, "wed", "Wednesday", at(9, 10), at(9, 11)))
	if _, err := env.cache.ReplaceCalendarSnapshot(ctx, views.month, month, at(7, 12)); err != nil {
		t.Fatalf("ReplaceCalendarSnapshot(month) failed: %v", err)
	}

	requireIDs(t, "day", listIDs(t, env, views.day), "event-wed")
	requireIDs(t, "work week", listIDs(t, env, views.workWeek), "event-wed", "event-fri")
	requireIDs(t, "week", listIDs(t, env, views.week), "event-wed", "event-fri", "event-sat")
	requireIDs(t, "month", listIDs(t, env, views.month), "event-wed", "event-late")

	// Replacing the week with an empty snapshot leaves the others alone.
	if _, err := env.cache.ReplaceCalendarSnapshot(ctx, views.week, nil, at(7, 13)); err != nil {
		t.Fatalf("ReplaceCalendarSnapshot(empty week) failed: %v", err)
	}
	requireIDs(t, "week after replacement", listIDs(t, env, views.week))
	requireIDs(t, "day after week replacement", listIDs(t, env, views.day), "event-wed")
	requireIDs(t, "work week after week replacement", listIDs(t, env, views.workWeek), "event-wed", "event-fri")
	requireIDs(t, "month after week replacement", listIDs(t, env, views.month), "event-wed", "event-late")

	// The periods are still distinct after a reopen.
	reopened := env.reopen(t)
	events, err := reopened.ListEvents(ctx, views.month)
	if err != nil || len(events) != 2 {
		t.Fatalf("ListEvents(month) after reopen = (%d, %v), want 2", len(events), err)
	}
}

// An edit or deletion reaches every cached period that overlaps the event,
// and clears the account's write marker that any of them raised.
func TestEventWritesReachEveryOverlappingPeriod(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	views := januaryPeriodViews(env.accountID)
	at := func(day, hour int) time.Time { return time.Date(2030, time.January, day, hour, 0, 0, 0, time.UTC) }

	syncViewDelta(t, env, views.day, timedUpsert(t, "event-wed", "Before", at(9, 10), at(9, 11)))
	syncViewDelta(t, env, views.workWeek, timedUpsert(t, "event-wed", "Before", at(9, 10), at(9, 11)))
	syncViewDelta(t, env, views.week, timedUpsert(t, "event-wed", "Before", at(9, 10), at(9, 11)))
	syncViewDelta(t, env, views.month, timedUpsert(t, "event-wed", "Before", at(9, 10), at(9, 11)))

	events, err := env.cache.ListEvents(ctx, views.month)
	if err != nil || len(events) != 1 {
		t.Fatalf("ListEvents(month) = (%d, %v), want 1", len(events), err)
	}
	source := applicationtest.Versioned(events[0])
	update := applicationtest.Update(source, "After")
	moved := applicationtest.UpdatedOccurrence(update)
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, views.day); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired failed: %v", err)
	}
	if err := env.cache.CommitEventUpdate(ctx, update, moved); err != nil {
		t.Fatalf("CommitEventUpdate failed: %v", err)
	}
	for name, view := range map[string]domaincalendar.ViewReference{
		"day": views.day, "work week": views.workWeek, "week": views.week, "month": views.month,
	} {
		list, err := env.cache.ListEvents(ctx, view)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListEvents(%s) after update = (%d, %v), want 1", name, len(list), err)
		}
		if subject, _ := list[0].Subject().Get(); subject != "After" {
			t.Fatalf("%s subject = %q, want After", name, subject)
		}
	}

	if err := env.cache.CommitEventDeletion(ctx, applicationtest.Versioned(moved)); err != nil {
		t.Fatalf("CommitEventDeletion failed: %v", err)
	}
	for name, view := range map[string]domaincalendar.ViewReference{
		"day": views.day, "work week": views.workWeek, "week": views.week, "month": views.month,
	} {
		requireIDs(t, name+" after deletion", listIDs(t, env, view))
	}
}

// An uncertain write marks the whole account: the marker raised from one
// period is visible while another period is shown, until every period that
// had synced has synced again.
func TestWriteMarkerIsAccountWideAcrossPeriods(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	views := januaryPeriodViews(env.accountID)
	for _, view := range views.all() {
		syncViewDelta(t, env, view)
	}
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, views.week); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired failed: %v", err)
	}
	marked, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID)
	if err != nil || !marked {
		t.Fatalf("marker after week write = (%v, %v), want (true, nil)", marked, err)
	}
	// Syncing the day clears only the day's own marker.
	syncViewDelta(t, env, views.day)
	if marked, err = env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || !marked {
		t.Fatalf("marker after syncing only the day = (%v, %v), want (true, nil)", marked, err)
	}
	for _, view := range []domaincalendar.ViewReference{views.workWeek, views.week, views.month} {
		syncViewDelta(t, env, view)
	}
	if marked, err = env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || marked {
		t.Fatalf("marker after every period synced = (%v, %v), want (false, nil)", marked, err)
	}
}

// A creation saved while the week was shown stays the account's one saved
// creation, whichever period is shown when it is recovered, and its confirmed
// event lands in every cached period it overlaps.
func TestPendingCreationSurvivesPeriodSwitch(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	views := januaryPeriodViews(env.accountID)
	for _, view := range []domaincalendar.ViewReference{views.week, views.workWeek, views.month} {
		syncViewDelta(t, env, view)
	}
	creation := applicationtest.Creation(views.week, "Staged under the week")
	if stage, err := env.cache.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationNewlyStaged {
		t.Fatalf("StageEventCreation = (%v, %v), want NewlyStaged", stage, err)
	}

	// Reading from any period's point of view finds the same saved creation,
	// and a second creation from another period is refused.
	reopened := env.reopen(t)
	pending, found, err := reopened.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found || pending.Creation().ID() != creation.ID() || pending.Creation().View() != views.week {
		t.Fatalf("PendingEventCreation = (%v, %v, %v), want the week's creation", pending, found, err)
	}
	other := applicationtest.Creation(views.month, "Other")
	if _, err := reopened.StageEventCreation(ctx, other); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		t.Fatalf("StageEventCreation from the month = %v, want ErrCreationAlreadyPending", err)
	}

	confirmed := applicationtest.CreatedOccurrence(creation, "staged")
	if err := reopened.CommitEventCreation(ctx, creation, confirmed); err != nil {
		t.Fatalf("CommitEventCreation failed: %v", err)
	}
	if _, found, err := reopened.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("PendingEventCreation after commit = (%v, %v), want absent", found, err)
	}
	for name, view := range map[string]domaincalendar.ViewReference{
		"work week": views.workWeek, "week": views.week, "month": views.month,
	} {
		events, err := reopened.ListEvents(ctx, view)
		if err != nil || len(events) != 1 || events[0].ID() != confirmed.ID() {
			t.Fatalf("ListEvents(%s) after creation = (%v, %v), want the confirmed event", name, events, err)
		}
	}
}
