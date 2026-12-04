package calendar_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

func timedUpsert(
	t *testing.T,
	id string,
	subject string,
	start, end time.Time,
) domaincalendar.DeltaChange {
	t.Helper()
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(false)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetLocation(domainshared.Some("Room A"))
	patch.SetOriginalStartTimeZone(domainshared.Some("UTC"))
	patch.SetOriginalEndTimeZone(domainshared.Some("UTC"))
	patch.SetTime(timePatch)
	eid, err := domainshared.NewEventID(id)
	if err != nil {
		t.Fatal(err)
	}
	return domaincalendar.NewUpsertChange(eid, patch)
}

func allDayOccurrence(
	t *testing.T,
	view domaincalendar.ViewReference,
	id string,
	subject string,
	startDate, endExclusive domaincalendar.Date,
) domaincalendar.Occurrence {
	t.Helper()
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(startDate.MidnightUTC())
	timePatch.SetEnd(endExclusive.MidnightUTC())
	timePatch.SetIsAllDay(true)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetTime(timePatch)
	eid, err := domainshared.NewEventID(id)
	if err != nil {
		t.Fatal(err)
	}
	occ, err := patch.NewOccurrence(view, eid)
	if err != nil {
		t.Fatal(err)
	}
	return occ
}

func TestSyncDeltaReplacementSnapshotAndReopen(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	viewStart := view.Range().Start()
	now := viewStart.Add(12 * time.Hour)

	initial, err := env.cache.EnsureView(ctx, view)
	if err != nil {
		t.Fatalf("EnsureView failed: %v", err)
	}
	if initial.Mode() != appcalendar.SyncIncremental || initial.LastSynchronizedAt().IsSome() {
		t.Fatalf("initial state = %v, want unsynchronized incremental", initial)
	}

	// Page 1: add ev-keep and ev-remove, plus an out-of-view event that must not appear in active table.
	page1 := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{
			timedUpsert(t, "ev-keep", "Keep Me", viewStart.Add(9*time.Hour), viewStart.Add(10*time.Hour)),
			timedUpsert(t, "ev-remove", "Remove Later", viewStart.Add(11*time.Hour), viewStart.Add(12*time.Hour)),
			timedUpsert(t, "ev-outside", "Outside View", viewStart.Add(-24*time.Hour), viewStart.Add(-23*time.Hour)),
		},
		domaincalendar.NextDeltaPage(domaincalendar.NewDeltaLink("https://example.test/cal/next-1")),
	)
	state1, err := env.cache.CommitCalendarDeltaPage(ctx, view, page1, now)
	if err != nil {
		t.Fatalf("CommitCalendarDeltaPage page1 failed: %v", err)
	}
	if state1.LastSynchronizedAt().IsSome() || !state1.NextLink().IsSome() {
		t.Fatalf("state1 = %v, want next link without completion", state1)
	}

	// Complete delta round.
	page2 := domaincalendar.NewDeltaPage(
		nil,
		domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/cal/delta-1")),
	)
	state2, err := env.cache.CommitCalendarDeltaPage(ctx, view, page2, now)
	if err != nil {
		t.Fatalf("CommitCalendarDeltaPage page2 failed: %v", err)
	}
	if state2.Mode() != appcalendar.SyncIncremental || !state2.LastSynchronizedAt().IsSome() {
		t.Fatalf("state2 = %v, want synchronized incremental", state2)
	}

	events, err := env.cache.ListEvents(ctx, view)
	if err != nil {
		t.Fatalf("ListEvents failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2 (excluding ev-outside)", len(events))
	}

	// Begin replacement scan: active snapshot remains visible until final page commits.
	resync1, err := env.cache.BeginCalendarFullResync(
		ctx,
		view,
		domainshared.Some(domaincalendar.NewDeltaLink("https://example.test/cal/reset-1")),
	)
	if err != nil {
		t.Fatalf("BeginCalendarFullResync failed: %v", err)
	}
	if !resync1.ReplacementActive() || resync1.Mode() != appcalendar.SyncReplacement {
		t.Fatalf("resync1 = %v, want SyncReplacement", resync1)
	}
	replacing, err := env.cache.AccountHasActiveReplacement(ctx, env.accountID)
	if err != nil || !replacing {
		t.Fatalf("AccountHasActiveReplacement = (%v, %v), want (true, nil)", replacing, err)
	}

	// Replacement page 1: partial subject patch on ev-keep (must inherit times from active snapshot!),
	// remove ev-remove (deferred until completion).
	var partialPatch domaincalendar.OccurrencePatch
	partialPatch.SetSubject(domainshared.Some("Keep Me Patched"))
	keepID, _ := domainshared.NewEventID("ev-keep")
	removeID, _ := domainshared.NewEventID("ev-remove")
	rebuildPage1 := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{
			domaincalendar.NewUpsertChange(keepID, partialPatch),
			domaincalendar.NewRemovedChange(removeID),
		},
		domaincalendar.NextDeltaPage(domaincalendar.NewDeltaLink("https://example.test/cal/reset-2")),
	)
	if _, err := env.cache.CommitCalendarDeltaPage(ctx, view, rebuildPage1, now); err != nil {
		t.Fatalf("rebuildPage1 failed: %v", err)
	}

	// Mid-resync, active snapshot still shows original 2 events.
	midEvents, err := env.cache.ListEvents(ctx, view)
	if err != nil || len(midEvents) != 2 {
		t.Fatalf("midEvents = (%d, %v), want 2", len(midEvents), err)
	}

	// Complete replacement scan.
	rebuildPage2 := domaincalendar.NewDeltaPage(
		[]domaincalendar.DeltaChange{
			timedUpsert(t, "ev-fresh", "Fresh Event", viewStart.Add(14*time.Hour), viewStart.Add(15*time.Hour)),
		},
		domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/cal/delta-2")),
	)
	finalDeltaState, err := env.cache.CommitCalendarDeltaPage(ctx, view, rebuildPage2, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("rebuildPage2 failed: %v", err)
	}
	if finalDeltaState.ReplacementActive() || finalDeltaState.Mode() != appcalendar.SyncIncremental {
		t.Fatalf("finalDeltaState = %v, want SyncIncremental", finalDeltaState)
	}

	reopened := env.reopen(t)
	replacing, err = reopened.AccountHasActiveReplacement(ctx, env.accountID)
	if err != nil || replacing {
		t.Fatalf("AccountHasActiveReplacement after completion = (%v, %v), want (false, nil)", replacing, err)
	}
	afterEvents, err := reopened.ListEvents(ctx, view)
	if err != nil {
		t.Fatalf("ListEvents after reopen failed: %v", err)
	}
	if len(afterEvents) != 2 {
		t.Fatalf("afterEvents = %d, want 2", len(afterEvents))
	}
	if subj, _ := afterEvents[0].Subject().Get(); subj != "Keep Me Patched" {
		t.Fatalf("afterEvents[0].Subject() = %q, want Keep Me Patched", subj)
	}

	// Now test ReplaceCalendarSnapshot with an all-day event + timed event.
	allDay := allDayOccurrence(
		t,
		view,
		"ev-allday",
		"All Day Holiday",
		view.Range().StartDate(),
		view.Range().EndDateExclusive(),
	)
	snapState, err := reopened.ReplaceCalendarSnapshot(
		ctx,
		view,
		[]domaincalendar.Occurrence{allDay, afterEvents[0]},
		now.Add(2*time.Hour),
	)
	if err != nil {
		t.Fatalf("ReplaceCalendarSnapshot failed: %v", err)
	}
	if snapState.Mode() != appcalendar.SyncSnapshot || !snapState.LastSynchronizedAt().IsSome() {
		t.Fatalf("snapState = %v, want SyncSnapshot", snapState)
	}

	snapEvents, err := reopened.ListEvents(ctx, view)
	if err != nil || len(snapEvents) != 2 {
		t.Fatalf("snapEvents = (%d, %v), want 2", len(snapEvents), err)
	}
	if !snapEvents[0].Time().IsAllDay() {
		t.Fatal("expected all-day event ordered first")
	}

	// Duplicate event IDs in snapshot must fail with ErrCacheInvalidData.
	if _, err := reopened.ReplaceCalendarSnapshot(
		ctx,
		view,
		[]domaincalendar.Occurrence{allDay, allDay},
		now,
	); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("duplicate snapshot event error = %v, want ErrCacheInvalidData", err)
	}
}
