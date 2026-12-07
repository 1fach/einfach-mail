package mail_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// seedDeleted caches n synthetic messages in Deleted Items and returns their ids.
func (f *mailFixture) seedDeleted(n int) []domainshared.MessageID {
	ids := make([]domainshared.MessageID, n)
	for i := range ids {
		ids[i] = applicationtest.MessageID(fmt.Sprintf("trashed-%02d", i))
		f.cache.SeedMessage(
			applicationtest.Message(f.deleted, ids[i], domainmail.ReadStateRead),
			domainshared.None[domainmail.MessageBody](),
		)
	}
	return ids
}

func (f *mailFixture) emptyWrites() int {
	count := 0
	for _, call := range f.provider.Calls() {
		if call == "EmptyFolder" {
			count++
		}
	}
	return count
}

func (f *mailFixture) cachedCount(ids []domainshared.MessageID) int {
	n := 0
	for _, id := range ids {
		if _, _, found := f.cache.Entry(f.deleted, id); found {
			n++
		}
	}
	return n
}

func itemsReport(t *testing.T, deleted, failed, uncertain, notAttempted int) appmail.EmptyFolderReport {
	t.Helper()
	counts, err := appmail.NewEmptyFolderCounts(deleted, failed, uncertain, notAttempted)
	if err != nil {
		t.Fatalf("NewEmptyFolderCounts() error = %v", err)
	}
	return appmail.EmptyItemsReport(counts)
}

func TestEmptyFolderCountsRejectImpossibleCounts(t *testing.T) {
	t.Parallel()
	for name, c := range map[string][4]int{
		"negative": {-1, 0, 0, 0},
		"nothing":  {0, 0, 0, 0},
	} {
		if _, err := appmail.NewEmptyFolderCounts(c[0], c[1], c[2], c[3]); !errors.Is(err, appshared.ErrInvalidResponse) {
			t.Errorf("%s: error = %v, want ErrInvalidResponse", name, err)
		}
	}
	counts, err := appmail.NewEmptyFolderCounts(5, 2, 1, 4)
	if err != nil || counts.Total() != 12 || counts.Deleted() != 5 || counts.Failed() != 2 || counts.Uncertain() != 1 || counts.NotAttempted() != 4 {
		t.Fatalf("counts = %+v, %v", counts, err)
	}
}

func TestEmptyDeletedItemsCommitsTheFolderMarkerBeforeDispatchThenClearsTheCacheAfterConfirmation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedDeleted(3)
	var markerAtDispatch bool
	var rowsAtDispatch int
	f.provider.OnWrite = func(method string) {
		if method != "EmptyFolder" {
			return
		}
		markerAtDispatch = f.cache.WriteMarker(f.deleted)
		rowsAtDispatch = f.cachedCount(ids)
	}

	outcome, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("EmptyDeletedItems() = %+v, %v", outcome, err)
	}
	if !markerAtDispatch {
		t.Fatal("the recovery marker was not committed before the provider request")
	}
	if rowsAtDispatch != 3 {
		t.Fatalf("%d of 3 rows survived until dispatch; the cache must not change before the server confirms", rowsAtDispatch)
	}
	if got := f.cachedCount(ids); got != 0 {
		t.Fatalf("%d confirmed-deleted rows are still cached", got)
	}
	if f.cache.WriteMarker(f.deleted) {
		t.Fatal("a confirmed empty left the folder marker behind")
	}
	if !outcome.CacheCleared || outcome.SyncRequired {
		t.Fatalf("outcome = %+v, want the cache cleared and no sync required", outcome)
	}
	if got := f.emptyWrites(); got != 1 {
		t.Fatalf("provider requests = %d, want 1", got)
	}
}

// This is a folder operation: the server holds messages the 90-day cache never
// downloaded, so an empty cache does not stop it. The per-message uncached
// guard of slice (a) does not apply.
func TestEmptyDeletedItemsDoesNotRequireCachedMessages(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return itemsReport(t, 7, 0, 0, 0), nil
	}

	outcome, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
	if err != nil {
		t.Fatalf("EmptyDeletedItems() error = %v", err)
	}
	if got := f.emptyWrites(); got != 1 || !outcome.CacheCleared {
		t.Fatalf("requests = %d, outcome = %+v; an empty cache must still empty the server folder", got, outcome)
	}
}

func TestEmptyDeletedItemsRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *mailFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(
				domainaccount.MailActionDelete, domainaccount.MailActionPermanentDelete, domainaccount.MailActionSetReadState,
			)
			_, err := f.workflow.EmptyDeletedItems(ctx, f.deleted)
			return err
		}},
		"inbox": {appmail.ErrEmptyFolderScope, func(f *mailFixture) error {
			_, err := f.workflow.EmptyDeletedItems(ctx, f.inbox)
			return err
		}},
		"ordinary folder": {appmail.ErrEmptyFolderScope, func(f *mailFixture) error {
			_, err := f.workflow.EmptyDeletedItems(ctx, f.custom)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *mailFixture) error {
			other := applicationtest.FolderRef(applicationtest.AccountID("other"), "deleted")
			_, err := f.workflow.EmptyDeletedItems(ctx, other)
			return err
		}},
		"folder already blocked by a marker": {appmail.ErrFolderSyncRequired, func(f *mailFixture) error {
			if err := f.cache.RequireFolderWriteSync(ctx, f.deleted); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.EmptyDeletedItems(ctx, f.deleted)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.seedDeleted(2)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := f.emptyWrites(); got != 0 {
				t.Fatalf("a refused empty reached the provider %d times", got)
			}
			if name != "folder already blocked by a marker" && f.cache.WriteMarker(f.deleted) {
				t.Fatal("a refused empty committed a recovery marker")
			}
		})
	}
}

func TestEmptyDeletedItemsNeedsAccountSyncFirst(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.seedDeleted(1)
	_, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
	if !errors.Is(err, appmail.ErrAccountSyncRequired) {
		t.Fatalf("error = %v, want ErrAccountSyncRequired", err)
	}
	if f.emptyWrites() != 0 {
		t.Fatal("an unsynced account reached the provider")
	}
}

func TestEmptyDeletedItemsInterpretsEveryReport(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		report       func(t *testing.T) appmail.EmptyFolderReport
		wantCleared  bool
		wantMarker   bool
		wantSync     bool
		wantRowsKept int
	}{
		{
			name:        "server folder was already empty: stale cached rows go",
			report:      func(*testing.T) appmail.EmptyFolderReport { return appmail.NothingToEmptyReport() },
			wantCleared: true,
		},
		{
			name:        "whole folder emptied without counts",
			report:      func(*testing.T) appmail.EmptyFolderReport { return appmail.FolderEmptiedReport() },
			wantCleared: true,
		},
		{
			name:        "every message deleted",
			report:      func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 9, 0, 0, 0) },
			wantCleared: true,
		},
		{
			name:         "nothing deleted and every request refused: the folder is untouched",
			report:       func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 4, 0, 5) },
			wantRowsKept: 3,
		},
		{
			name:         "some deleted, some refused: sync decides",
			report:       func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 4, 1, 0, 4) },
			wantMarker:   true,
			wantSync:     true,
			wantRowsKept: 3,
		},
		{
			name:         "uncertain only: sync decides",
			report:       func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 0, 20, 5) },
			wantMarker:   true,
			wantSync:     true,
			wantRowsKept: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedDeleted(3)
			f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) { return tc.report(t), nil }

			outcome, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
			if err != nil || outcome.CacheErr != nil {
				t.Fatalf("EmptyDeletedItems() = %+v, %v", outcome, err)
			}
			if outcome.CacheCleared != tc.wantCleared || outcome.SyncRequired != tc.wantSync {
				t.Fatalf("outcome = %+v, want cleared %t, sync %t", outcome, tc.wantCleared, tc.wantSync)
			}
			if got := f.cache.WriteMarker(f.deleted); got != tc.wantMarker {
				t.Fatalf("marker = %t, want %t", got, tc.wantMarker)
			}
			if got := f.cachedCount(ids); got != tc.wantRowsKept {
				t.Fatalf("cached rows = %d, want %d", got, tc.wantRowsKept)
			}
		})
	}
}

func TestEmptyDeletedItemsDefiniteFailureClearsTheMarkerAndKeepsTheRows(t *testing.T) {
	t.Parallel()
	tooLarge := &appmail.EmptyFolderTooLargeError{Limit: 5000}
	for name, cause := range map[string]error{
		"access denied": appshared.ErrAccessDenied,
		"too large":     tooLarge,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedDeleted(2)
			f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) { return appmail.EmptyFolderReport{}, cause }

			_, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
			if !errors.Is(err, cause) {
				t.Fatalf("error = %v, want %v", err, cause)
			}
			var got *appmail.EmptyFolderTooLargeError
			if name == "too large" && (!errors.As(err, &got) || got.Limit != 5000) {
				t.Fatalf("error %v lost the limit", err)
			}
			if errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown) {
				t.Fatalf("a definite failure was reported as unknown: %v", err)
			}
			if f.cache.WriteMarker(f.deleted) {
				t.Fatal("a definite failure left the folder blocked")
			}
			if f.cachedCount(ids) != 2 {
				t.Fatal("a failed empty changed the cache")
			}
		})
	}
}

func TestEmptyDeletedItemsUncertainOutcomeKeepsMarkerAndRowsAndIsNeverReplayed(t *testing.T) {
	t.Parallel()
	for name, cause := range map[string]error{
		"provider says unknown": appmail.ErrEmptyFolderOutcomeUnknown,
		"cancelled":             context.Canceled,
		"deadline":              context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedDeleted(2)
			f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) { return appmail.EmptyFolderReport{}, cause }

			_, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
			if !errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown) {
				t.Fatalf("error = %v, want unknown outcome", err)
			}
			if !f.cache.WriteMarker(f.deleted) {
				t.Fatal("an uncertain outcome must keep the durable marker")
			}
			if f.cachedCount(ids) != 2 {
				t.Fatal("an uncertain outcome changed the cache")
			}

			f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) { return appmail.FolderEmptiedReport(), nil }
			if _, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted); !errors.Is(err, appmail.ErrFolderSyncRequired) {
				t.Fatalf("second request error = %v, want ErrFolderSyncRequired", err)
			}
			if got := f.emptyWrites(); got != 1 {
				t.Fatalf("provider requests = %d, want exactly 1", got)
			}
		})
	}
}

func TestEmptyDeletedItemsCacheFailureAfterConfirmationKeepsTheFolderBlocked(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.seedDeleted(2)
	cacheErr := errors.New("synthetic cache failure")
	f.cache.Fail("RemoveCachedFolderMessages", cacheErr)

	outcome, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
	if err != nil {
		t.Fatalf("a confirmed empty returned %v; the server result is not an error", err)
	}
	if !errors.Is(outcome.CacheErr, cacheErr) || outcome.CacheCleared {
		t.Fatalf("outcome = %+v, want the cache failure and no clear", outcome)
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("the folder must stay blocked until a sync reconciles the stale rows")
	}
}

// After an unsettled empty the next complete delta round decides each message:
// a removed one was deleted, a message the round does not remove is still there.
func TestEmptyDeletedItemsReconcilesOnTheNextSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedDeleted(3)
	f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		return itemsReport(t, 0, 0, 20, 0), nil
	}
	if _, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted); err != nil {
		t.Fatalf("EmptyDeletedItems() error = %v", err)
	}
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.deleted: {deltaPage("deleted-done", true, 100,
			domainmail.NewRemovedChange(ids[0]), domainmail.NewRemovedChange(ids[1]))},
	}

	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart.Add(time.Hour), nil); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	if f.cache.WriteMarker(f.deleted) {
		t.Fatal("a complete delta round did not clear the marker")
	}
	if got := f.cachedCount(ids); got != 1 {
		t.Fatalf("cached rows after sync = %d, want 1 (the message the server kept)", got)
	}
}

func TestEmptyDeletedItemsHoldsTheFolderReservationForTheWholeDispatch(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedDeleted(2)
	entered, release := make(chan struct{}), make(chan struct{})
	f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) {
		close(entered)
		<-release
		return appmail.FolderEmptiedReport(), nil
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.EmptyDeletedItems(ctx, f.deleted)
		done <- err
	}()
	<-entered

	for name, run := range map[string]func() error{
		"move": func() error {
			_, err := f.workflow.MoveMessage(ctx, f.deleted, ids[0], f.custom)
			return err
		},
		"read state": func() error {
			_, err := f.workflow.SetMessageReadState(ctx, f.deleted, ids[0], domainmail.ReadStateUnread)
			return err
		},
		"permanent delete of one message": func() error {
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, ids[0])
			return err
		},
		"move into the folder": func() error {
			_, err := f.workflow.MoveMessage(ctx, f.inbox, f.message, f.deleted)
			return err
		},
		"second empty": func() error {
			_, err := f.workflow.EmptyDeletedItems(ctx, f.deleted)
			return err
		},
		"mark folder read": func() error {
			_, err := f.workflow.MarkFolderRead(ctx, f.deleted)
			return err
		},
		"account sync": func() error {
			_, err := f.workflow.SynchronizeAccount(ctx, syncStart, nil)
			return err
		},
	} {
		if err := run(); !errors.Is(err, appshared.ErrOperationInProgress) {
			t.Errorf("%s during dispatch: error = %v, want ErrOperationInProgress", name, err)
		}
	}
	if got := f.emptyWrites(); got != 1 {
		t.Errorf("provider requests during dispatch = %d, want 1", got)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("EmptyDeletedItems() error = %v", err)
	}
}

// A provider that answers success with a report of no known shape settled
// nothing: the cache and the marker stay for the next sync to decide.
func TestEmptyDeletedItemsReportOfNoKnownShapeSettlesNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedDeleted(2)
	f.provider.EmptyFolderFn = func() (appmail.EmptyFolderReport, error) { return appmail.EmptyFolderReport{}, nil }

	outcome, err := f.workflow.EmptyDeletedItems(context.Background(), f.deleted)
	if err != nil || outcome.CacheCleared || !outcome.SyncRequired {
		t.Fatalf("outcome = %+v, %v; want sync required and nothing cleared", outcome, err)
	}
	if !f.cache.WriteMarker(f.deleted) || f.cachedCount(ids) != 2 {
		t.Fatal("an unreadable report must keep the marker and the rows")
	}
}
