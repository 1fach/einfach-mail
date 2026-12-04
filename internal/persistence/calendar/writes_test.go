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
)

func syncViewDelta(t *testing.T, env *calendarTestEnv, view domaincalendar.ViewReference, events ...domaincalendar.DeltaChange) {
	t.Helper()
	page := domaincalendar.NewDeltaPage(
		events,
		domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink("https://example.test/cal/d1")),
	)
	if _, err := env.cache.CommitCalendarDeltaPage(context.Background(), view, page, time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("CommitCalendarDeltaPage failed: %v", err)
	}
}

func TestWriteMarkersAndEventCreationLifecycle(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view1 := applicationtest.View(env.accountID)
	nextStart := view1.Range().End()
	nextEnd := nextStart.AddDate(0, 0, 7)
	nextRange, _ := domaincalendar.NewViewRange(nextStart, nextEnd, domaincalendar.DateOf(nextStart), domaincalendar.DateOf(nextEnd))
	view2 := domaincalendar.NewViewReference(env.accountID, nextRange)

	// Unsynced view rejects MarkCalendarWriteSyncRequired.
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view1); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("MarkCalendarWriteSyncRequired on unsynced view = %v, want ErrCacheInvalidData", err)
	}

	syncViewDelta(t, env, view1)
	if _, err := env.cache.ReplaceCalendarSnapshot(ctx, view2, nil, time.Date(2030, 1, 14, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("ReplaceCalendarSnapshot(view2) failed: %v", err)
	}

	// MarkCalendarWriteSyncRequired marks both delta-synced view1 and snapshot-synced view2.
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view1); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired failed: %v", err)
	}
	hasReq, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID)
	if err != nil || !hasReq {
		t.Fatalf("AccountHasCalendarWriteSyncRequired = (%v, %v), want (true, nil)", hasReq, err)
	}

	// Syncing only view1 clears view1's marker, leaving view2 marked.
	syncViewDelta(t, env, view1)
	hasReq, err = env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID)
	if err != nil || !hasReq {
		t.Fatalf("AccountHasCalendarWriteSyncRequired after syncing view1 = (%v, %v), want (true, nil)", hasReq, err)
	}
	if err := env.cache.ClearCalendarWriteSyncRequired(ctx, env.accountID); err != nil {
		t.Fatalf("ClearCalendarWriteSyncRequired failed: %v", err)
	}
	hasReq, err = env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID)
	if err != nil || hasReq {
		t.Fatalf("AccountHasCalendarWriteSyncRequired after clear = (%v, %v), want (false, nil)", hasReq, err)
	}

	// EventCreation staging, idempotency, rejection, discard, and commit across reopen.
	c1 := applicationtest.Creation(view1, "Design Review")
	c2 := applicationtest.Creation(view1, "Other Review")

	stage, err := env.cache.StageEventCreation(ctx, c1)
	if err != nil || stage != appcalendar.CreationNewlyStaged {
		t.Fatalf("StageEventCreation(c1) = (%v, %v), want NewlyStaged", stage, err)
	}
	stage2, err := env.cache.StageEventCreation(ctx, c1)
	if err != nil || stage2 != appcalendar.CreationExistingUnresolved {
		t.Fatalf("StageEventCreation(c1 again) = (%v, %v), want ExistingUnresolved", stage2, err)
	}
	if _, err := env.cache.StageEventCreation(ctx, c2); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		t.Fatalf("StageEventCreation(c2) = %v, want ErrCreationAlreadyPending", err)
	}

	reopened := env.reopen(t)
	pending, found, err := reopened.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found || pending.IsRejected() || pending.Creation().ID() != c1.ID() {
		t.Fatalf("PendingEventCreation after reopen = (%v, %v, %v)", pending, found, err)
	}

	// Unresolved creation cannot be discarded directly.
	if err := reopened.DiscardEventCreation(ctx, c1); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		t.Fatalf("DiscardEventCreation(unresolved) = %v, want ErrCreationAlreadyPending", err)
	}

	// Mark rejected -> idempotent -> discard.
	if err := reopened.MarkEventCreationRejected(ctx, c1); err != nil {
		t.Fatalf("MarkEventCreationRejected failed: %v", err)
	}
	if err := reopened.MarkEventCreationRejected(ctx, c1); err != nil {
		t.Fatalf("MarkEventCreationRejected idempotent failed: %v", err)
	}
	if _, err := reopened.StageEventCreation(ctx, c1); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		t.Fatalf("StageEventCreation while rejected = %v, want ErrCreationAlreadyPending", err)
	}
	if err := reopened.DiscardEventCreation(ctx, c1); err != nil {
		t.Fatalf("DiscardEventCreation failed: %v", err)
	}
	if _, found, err := reopened.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("PendingEventCreation after discard = (%v, %v), want absent", found, err)
	}

	// Stage c2 and commit confirmed occurrence.
	if _, err := reopened.StageEventCreation(ctx, c2); err != nil {
		t.Fatalf("StageEventCreation(c2) failed: %v", err)
	}
	confirmed := applicationtest.CreatedOccurrence(c2, "created-2")
	if err := reopened.CommitEventCreation(ctx, c2, confirmed); err != nil {
		t.Fatalf("CommitEventCreation failed: %v", err)
	}
	if _, found, err := reopened.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("PendingEventCreation after commit = (%v, %v), want absent", found, err)
	}
	listed, err := reopened.ListEvents(ctx, view1)
	if err != nil || len(listed) != 1 || listed[0].ID() != confirmed.ID() {
		t.Fatalf("ListEvents after CommitEventCreation = (%v, %v)", listed, err)
	}
}

func TestCommitEventUpdateAndDeletionAcrossMultipleViews(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view1 := applicationtest.View(env.accountID)
	// view2 overlaps the end of view1 by 2 days.
	v2Start := view1.Range().Start().AddDate(0, 0, 5)
	v2End := v2Start.AddDate(0, 0, 7)
	v2Range, _ := domaincalendar.NewViewRange(v2Start, v2End, domaincalendar.DateOf(v2Start), domaincalendar.DateOf(v2End))
	view2 := domaincalendar.NewViewReference(env.accountID, v2Range)

	// Event starts in view1 only (day 1), then gets updated to day 6 (which is in BOTH view1 and view2).
	evStart := view1.Range().Start().AddDate(0, 0, 1).Add(10 * time.Hour)
	evEnd := evStart.Add(time.Hour)
	syncViewDelta(t, env, view1, timedUpsert(t, "ev-multi", "Day 1", evStart, evEnd))
	syncViewDelta(t, env, view2)

	events1, err := env.cache.ListEvents(ctx, view1)
	if err != nil || len(events1) != 1 {
		t.Fatalf("ListEvents(view1) = (%d, %v), want 1", len(events1), err)
	}
	versioned := applicationtest.Versioned(events1[0])

	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view1); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired failed: %v", err)
	}

	newStart := view1.Range().Start().AddDate(0, 0, 6).Add(10 * time.Hour)
	newEnd := newStart.Add(time.Hour)
	updateDraft, _ := domaincalendar.NewTimedEventUpdateDraft("Moved to Day 6", newStart, newEnd)
	update, _ := domaincalendar.NewEventUpdate(versioned, updateDraft)
	updatedOcc := applicationtest.UpdatedOccurrence(update)

	if err := env.cache.CommitEventUpdate(ctx, update, updatedOcc); err != nil {
		t.Fatalf("CommitEventUpdate failed: %v", err)
	}

	// Both view1 and view2 must now contain the updated event, and write markers must be cleared.
	for _, v := range []domaincalendar.ViewReference{view1, view2} {
		list, err := env.cache.ListEvents(ctx, v)
		if err != nil || len(list) != 1 {
			t.Fatalf("ListEvents after update = (%d, %v), want 1", len(list), err)
		}
		if subj, _ := list[0].Subject().Get(); subj != "Moved to Day 6" {
			t.Fatalf("updated subject = %q, want Moved to Day 6", subj)
		}
	}
	if marked, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || marked {
		t.Fatalf("AccountHasCalendarWriteSyncRequired after CommitEventUpdate = (%v, %v), want (false, nil)", marked, err)
	}

	// Delete event and verify both views remove it and clear write markers.
	if err := env.cache.MarkCalendarWriteSyncRequired(ctx, view1); err != nil {
		t.Fatalf("MarkCalendarWriteSyncRequired before delete failed: %v", err)
	}
	if err := env.cache.CommitEventDeletion(ctx, applicationtest.Versioned(updatedOcc)); err != nil {
		t.Fatalf("CommitEventDeletion failed: %v", err)
	}
	for _, v := range []domaincalendar.ViewReference{view1, view2} {
		list, err := env.cache.ListEvents(ctx, v)
		if err != nil || len(list) != 0 {
			t.Fatalf("ListEvents after delete = (%d, %v), want 0", len(list), err)
		}
	}
	if marked, err := env.cache.AccountHasCalendarWriteSyncRequired(ctx, env.accountID); err != nil || marked {
		t.Fatalf("AccountHasCalendarWriteSyncRequired after delete = (%v, %v), want (false, nil)", marked, err)
	}
}
