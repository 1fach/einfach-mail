package calendar_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

var (
	_ appcalendar.CalendarCache    = (*applicationtest.CalendarCache)(nil)
	_ appcalendar.CalendarProvider = (*applicationtest.CalendarProvider)(nil)
)

type calendarFixture struct {
	account  domainshared.AccountID
	view     domaincalendar.ViewReference
	provider *applicationtest.CalendarProvider
	cache    *applicationtest.CalendarCache
	recovery *appshared.AccountRecovery
	workflow *appcalendar.CalendarWorkflow
}

func newCalendarFixture(t *testing.T) *calendarFixture {
	t.Helper()
	account := applicationtest.AccountID("calendar")
	f := &calendarFixture{
		account:  account,
		view:     applicationtest.View(account),
		provider: applicationtest.NewCalendarProvider(),
		cache:    applicationtest.NewCalendarCache(account),
		recovery: appshared.NewAccountRecovery(),
	}
	f.workflow = appcalendar.NewCalendarWorkflow(account, f.provider, f.cache, appshared.NewReservationRegistry(), f.recovery)
	return f
}

func (f *calendarFixture) synced(t *testing.T) *calendarFixture {
	t.Helper()
	if _, err := f.workflow.SyncView(context.Background(), f.view); err != nil {
		t.Fatalf("SyncView() error = %v", err)
	}
	return f
}

func (f *calendarFixture) event(t *testing.T) domaincalendar.Occurrence {
	t.Helper()
	start := f.view.Range().Start().Add(10 * time.Hour)
	return applicationtest.Occurrence(f.view, "existing", "Synthetic event", start, start.Add(time.Hour))
}

func (f *calendarFixture) writes() int {
	return f.provider.Count("CreateEvent") + f.provider.Count("RecoverEventCreation") +
		f.provider.Count("UpdateEvent") + f.provider.Count("DeleteEvent")
}

func upsert(t *testing.T, view domaincalendar.ViewReference, id string) domaincalendar.DeltaChange {
	t.Helper()
	start := view.Range().Start().Add(8 * time.Hour)
	occurrence := applicationtest.Occurrence(view, id, "Synthetic", start, start.Add(time.Hour))
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(start.Add(time.Hour))
	timePatch.SetIsAllDay(false)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(occurrence.Subject())
	patch.SetTime(timePatch)
	return domaincalendar.NewUpsertChange(occurrence.ID(), patch)
}

func page(link string, complete bool, responseBytes int, changes ...domaincalendar.DeltaChange) applicationtest.CalendarDeltaStep {
	progress := domaincalendar.NextDeltaPage(domaincalendar.NewDeltaLink(link))
	if complete {
		progress = domaincalendar.CompletedDeltaRound(domaincalendar.NewDeltaLink(link))
	}
	return applicationtest.CalendarDeltaStep{
		Response: appcalendar.NewDeltaPageResponse(domaincalendar.NewDeltaPage(changes, progress), responseBytes),
	}
}

func reset(link string) applicationtest.CalendarDeltaStep {
	return applicationtest.CalendarDeltaStep{Response: appcalendar.NewDeltaResetResponse(
		domainshared.Some(domaincalendar.NewDeltaLink(link)), 10,
	)}
}

func TestSyncViewByDeltaAllowsWrites(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{
		page("next-1", false, 100, upsert(t, f.view, "a")),
		page("done", true, 100, upsert(t, f.view, "b")),
	}
	report, err := f.workflow.SyncView(context.Background(), f.view)
	if err != nil || report.ResponseCount != 2 {
		t.Fatalf("SyncView() = %+v, %v", report, err)
	}
	snapshot, err := f.workflow.LoadCachedView(context.Background(), f.view)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Events) != 2 || snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("snapshot = %v events, readiness %v", len(snapshot.Events), snapshot.WriteReadiness)
	}
	redacttest.AssertHides(t, snapshot, "Synthetic")
}

func TestSyncViewBySnapshot(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	f.provider.Strategy = appcalendar.SyncBySnapshot
	event := f.event(t)
	f.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
		return appcalendar.SnapshotResponse{Occurrences: []domaincalendar.Occurrence{event}, ResponseBytes: 100}, nil
	}
	if _, err := f.workflow.SyncView(context.Background(), f.view); err != nil {
		t.Fatalf("SyncView() error = %v", err)
	}
	state, _ := f.cache.State(f.view)
	if state.Mode() != appcalendar.SyncSnapshot || f.provider.Count("CalendarDeltaPage") != 0 {
		t.Fatalf("snapshot sync stored mode %v", state.Mode())
	}
	if f.recovery.CalendarWriteReadiness(f.view) != appshared.CalendarWriteReady {
		t.Fatal("snapshot sync did not allow writes")
	}

	f.provider.Snapshot = func(domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
		return appcalendar.SnapshotResponse{ResponseBytes: appshared.MaxSyncResponseBytes + 1}, nil
	}
	if _, err := f.workflow.SyncView(context.Background(), f.view); !errors.Is(err, appshared.ErrResponseLimitExceeded) {
		t.Fatalf("oversized SyncView() error = %v", err)
	}
}

func TestSyncViewReplacementScan(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{reset("reset-1"), page("done-2", true, 10, upsert(t, f.view, "fresh"))}
	if _, err := f.workflow.SyncView(context.Background(), f.view); err != nil {
		t.Fatalf("SyncView() error = %v", err)
	}
	if f.cache.Count("BeginCalendarFullResync") != 1 {
		t.Fatal("replacement scan not started")
	}
	state, _ := f.cache.State(f.view)
	if state.ReplacementActive() {
		t.Fatal("completed replacement still active")
	}
}

func rejectedCursorFixture(t *testing.T) *calendarFixture {
	t.Helper()
	f := newCalendarFixture(t)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{page("saved", true, 10, upsert(t, f.view, "old"))}
	f.synced(t)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{{Err: appshared.ErrDeltaCursorRejected}}
	if _, err := f.workflow.SyncView(context.Background(), f.view); !errors.Is(err, appshared.ErrDeltaCursorRejected) {
		t.Fatalf("SyncView() error = %v, want ErrDeltaCursorRejected", err)
	}
	return f
}

func eventIDs(t *testing.T, f *calendarFixture) []string {
	t.Helper()
	snapshot, err := f.workflow.LoadCachedView(context.Background(), f.view)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(snapshot.Events))
	for _, event := range snapshot.Events {
		ids = append(ids, event.ID().Value())
	}
	return ids
}

func TestRebuildViewReplacesTheSnapshotFromAFreshInitialRequest(t *testing.T) {
	t.Parallel()
	f := rejectedCursorFixture(t)
	if got := eventIDs(t, f); len(got) != 1 || got[0] != "event-old" {
		t.Fatalf("a rejected cursor changed the snapshot: %v", got)
	}
	syncs := len(f.provider.DeltaRequests)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{
		page("next", false, 10, upsert(t, f.view, "fresh")),
		page("done", true, 10, upsert(t, f.view, "fresh-2")),
	}
	report, err := f.workflow.RebuildView(context.Background(), f.view)
	if err != nil || report.ResponseCount != 2 {
		t.Fatalf("RebuildView() = %+v, %v", report, err)
	}
	if f.cache.Count("BeginCalendarFullResync") != 1 {
		t.Fatal("rebuild did not use the replacement scan")
	}
	requests := f.provider.DeltaRequests[syncs:]
	if len(requests) != 2 || requests[0].IsSome() || !requests[1].IsSome() {
		t.Fatalf("rebuild requests = %v, want an initial request then a continuation", requests)
	}
	if got := eventIDs(t, f); len(got) != 2 {
		t.Fatalf("rebuilt events = %v, want only the replacement events", got)
	}
	state, _ := f.cache.State(f.view)
	if state.ReplacementActive() {
		t.Fatal("completed rebuild left the replacement active")
	}
	snapshot, err := f.workflow.LoadCachedView(context.Background(), f.view)
	if err != nil || snapshot.WriteReadiness != appshared.CalendarWriteReady {
		t.Fatalf("rebuilt view readiness = %v, %v; want writes allowed", snapshot.WriteReadiness, err)
	}
}

func TestRebuildViewKeepsTheSnapshotWhenTheReplacementFails(t *testing.T) {
	t.Parallel()
	f := rejectedCursorFixture(t)
	f.provider.Deltas = []applicationtest.CalendarDeltaStep{
		page("next", false, 10, upsert(t, f.view, "fresh")),
		{Err: appshared.ErrServiceUnavailable},
	}
	if _, err := f.workflow.RebuildView(context.Background(), f.view); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("RebuildView() error = %v, want ErrServiceUnavailable", err)
	}
	if got := eventIDs(t, f); len(got) != 1 || got[0] != "event-old" {
		t.Fatalf("a failed rebuild changed the visible snapshot: %v", got)
	}
	if f.provider.Count("CalendarDeltaPage") != 4 {
		t.Fatalf("rebuild retried automatically: %d delta requests", f.provider.Count("CalendarDeltaPage"))
	}
	snapshot, err := f.workflow.LoadCachedView(context.Background(), f.view)
	if err != nil || snapshot.WriteReadiness == appshared.CalendarWriteReady {
		t.Fatalf("failed rebuild readiness = %v, %v; want writes blocked", snapshot.WriteReadiness, err)
	}
}

func TestRebuildViewGuards(t *testing.T) {
	t.Parallel()
	t.Run("another account", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t)
		foreign := applicationtest.View(applicationtest.AccountID("other"))
		if _, err := f.workflow.RebuildView(context.Background(), foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Fatalf("RebuildView() error = %v", err)
		}
	})
	t.Run("snapshot provider has no cursor to rebuild", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t)
		f.provider.Strategy = appcalendar.SyncBySnapshot
		if _, err := f.workflow.RebuildView(context.Background(), f.view); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("RebuildView() error = %v", err)
		}
		if f.cache.Count("BeginCalendarFullResync") != 0 {
			t.Fatal("unsupported rebuild started a replacement")
		}
	})
}

func TestSyncViewFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		syncedFirst bool
		steps       []applicationtest.CalendarDeltaStep
		want        error
	}{
		{"reset on initial request", false, []applicationtest.CalendarDeltaStep{reset("r")}, appshared.ErrInvalidResponse},
		{"repeated reset", true, []applicationtest.CalendarDeltaStep{reset("r1"), reset("r2")}, appshared.ErrRepeatedDeltaReset},
		{"repeated cursor", false, []applicationtest.CalendarDeltaStep{page("same", false, 1), page("same", false, 1)}, appshared.ErrRepeatedCursor},
		{"oversized page", false, []applicationtest.CalendarDeltaStep{page("done", true, appshared.MaxSyncResponseBytes+1)}, appshared.ErrResponseLimitExceeded},
		{"provider error", false, []applicationtest.CalendarDeltaStep{{Err: appshared.ErrServiceUnavailable}}, appshared.ErrServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newCalendarFixture(t)
			if test.syncedFirst {
				f.synced(t)
				f.recovery.Reset()
			}
			f.provider.Deltas = test.steps
			if _, err := f.workflow.SyncView(context.Background(), f.view); !errors.Is(err, test.want) {
				t.Fatalf("SyncView() error = %v, want %v", err, test.want)
			}
			if f.recovery.CalendarWriteReadiness(f.view) == appshared.CalendarWriteReady {
				t.Fatal("failed sync allowed writes")
			}
		})
	}
}

func TestWritesRequireSyncedViewAndNoReplacement(t *testing.T) {
	t.Parallel()
	t.Run("view not synced", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t)
		if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New")); !errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if _, found := f.cache.Pending(); found || f.writes() != 0 {
			t.Fatal("unsynced write staged or dispatched")
		}
	})
	t.Run("active replacement", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.Deltas = []applicationtest.CalendarDeltaStep{reset("r"), {Err: appshared.ErrServiceUnavailable}}
		if _, err := f.workflow.SyncView(context.Background(), f.view); err == nil {
			t.Fatal("interrupted replacement sync succeeded")
		}
		snapshot, err := f.workflow.LoadCachedView(context.Background(), f.view)
		if err != nil || snapshot.WriteReadiness != appshared.CalendarAccountSyncRequired {
			t.Fatalf("readiness = %v, %v", snapshot.WriteReadiness, err)
		}
		if _, err := f.workflow.DeleteEvent(context.Background(), applicationtest.Versioned(f.event(t))); !errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired) {
			t.Fatalf("DeleteEvent() error = %v", err)
		}
	})
}

func TestUnsupportedCalendarWritesDispatchNothing(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.Capabilities = domainaccount.ViewOnlyCalendarCapabilities()
	versioned := applicationtest.Versioned(f.event(t))
	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("CreateEvent() error = %v", err)
	}
	if _, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(versioned, "Moved")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if _, err := f.workflow.DeleteEvent(context.Background(), versioned); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("DeleteEvent() error = %v", err)
	}
	if _, found := f.cache.Pending(); found || f.cache.Marked(f.view) || f.writes() != 0 {
		t.Fatal("unsupported write left a marker or reached the provider")
	}
}

func TestCreateEventOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("cached", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		stagedAtDispatch := false
		f.provider.CreateFn = func(creation domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			_, stagedAtDispatch = f.cache.Pending()
			return applicationtest.CreatedOccurrence(creation, "new"), nil
		}
		outcome, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New"))
		if err != nil || outcome.Kind != appcalendar.CreationCached {
			t.Fatalf("CreateEvent() = %v, %v", outcome.Kind, err)
		}
		if !stagedAtDispatch {
			t.Fatal("creation was not staged before dispatch")
		}
		if _, found := f.cache.Pending(); found {
			t.Fatal("cached creation kept its marker")
		}
	})
	t.Run("rejected", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrEventCreationRejected
		}
		outcome, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New"))
		if err != nil || outcome.Kind != appcalendar.CreationRejected {
			t.Fatalf("CreateEvent() = %v, %v", outcome.Kind, err)
		}
		if _, found := f.cache.Pending(); found {
			t.Fatal("rejected creation kept its marker")
		}
	})
	t.Run("unknown keeps marker and recovers without resending", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return domaincalendar.Occurrence{}, appcalendar.ErrCreationOutcomeUnknown
		}
		creation := applicationtest.Creation(f.view, "New")
		if _, err := f.workflow.CreateEvent(context.Background(), creation); !errors.Is(err, appcalendar.ErrCreationOutcomeUnknown) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if pending, found := f.cache.Pending(); !found || pending.IsRejected() {
			t.Fatal("uncertain creation lost its marker")
		}
		if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "Other")); !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
			t.Fatalf("second creation error = %v, want ErrCreationAlreadyPending", err)
		}
		outcome, err := f.workflow.CreateEvent(context.Background(), creation)
		if err != nil || outcome.Kind != appcalendar.CreationCached {
			t.Fatalf("CreateEvent(same) = %v, %v", outcome.Kind, err)
		}
		if f.provider.Count("CreateEvent") != 1 || f.provider.Count("RecoverEventCreation") != 1 {
			t.Fatal("an existing creation was resent instead of recovered")
		}
	})
	t.Run("confirmed but not cached", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.cache.Fail("CommitEventCreation", appshared.ErrCacheUnavailable)
		outcome, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New"))
		if err != nil || outcome.Kind != appcalendar.CreationConfirmedButNotCached || !errors.Is(outcome.CacheErr, appshared.ErrCacheUnavailable) {
			t.Fatalf("CreateEvent() = %+v, %v", outcome, err)
		}
		if _, found := f.cache.Pending(); !found {
			t.Fatal("uncached creation lost its marker")
		}
	})
	t.Run("mismatched confirmation", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.CreateFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
			return f.event(t), nil
		}
		if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(f.view, "New")); !errors.Is(err, appcalendar.ErrInvalidConfirmation) {
			t.Fatalf("CreateEvent() error = %v", err)
		}
		if _, found := f.cache.Pending(); !found {
			t.Fatal("unconfirmed creation lost its marker")
		}
	})
}

func TestRecoverAndDiscardEventCreation(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	creation := applicationtest.Creation(f.view, "New")
	if _, err := f.workflow.RecoverEventCreation(context.Background(), creation); !errors.Is(err, appcalendar.ErrPendingCreationNotFound) {
		t.Fatalf("RecoverEventCreation(absent) error = %v", err)
	}
	f.cache.SeedPendingCreation(domaincalendar.UnresolvedEventCreation(creation))
	f.provider.RecoverFn = func(domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
		return domaincalendar.Occurrence{}, appcalendar.ErrEventCreationRejected
	}
	outcome, err := f.workflow.RecoverEventCreation(context.Background(), creation)
	if err != nil || outcome.Kind != appcalendar.CreationRejected || f.provider.Count("CreateEvent") != 0 {
		t.Fatalf("RecoverEventCreation() = %v, %v", outcome.Kind, err)
	}

	f.cache.SeedPendingCreation(domaincalendar.RejectedEventCreation(creation))
	if err := f.workflow.DiscardRejectedEventCreation(context.Background(), creation); err != nil {
		t.Fatalf("DiscardRejectedEventCreation() error = %v", err)
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("discarded creation still pending")
	}
}

func TestUpdateEventMarkerRules(t *testing.T) {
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
		{"deadline", context.DeadlineExceeded, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newCalendarFixture(t).synced(t)
			markedAtDispatch := false
			f.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
				markedAtDispatch = f.cache.Marked(f.view)
				if test.err != nil {
					return domaincalendar.Occurrence{}, test.err
				}
				return applicationtest.UpdatedOccurrence(update), nil
			}
			_, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(applicationtest.Versioned(f.event(t)), "Moved"))
			if !errors.Is(err, test.err) || (test.err == nil) != (err == nil) {
				t.Fatalf("UpdateEvent() error = %v, want %v", err, test.err)
			}
			if !markedAtDispatch {
				t.Fatal("write marker not committed before dispatch")
			}
			if got := f.cache.Marked(f.view); got != test.wantMarker {
				t.Fatalf("marker = %t, want %t", got, test.wantMarker)
			}
			if !test.wantMarker {
				return
			}
			_, err = f.workflow.UpdateEvent(context.Background(), applicationtest.Update(applicationtest.Versioned(f.event(t)), "Again"))
			if !errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired) || f.provider.Count("UpdateEvent") != 1 {
				t.Fatalf("retry error = %v; an uncertain update must not be retried", err)
			}
			f.synced(t)
			if f.cache.Marked(f.view) {
				t.Fatal("view sync did not clear the marker")
			}
		})
	}
}

func TestUpdateEventRejectsMismatchedConfirmation(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	f.provider.UpdateFn = func(domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) { return f.event(t), nil }
	if _, err := f.workflow.UpdateEvent(context.Background(), applicationtest.Update(applicationtest.Versioned(f.event(t)), "Moved")); !errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation) {
		t.Fatalf("UpdateEvent() error = %v", err)
	}
	if !f.cache.Marked(f.view) {
		t.Fatal("unconfirmed update cleared its marker")
	}
}

func TestDeleteEventMarkerRules(t *testing.T) {
	t.Parallel()
	t.Run("confirmed", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		outcome, err := f.workflow.DeleteEvent(context.Background(), applicationtest.Versioned(f.event(t)))
		if err != nil || outcome.CacheErr != nil || f.cache.Marked(f.view) {
			t.Fatalf("DeleteEvent() = %+v, %v, marker %t", outcome, err, f.cache.Marked(f.view))
		}
	})
	t.Run("unknown", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.provider.DeleteFn = func(domaincalendar.VersionedEvent) error { return appcalendar.ErrDeleteOutcomeUnknown }
		if _, err := f.workflow.DeleteEvent(context.Background(), applicationtest.Versioned(f.event(t))); !errors.Is(err, appcalendar.ErrDeleteOutcomeUnknown) {
			t.Fatalf("DeleteEvent() error = %v", err)
		}
		if !f.cache.Marked(f.view) {
			t.Fatal("uncertain delete cleared its marker")
		}
	})
	t.Run("marker commit failure dispatches nothing", func(t *testing.T) {
		t.Parallel()
		f := newCalendarFixture(t).synced(t)
		f.cache.Fail("MarkCalendarWriteSyncRequired", appshared.ErrCacheUnavailable)
		if _, err := f.workflow.DeleteEvent(context.Background(), applicationtest.Versioned(f.event(t))); !errors.Is(err, appshared.ErrCacheUnavailable) {
			t.Fatalf("DeleteEvent() error = %v", err)
		}
		if f.writes() != 0 {
			t.Fatal("delete dispatched without a durable marker")
		}
	})
}

func TestLoadVersionedEventValidatesIdentity(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	event := f.event(t)
	if versioned, err := f.workflow.LoadVersionedEvent(context.Background(), event); err != nil || versioned.Occurrence().ID() != event.ID() {
		t.Fatalf("LoadVersionedEvent() error = %v", err)
	}
	f.provider.LoadFn = func(domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error) {
		start := f.view.Range().Start()
		return applicationtest.Versioned(applicationtest.Occurrence(f.view, "other", "x", start, start.Add(time.Hour))), nil
	}
	if _, err := f.workflow.LoadVersionedEvent(context.Background(), event); !errors.Is(err, appcalendar.ErrInvalidVersionedEvent) {
		t.Fatalf("LoadVersionedEvent(other) error = %v", err)
	}
}

func TestCalendarWorkflowRejectsForeignViews(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t)
	foreign := applicationtest.View(applicationtest.AccountID("other"))
	if _, err := f.workflow.SyncView(context.Background(), foreign); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SyncView(foreign) error = %v", err)
	}
	if _, err := f.workflow.CreateEvent(context.Background(), applicationtest.Creation(foreign, "x")); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("CreateEvent(foreign) error = %v", err)
	}
}

func TestConcurrentCalendarWritesAreSerialized(t *testing.T) {
	t.Parallel()
	f := newCalendarFixture(t).synced(t)
	var active, overlaps atomic.Int32
	enter := func() func() {
		if active.Add(1) > 1 {
			overlaps.Add(1)
		}
		return func() { active.Add(-1) }
	}
	f.provider.UpdateFn = func(update domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
		defer enter()()
		return applicationtest.UpdatedOccurrence(update), nil
	}
	f.provider.DeleteFn = func(domaincalendar.VersionedEvent) error {
		defer enter()()
		return nil
	}
	ctx := context.Background()
	versioned := applicationtest.Versioned(f.event(t))
	var wg sync.WaitGroup
	for worker := range 32 {
		wg.Go(func() {
			for round := range 20 {
				var err error
				switch (worker + round) % 3 {
				case 0:
					_, err = f.workflow.UpdateEvent(ctx, applicationtest.Update(versioned, "Moved"))
				case 1:
					_, err = f.workflow.DeleteEvent(ctx, versioned)
				default:
					_, err = f.workflow.SyncView(ctx, f.view)
				}
				if err != nil && !errors.Is(err, appshared.ErrOperationInProgress) {
					t.Errorf("unexpected error: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if overlaps.Load() != 0 {
		t.Fatalf("%d calendar writes overlapped", overlaps.Load())
	}
}

func TestHasUnresolvedCreationReadsTheMarkerWithoutChangingIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newCalendarFixture(t).synced(t)
	creation := applicationtest.Creation(f.view, "New")

	if got, err := f.workflow.HasUnresolvedCreation(ctx); err != nil || got {
		t.Fatalf("HasUnresolvedCreation(none) = %v, %v; want false", got, err)
	}
	f.cache.SeedPendingCreation(domaincalendar.RejectedEventCreation(creation))
	if got, err := f.workflow.HasUnresolvedCreation(ctx); err != nil || got {
		t.Fatalf("HasUnresolvedCreation(rejected) = %v, %v; want false, a rejection is resolved", got, err)
	}
	f.cache.SeedPendingCreation(domaincalendar.UnresolvedEventCreation(creation))
	if got, err := f.workflow.HasUnresolvedCreation(ctx); err != nil || !got {
		t.Fatalf("HasUnresolvedCreation(unresolved) = %v, %v; want true", got, err)
	}
	if _, found := f.cache.Pending(); !found {
		t.Fatal("the check removed the marker")
	}
	f.cache.Fail("PendingEventCreation", appshared.ErrCacheUnavailable)
	if _, err := f.workflow.HasUnresolvedCreation(ctx); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("HasUnresolvedCreation(cache down) error = %v, want the cache error", err)
	}
}
