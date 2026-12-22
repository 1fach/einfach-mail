package mail_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// emptyFolderFixture adds Drafts and Sent Items so every well-known role resolves.
func newEmptyFolderFixture(t *testing.T) (*mailFixture, domainmail.FolderReference, domainmail.FolderReference) {
	t.Helper()
	f := newMailFixture(t)
	drafts := applicationtest.FolderRef(f.account, "drafts")
	sent := applicationtest.FolderRef(f.account, "sent")
	f.provider.Folders = append(f.provider.Folders,
		applicationtest.Folder(drafts, domainshared.Some(domainmail.FolderKindDrafts)),
		applicationtest.Folder(sent, domainshared.Some(domainmail.FolderKindSentItems)),
	)
	f.provider.WellKnown[domainmail.FolderKindDrafts] = drafts
	f.provider.WellKnown[domainmail.FolderKindSentItems] = sent
	return f.synced(t), drafts, sent
}

func (f *mailFixture) emptyToDeletedWrites() int {
	return f.provider.Count("EmptyFolderToDeletedItems")
}

func (f *mailFixture) seedFolder(folder domainmail.FolderReference, n int) []domainshared.MessageID {
	ids := make([]domainshared.MessageID, n)
	for i := range ids {
		ids[i] = applicationtest.MessageID(fmt.Sprintf("seed-%s-%02d", folder.FolderID().Value(), i))
		f.cache.SeedMessage(
			applicationtest.Message(folder, ids[i], domainmail.ReadStateRead),
			domainshared.None[domainmail.MessageBody](),
		)
	}
	return ids
}

func (f *mailFixture) cachedIn(folder domainmail.FolderReference, ids []domainshared.MessageID) int {
	n := 0
	for _, id := range ids {
		if _, _, found := f.cache.Entry(folder, id); found {
			n++
		}
	}
	return n
}

func TestEmptyFolderMovesDirectMessagesToDeletedItemsWithBothMarkersCommittedFirst(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedFolder(f.custom, 3)
	var sourceMarker, destinationMarker bool
	var rowsAtDispatch int
	f.provider.OnWrite = func(method string) {
		if method != "EmptyFolderToDeletedItems" {
			return
		}
		sourceMarker, destinationMarker = f.cache.WriteMarker(f.custom), f.cache.WriteMarker(f.deleted)
		rowsAtDispatch = f.cachedIn(f.custom, ids)
	}

	outcome, err := f.workflow.EmptyFolder(context.Background(), f.custom)
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("EmptyFolder() = %+v, %v", outcome, err)
	}
	if !sourceMarker || !destinationMarker {
		t.Fatalf("markers at dispatch: source %t, Deleted Items %t; both must be committed first", sourceMarker, destinationMarker)
	}
	if rowsAtDispatch != 3 {
		t.Fatalf("%d of 3 rows survived until dispatch; the cache must not change before the server confirms", rowsAtDispatch)
	}
	if got := f.cachedIn(f.custom, ids); got != 0 || f.cache.WriteMarker(f.custom) {
		t.Fatalf("source keeps %d rows, marker %t after a full empty", got, f.cache.WriteMarker(f.custom))
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("Deleted Items lost its marker before a sync listed the moved messages")
	}
	if !outcome.CacheCleared || outcome.SyncRequired || !outcome.DestinationSyncRequired {
		t.Fatalf("outcome = %+v, want cache cleared, Deleted Items sync required, source sync not required", outcome)
	}
	if got := f.provider.Count("EmptyFolder"); got != 0 {
		t.Fatalf("the permanent empty ran %d times", got)
	}
	if got := f.emptyToDeletedWrites(); got != 1 {
		t.Fatalf("provider requests = %d, want 1", got)
	}
}

func TestEmptyFolderIsAllowedOnOrdinaryAndNonDeletedWellKnownFolders(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"inbox", "junk", "archive", "drafts", "sent", "custom", "child"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, drafts, sent := newEmptyFolderFixture(t)
			folder := map[string]domainmail.FolderReference{
				"inbox": f.inbox, "junk": f.junk, "archive": f.archive, "drafts": drafts, "sent": sent,
				"custom": f.custom, "child": f.child,
			}[name]
			outcome, err := f.workflow.EmptyFolder(context.Background(), folder)
			if err != nil || !outcome.CacheCleared {
				t.Fatalf("EmptyFolder(%s) = %+v, %v", name, outcome, err)
			}
			if f.emptyToDeletedWrites() != 1 {
				t.Fatalf("EmptyFolder(%s) dispatched %d requests", name, f.emptyToDeletedWrites())
			}
		})
	}
}

func TestEmptyFolderRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	searchFolder := applicationtest.FolderRef(applicationtest.AccountID("mail"), "search")
	oddFolder := applicationtest.FolderRef(applicationtest.AccountID("mail"), "odd")
	hiddenFolder := applicationtest.FolderRef(applicationtest.AccountID("mail"), "hidden")
	tests := []struct {
		name   string
		setup  func(*testing.T, *mailFixture)
		folder func(*mailFixture) domainmail.FolderReference
		want   error
		kind   domainmail.FolderKind
	}{
		{"deleted items", nil, func(f *mailFixture) domainmail.FolderReference { return f.deleted }, appmail.ErrEmptyFolderScope, 0},
		{"capability missing", func(_ *testing.T, f *mailFixture) {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(
				domainaccount.MailActionEmptyDeletedItems, domainaccount.MailActionDeleteFolder,
			)
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appshared.ErrUnsupportedOperation, 0},
		{"another account", nil, func(*mailFixture) domainmail.FolderReference {
			return applicationtest.FolderRef(applicationtest.AccountID("other"), "custom")
		}, appshared.ErrAccountMismatch, 0},
		{"missing folder", nil, func(*mailFixture) domainmail.FolderReference {
			return applicationtest.FolderRef(applicationtest.AccountID("mail"), "missing")
		}, appmail.ErrFolderNotFound, 0},
		{"search folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(searchFolder, false, appmail.FolderEntrySearch))
		}, func(*mailFixture) domainmail.FolderReference { return searchFolder }, appmail.ErrUnsupportedFolderType, 0},
		{"unsupported folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(oddFolder, false, appmail.FolderEntryUnsupported))
		}, func(*mailFixture) domainmail.FolderReference { return oddFolder }, appmail.ErrUnsupportedFolderType, 0},
		{"hidden folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(hiddenFolder, true, appmail.FolderEntryOrdinaryMail))
		}, func(*mailFixture) domainmail.FolderReference { return hiddenFolder }, appmail.ErrFolderNotFound, 0},
		{"kinds unsupported", func(_ *testing.T, f *mailFixture) { f.provider.Kinds = nil },
			func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderKindsUnresolved, 0},
		{"a role stays unresolved", func(_ *testing.T, f *mailFixture) {
			f.provider.Kinds = func() (domainmail.FolderKindResolution, error) { return domainmail.FolderKindResolution{}, nil }
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderKindsUnresolved, 0},
		{"deleted items role absent", func(_ *testing.T, f *mailFixture) {
			f.provider.Kinds = func() (domainmail.FolderKindResolution, error) {
				var resolution domainmail.FolderKindResolution
				for kind := domainmail.FolderKindInbox; kind.Valid(); kind++ {
					resolution.ConfirmAbsent(kind)
				}
				return resolution, nil
			}
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrWellKnownFolderUnavailable, domainmail.FolderKindDeletedItems},
		{"deleted items not cached", func(_ *testing.T, f *mailFixture) {
			var others []domainmail.Folder
			for _, folder := range f.provider.Folders {
				if folder.Reference() != f.deleted {
					others = append(others, folder)
				}
			}
			f.cache.SeedFolders(others...)
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrWellKnownFolderUnavailable, domainmail.FolderKindDeletedItems},
		{"folder not cached", func(_ *testing.T, f *mailFixture) {
			var others []domainmail.Folder
			for _, folder := range f.provider.Folders {
				if folder.Reference() != f.custom {
					others = append(others, folder)
				}
			}
			f.cache.SeedFolders(others...)
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderHierarchyChanged, 0},
		{"source folder blocked by a marker", func(_ *testing.T, f *mailFixture) {
			if err := f.cache.RequireFolderWriteSync(ctx, f.custom); err != nil {
				t.Fatal(err)
			}
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderSyncRequired, 0},
		{"deleted items blocked by a marker", func(_ *testing.T, f *mailFixture) {
			if err := f.cache.RequireFolderWriteSync(ctx, f.deleted); err != nil {
				t.Fatal(err)
			}
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderSyncRequired, 0},
		{"before sync", func(_ *testing.T, f *mailFixture) { f.recovery.MarkMailSyncRequired() },
			func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrAccountSyncRequired, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if test.setup != nil {
				test.setup(t, f)
			}
			markersBefore := f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted)
			_, err := f.workflow.EmptyFolder(ctx, test.folder(f))
			if !errors.Is(err, test.want) {
				t.Fatalf("EmptyFolder() error = %v, want %v", err, test.want)
			}
			if test.kind != 0 {
				var wellKnown *appmail.WellKnownFolderError
				if !errors.As(err, &wellKnown) || wellKnown.Kind != test.kind {
					t.Fatalf("EmptyFolder() error = %v, want a WellKnownFolderError for %v", err, test.kind)
				}
			}
			if f.emptyToDeletedWrites() != 0 || f.writes() != 0 {
				t.Fatal("a refused empty reached the provider")
			}
			if !markersBefore && (f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted)) {
				t.Fatal("a refused empty left a write marker behind")
			}
		})
	}
}

func TestEmptyFolderRechecksTheTargetUnderReservation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		drift func(t *testing.T, f *mailFixture, calls int)
		want  error
	}{
		{"folder disappears", func(t *testing.T, f *mailFixture, calls int) {
			if calls > 1 {
				f.provider.Folders = slices.DeleteFunc(slices.Clone(f.provider.Folders), func(folder domainmail.Folder) bool {
					return folder.Reference() == f.custom || folder.Reference() == f.child
				})
			}
		}, appmail.ErrFolderNotFound},
		{"deleted items changes identity", func(t *testing.T, f *mailFixture, calls int) {
			if calls > 1 {
				other := applicationtest.FolderRef(f.account, "other-deleted")
				f.provider.Kinds = func() (domainmail.FolderKindResolution, error) {
					var resolution domainmail.FolderKindResolution
					resolution.Assign(domainmail.FolderKindDeletedItems, other.FolderID())
					for kind := domainmail.FolderKindInbox; kind.Valid(); kind++ {
						if kind != domainmail.FolderKindDeletedItems {
							resolution.ConfirmAbsent(kind)
						}
					}
					return resolution, nil
				}
			}
		}, appmail.ErrFolderHierarchyChanged},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			calls := 0
			original := f.provider.Hierarchy
			f.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
				calls++
				test.drift(t, f, calls)
				return original()
			}
			_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
			if !errors.Is(err, test.want) {
				t.Fatalf("EmptyFolder() error = %v, want %v", err, test.want)
			}
			if f.emptyToDeletedWrites() != 0 || f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted) {
				t.Fatal("a drifted target reached the provider or left a marker")
			}
		})
	}
}

func TestEmptyFolderRollsBackTheFirstMarkerWhenTheSecondCannotBeCommitted(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	markerErr := errors.New("synthetic marker failure")
	f.cache.FailFolder("RequireFolderWriteSync", f.deleted, markerErr)

	_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
	if !errors.Is(err, markerErr) {
		t.Fatalf("EmptyFolder() error = %v, want the marker failure", err)
	}
	if f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted) {
		t.Fatal("a staging failure left a marker behind")
	}
	if f.emptyToDeletedWrites() != 0 {
		t.Fatal("a staging failure dispatched the request")
	}
}

func TestEmptyFolderKeepsTheFirstMarkerWhenItsRollbackAlsoFails(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	markerErr, clearErr := errors.New("synthetic marker failure"), errors.New("synthetic clear failure")
	f.cache.FailFolder("RequireFolderWriteSync", f.deleted, markerErr)
	f.cache.FailFolder("ClearFolderWriteSyncRequirement", f.custom, clearErr)

	_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
	if !errors.Is(err, markerErr) || !errors.Is(err, clearErr) {
		t.Fatalf("EmptyFolder() error = %v, want both failures", err)
	}
	if !f.cache.WriteMarker(f.custom) || f.emptyToDeletedWrites() != 0 {
		t.Fatal("a failed rollback must leave the source blocked and dispatch nothing")
	}
}

func TestEmptyFolderFirstMarkerFailureStopsBeforeTheSecond(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	markerErr := errors.New("synthetic marker failure")
	f.cache.FailFolder("RequireFolderWriteSync", f.custom, markerErr)
	if _, err := f.workflow.EmptyFolder(context.Background(), f.custom); !errors.Is(err, markerErr) {
		t.Fatalf("EmptyFolder() error = %v, want the marker failure", err)
	}
	if f.cache.WriteMarker(f.deleted) || f.emptyToDeletedWrites() != 0 {
		t.Fatal("the second marker was staged after the first failed")
	}
}

func TestEmptyFolderUncertainOutcomeKeepsBothMarkersAndRowsAndIsNeverReplayed(t *testing.T) {
	t.Parallel()
	for name, cause := range map[string]error{
		"provider says unknown": appmail.ErrEmptyFolderOutcomeUnknown,
		"cancelled":             context.Canceled,
		"deadline":              context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedFolder(f.custom, 2)
			f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) { return appmail.EmptyFolderReport{}, cause }

			_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
			if !errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown) {
				t.Fatalf("EmptyFolder() error = %v, want an unknown outcome", err)
			}
			if !f.cache.WriteMarker(f.custom) || !f.cache.WriteMarker(f.deleted) {
				t.Fatal("an uncertain outcome must keep both durable markers")
			}
			if f.cachedIn(f.custom, ids) != 2 {
				t.Fatal("an uncertain outcome changed the cache")
			}
			f.provider.EmptyToDeletedFn = nil
			if _, err := f.workflow.EmptyFolder(context.Background(), f.custom); !errors.Is(err, appmail.ErrFolderSyncRequired) {
				t.Fatalf("second request error = %v, want ErrFolderSyncRequired", err)
			}
			if got := f.emptyToDeletedWrites(); got != 1 {
				t.Fatalf("provider requests = %d, want exactly 1", got)
			}
		})
	}
}

func TestEmptyFolderDefiniteFailureClearsBothMarkersAndKeepsTheRows(t *testing.T) {
	t.Parallel()
	tooLarge := &appmail.EmptyFolderTooLargeError{Limit: 5000}
	for name, cause := range map[string]error{
		"read receipt risk": appmail.ErrReadReceiptRisk,
		"too large":         tooLarge,
		"access denied":     appshared.ErrAccessDenied,
		"folder not found":  appmail.ErrFolderNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedFolder(f.custom, 2)
			f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) { return appmail.EmptyFolderReport{}, cause }

			_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
			if !errors.Is(err, cause) || errors.Is(err, appmail.ErrEmptyFolderOutcomeUnknown) {
				t.Fatalf("EmptyFolder() error = %v, want the definite %v", err, cause)
			}
			var limit *appmail.EmptyFolderTooLargeError
			if name == "too large" && (!errors.As(err, &limit) || limit.Limit != 5000) {
				t.Fatalf("error %v lost the limit", err)
			}
			if f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted) {
				t.Fatal("a definite failure left a folder blocked")
			}
			if f.cachedIn(f.custom, ids) != 2 {
				t.Fatal("a failed empty changed the cache")
			}
		})
	}
}

func TestEmptyFolderDefiniteFailureReportsAMarkerThatCannotBeCleared(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	clearErr := errors.New("synthetic clear failure")
	f.cache.FailFolder("ClearFolderWriteSyncRequirement", f.deleted, clearErr)
	f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) {
		return appmail.EmptyFolderReport{}, appshared.ErrAccessDenied
	}
	_, err := f.workflow.EmptyFolder(context.Background(), f.custom)
	if !errors.Is(err, appshared.ErrAccessDenied) || !errors.Is(err, clearErr) {
		t.Fatalf("EmptyFolder() error = %v, want the provider and the cache failure", err)
	}
	if f.cache.WriteMarker(f.custom) || !f.cache.WriteMarker(f.deleted) {
		t.Fatal("the source marker must clear and the failing one must stay")
	}
}

func TestEmptyFolderInterpretsEveryReport(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		report         func(t *testing.T) appmail.EmptyFolderReport
		wantCleared    bool
		wantSourceMark bool
		wantDestMark   bool
		wantSync       bool
		wantDestSync   bool
		wantSourceRows int
	}{
		{
			name:        "the folder had no messages: stale rows go and Deleted Items is untouched",
			report:      func(*testing.T) appmail.EmptyFolderReport { return appmail.NothingToEmptyReport() },
			wantCleared: true,
		},
		{
			name:         "the whole folder moved without counts",
			report:       func(*testing.T) appmail.EmptyFolderReport { return appmail.FolderEmptiedReport() },
			wantCleared:  true,
			wantDestMark: true,
			wantDestSync: true,
		},
		{
			name:         "every message moved",
			report:       func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 9, 0, 0, 0) },
			wantCleared:  true,
			wantDestMark: true,
			wantDestSync: true,
		},
		{
			name:           "nothing moved and every request refused: both folders are as they were",
			report:         func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 4, 0, 5) },
			wantSourceRows: 3,
		},
		{
			name:           "some moved, some refused: sync decides both folders",
			report:         func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 4, 1, 0, 4) },
			wantSourceMark: true, wantDestMark: true, wantSync: true, wantDestSync: true, wantSourceRows: 3,
		},
		{
			name:           "uncertain only: sync decides both folders",
			report:         func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 0, 20, 5) },
			wantSourceMark: true, wantDestMark: true, wantSync: true, wantDestSync: true, wantSourceRows: 3,
		},
		{
			name:           "a report of no known shape settles nothing",
			report:         func(*testing.T) appmail.EmptyFolderReport { return appmail.EmptyFolderReport{} },
			wantSourceMark: true, wantDestMark: true, wantSync: true, wantDestSync: true, wantSourceRows: 3,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			ids := f.seedFolder(f.custom, 3)
			f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) { return tc.report(t), nil }

			outcome, err := f.workflow.EmptyFolder(context.Background(), f.custom)
			if err != nil || outcome.CacheErr != nil {
				t.Fatalf("EmptyFolder() = %+v, %v", outcome, err)
			}
			if outcome.CacheCleared != tc.wantCleared || outcome.SyncRequired != tc.wantSync || outcome.DestinationSyncRequired != tc.wantDestSync {
				t.Fatalf("outcome = %+v, want cleared %t, sync %t, destination sync %t",
					outcome, tc.wantCleared, tc.wantSync, tc.wantDestSync)
			}
			if got := f.cache.WriteMarker(f.custom); got != tc.wantSourceMark {
				t.Fatalf("source marker = %t, want %t", got, tc.wantSourceMark)
			}
			if got := f.cache.WriteMarker(f.deleted); got != tc.wantDestMark {
				t.Fatalf("Deleted Items marker = %t, want %t", got, tc.wantDestMark)
			}
			if got := f.cachedIn(f.custom, ids); got != tc.wantSourceRows {
				t.Fatalf("source rows = %d, want %d", got, tc.wantSourceRows)
			}
		})
	}
}

func TestEmptyFolderReportsCacheFailuresAfterConfirmation(t *testing.T) {
	t.Parallel()
	cacheErr := errors.New("synthetic cache failure")
	tests := []struct {
		name         string
		report       func(t *testing.T) appmail.EmptyFolderReport
		fail         func(f *mailFixture)
		wantSync     bool
		wantDestSync bool
		wantSource   bool
		wantDest     bool
		// wantCleared is true only when the rows were dropped and a marker failed.
		wantCleared bool
	}{
		{
			name:       "rows cannot be dropped after a full empty",
			report:     func(*testing.T) appmail.EmptyFolderReport { return appmail.FolderEmptiedReport() },
			fail:       func(f *mailFixture) { f.cache.FailFolder("RemoveCachedFolderMessages", f.custom, cacheErr) },
			wantSource: true, wantDest: true, wantDestSync: true,
		},
		{
			name:       "rows cannot be dropped for an already empty folder",
			report:     func(*testing.T) appmail.EmptyFolderReport { return appmail.NothingToEmptyReport() },
			fail:       func(f *mailFixture) { f.cache.FailFolder("RemoveCachedFolderMessages", f.custom, cacheErr) },
			wantSource: true,
		},
		{
			name:         "Deleted Items marker cannot be cleared for an already empty folder",
			report:       func(*testing.T) appmail.EmptyFolderReport { return appmail.NothingToEmptyReport() },
			fail:         func(f *mailFixture) { f.cache.FailFolder("ClearFolderWriteSyncRequirement", f.deleted, cacheErr) },
			wantDestSync: true, wantDest: true, wantCleared: true,
		},
		{
			name:       "source marker cannot be cleared when nothing moved",
			report:     func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 3, 0, 0) },
			fail:       func(f *mailFixture) { f.cache.FailFolder("ClearFolderWriteSyncRequirement", f.custom, cacheErr) },
			wantSync:   true,
			wantSource: true,
		},
		{
			name:         "Deleted Items marker cannot be cleared when nothing moved",
			report:       func(t *testing.T) appmail.EmptyFolderReport { return itemsReport(t, 0, 3, 0, 0) },
			fail:         func(f *mailFixture) { f.cache.FailFolder("ClearFolderWriteSyncRequirement", f.deleted, cacheErr) },
			wantDestSync: true, wantDest: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.seedFolder(f.custom, 2)
			f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) { return tc.report(t), nil }
			tc.fail(f)

			outcome, err := f.workflow.EmptyFolder(context.Background(), f.custom)
			if err != nil {
				t.Fatalf("a confirmed empty returned %v; the server result is not an error", err)
			}
			if !errors.Is(outcome.CacheErr, cacheErr) || outcome.CacheCleared != tc.wantCleared {
				t.Fatalf("outcome = %+v, want the cache failure and cleared = %t", outcome, tc.wantCleared)
			}
			if outcome.SyncRequired != tc.wantSync || outcome.DestinationSyncRequired != tc.wantDestSync {
				t.Fatalf("outcome = %+v, want sync %t, destination sync %t", outcome, tc.wantSync, tc.wantDestSync)
			}
			if f.cache.WriteMarker(f.custom) != tc.wantSource || f.cache.WriteMarker(f.deleted) != tc.wantDest {
				t.Fatalf("markers = %t/%t, want %t/%t", f.cache.WriteMarker(f.custom), f.cache.WriteMarker(f.deleted),
					tc.wantSource, tc.wantDest)
			}
		})
	}
}

// The Deleted Items marker lasts until a complete delta round of Deleted Items,
// which lists the moved messages and clears it.
func TestEmptyFolderDeletedItemsMarkerClearsOnTheNextSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.seedFolder(f.custom, 2)
	if _, err := f.workflow.EmptyFolder(context.Background(), f.custom); err != nil {
		t.Fatalf("EmptyFolder() error = %v", err)
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("Deleted Items is not blocked after a full empty")
	}
	if _, err := f.workflow.MoveMessage(context.Background(), f.inbox, f.message, f.deleted); !errors.Is(err, appmail.ErrFolderSyncRequired) {
		t.Fatalf("a write into Deleted Items before sync error = %v, want ErrFolderSyncRequired", err)
	}
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.deleted: {deltaPage("deleted-done", true, 100)},
	}
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart.Add(time.Hour), nil); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	if f.cache.WriteMarker(f.deleted) {
		t.Fatal("a complete delta round did not clear the Deleted Items marker")
	}
}

func TestEmptyFolderHoldsBothFolderReservationsForTheWholeDispatch(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	ids := f.seedFolder(f.custom, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	f.provider.EmptyToDeletedFn = func() (appmail.EmptyFolderReport, error) {
		close(entered)
		<-release
		return appmail.FolderEmptiedReport(), nil
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.EmptyFolder(ctx, f.custom)
		done <- err
	}()
	<-entered

	for name, run := range map[string]func() error{
		"second empty of the source": func() error { _, err := f.workflow.EmptyFolder(ctx, f.custom); return err },
		"empty of the source's child": func() error {
			_, err := f.workflow.EmptyFolder(ctx, f.child)
			return err
		},
		"empty of another folder into Deleted Items": func() error {
			_, err := f.workflow.EmptyFolder(ctx, f.inbox)
			return err
		},
		"move out of the source":  func() error { _, err := f.workflow.MoveMessage(ctx, f.custom, ids[0], f.archive); return err },
		"move into Deleted Items": func() error { _, err := f.workflow.MoveMessage(ctx, f.inbox, f.message, f.deleted); return err },
		"empty Deleted Items":     func() error { _, err := f.workflow.EmptyDeletedItems(ctx, f.deleted); return err },
		"account sync":            func() error { _, err := f.workflow.SynchronizeAccount(ctx, syncStart, nil); return err },
		"mark Deleted Items read": func() error { _, err := f.workflow.MarkFolderRead(ctx, f.deleted); return err },
		"delete the source folder": func() error {
			_, err := f.workflow.DeleteFolder(ctx, appmail.FolderDeleteRequest{Folder: f.custom})
			return err
		},
	} {
		if err := run(); !errors.Is(err, appshared.ErrOperationInProgress) {
			t.Errorf("%s during dispatch: error = %v, want ErrOperationInProgress", name, err)
		}
	}
	if got := f.emptyToDeletedWrites(); got != 1 {
		t.Errorf("provider requests during dispatch = %d, want 1", got)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("EmptyFolder() error = %v", err)
	}
}

func TestEmptyFolderReservesTheSourceAndDeletedItemsIndependently(t *testing.T) {
	t.Parallel()
	for name, held := range map[string]func(f *mailFixture) domainmail.FolderReference{
		"source":        func(f *mailFixture) domainmail.FolderReference { return f.custom },
		"deleted items": func(f *mailFixture) domainmail.FolderReference { return f.deleted },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			reservation, err := f.reservations.ReserveFolders(held(f))
			if err != nil {
				t.Fatalf("ReserveFolders() error = %v", err)
			}
			defer reservation.Release()
			if _, err := f.workflow.EmptyFolder(context.Background(), f.custom); !errors.Is(err, appshared.ErrOperationInProgress) {
				t.Fatalf("EmptyFolder() error = %v, want ErrOperationInProgress", err)
			}
			if f.emptyToDeletedWrites() != 0 || f.cache.WriteMarker(f.custom) || f.cache.WriteMarker(f.deleted) {
				t.Fatal("a conflicting reservation still staged or dispatched the empty")
			}
		})
	}
}
