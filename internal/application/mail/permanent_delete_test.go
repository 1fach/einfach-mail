package mail_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// inDeletedItems caches one message in Deleted Items and returns its id.
func (f *mailFixture) inDeletedItems() domainshared.MessageID {
	id := applicationtest.MessageID("trashed")
	f.cache.SeedMessage(
		applicationtest.Message(f.deleted, id, domainmail.ReadStateRead),
		domainshared.None[domainmail.MessageBody](),
	)
	return id
}

func (f *mailFixture) permanentDeleteWrites() int {
	count := 0
	for _, call := range f.provider.Calls() {
		if call == "PermanentDeleteMessage" {
			count++
		}
	}
	return count
}

func TestPermanentDeleteCommitsTheMarkerBeforeDispatchThenRemovesTheRowAfterConfirmation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	var markerAtDispatch, rowAtDispatch bool
	f.provider.OnWrite = func(method string) {
		if method != "PermanentDeleteMessage" {
			return
		}
		markerAtDispatch = f.cache.WriteMarker(f.deleted)
		_, _, rowAtDispatch = f.cache.Entry(f.deleted, id)
	}

	outcome, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id)
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("PermanentlyDeleteMessage() = %+v, %v", outcome, err)
	}
	if !markerAtDispatch {
		t.Fatal("the recovery marker was not committed before the provider request")
	}
	if !rowAtDispatch {
		t.Fatal("the cache row was removed before the server confirmed")
	}
	if _, _, found := f.cache.Entry(f.deleted, id); found {
		t.Fatal("the confirmed message is still cached")
	}
	if f.cache.WriteMarker(f.deleted) {
		t.Fatal("a confirmed delete left the folder marker behind")
	}
	if got := f.permanentDeleteWrites(); got != 1 {
		t.Fatalf("provider requests = %d, want 1", got)
	}
}

func TestPermanentDeleteRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *mailFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(
				domainaccount.MailActionDelete, domainaccount.MailActionMove, domainaccount.MailActionSetReadState,
			)
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, f.inDeletedItems())
			return err
		}},
		"message in the inbox": {appmail.ErrPermanentDeleteScope, func(f *mailFixture) error {
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.inbox, f.message)
			return err
		}},
		"message in an ordinary folder": {appmail.ErrPermanentDeleteScope, func(f *mailFixture) error {
			id := applicationtest.MessageID("custom-one")
			f.cache.SeedMessage(applicationtest.Message(f.custom, id, domainmail.ReadStateRead), domainshared.None[domainmail.MessageBody]())
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.custom, id)
			return err
		}},
		"message not cached (server search hit)": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			f.inDeletedItems()
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, applicationtest.MessageID("search-hit"))
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *mailFixture) error {
			other := applicationtest.FolderRef(applicationtest.AccountID("other"), "deleted")
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, other, applicationtest.MessageID("x"))
			return err
		}},
		"folder already blocked by a marker": {appmail.ErrFolderSyncRequired, func(f *mailFixture) error {
			id := f.inDeletedItems()
			if err := f.cache.RequireFolderWriteSync(ctx, f.deleted); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, id)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := f.permanentDeleteWrites(); got != 0 {
				t.Fatalf("a refused delete reached the provider %d times", got)
			}
			if name != "folder already blocked by a marker" && f.cache.WriteMarker(f.deleted) {
				t.Fatal("a refused delete committed a recovery marker")
			}
		})
	}
}

func TestPermanentDeleteDefiniteFailureClearsTheMarkerAndKeepsTheRow(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	f.provider.PermanentDeleteFn = func() error { return appshared.ErrAccessDenied }

	_, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id)
	if !errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if f.cache.WriteMarker(f.deleted) {
		t.Fatal("a definite failure left the folder blocked")
	}
	f.cached(t, f.deleted, id)
}

func TestPermanentDeleteUncertainOutcomeKeepsMarkerAndRowAndIsNeverReplayed(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	f.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }

	_, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id)
	if !errors.Is(err, appmail.ErrPermanentDeleteOutcomeUnknown) {
		t.Fatalf("error = %v, want unknown outcome", err)
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("an uncertain outcome must keep the durable marker")
	}
	f.cached(t, f.deleted, id)

	// A second request for the same message is refused, not replayed.
	f.provider.PermanentDeleteFn = func() error { return nil }
	if _, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id); !errors.Is(err, appmail.ErrFolderSyncRequired) {
		t.Fatalf("second request error = %v, want ErrFolderSyncRequired", err)
	}
	if got := f.permanentDeleteWrites(); got != 1 {
		t.Fatalf("provider requests = %d, want exactly 1", got)
	}
}

func TestPermanentDeleteTreatsCancellationAfterDispatchAsUncertain(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	f.provider.PermanentDeleteFn = func() error { return context.Canceled }

	_, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id)
	if err == nil {
		t.Fatal("a cancelled request reported success")
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("a cancelled request cleared the marker although the server may have deleted the message")
	}
	f.cached(t, f.deleted, id)
}

func TestPermanentDeleteCacheFailureAfterConfirmationKeepsTheFolderBlocked(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	cacheErr := errors.New("synthetic cache failure")
	f.cache.Fail("RemoveCachedMessage", cacheErr)

	outcome, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id)
	if err != nil {
		t.Fatalf("a confirmed delete returned %v; the server result is not an error", err)
	}
	if !errors.Is(outcome.CacheErr, cacheErr) {
		t.Fatalf("CacheErr = %v, want the cache failure", outcome.CacheErr)
	}
	if !f.cache.WriteMarker(f.deleted) {
		t.Fatal("the folder must stay blocked until a sync reconciles the stale row")
	}
}

// The next complete delta round decides an uncertain delete: a removed message
// means confirmed, a message the round does not remove is still there.
func TestPermanentDeleteReconcilesOnTheNextSync(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		removed   bool
		wantCache bool
	}{
		"server removed it: confirmed":  {removed: true, wantCache: false},
		"server kept it: still visible": {removed: false, wantCache: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.inDeletedItems()
			f.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
			if _, err := f.workflow.PermanentlyDeleteMessage(context.Background(), f.deleted, id); !errors.Is(err, appmail.ErrPermanentDeleteOutcomeUnknown) {
				t.Fatalf("error = %v", err)
			}

			var changes []domainmail.DeltaChange
			if tc.removed {
				changes = append(changes, domainmail.NewRemovedChange(id))
			}
			f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
				f.deleted: {deltaPage("deleted-done", true, 100, changes...)},
			}
			if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart.Add(time.Hour), nil); err != nil {
				t.Fatalf("SynchronizeAccount() error = %v", err)
			}
			if f.cache.WriteMarker(f.deleted) {
				t.Fatal("a complete delta round did not clear the marker")
			}
			if _, _, found := f.cache.Entry(f.deleted, id); found != tc.wantCache {
				t.Fatalf("message cached = %t, want %t", found, tc.wantCache)
			}
		})
	}
}

// The folder reservation is held until the request returns. A concurrent write
// that got past it would hit the marker, so each is checked for the
// reservation's own refusal.
func TestPermanentDeleteHoldsTheFolderReservationForTheWholeDispatch(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.inDeletedItems()
	entered, release := make(chan struct{}), make(chan struct{})
	f.provider.PermanentDeleteFn = func() error {
		close(entered)
		<-release
		return nil
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, id)
		done <- err
	}()
	<-entered

	for name, run := range map[string]func() error{
		"move": func() error {
			_, err := f.workflow.MoveMessage(ctx, f.deleted, id, f.custom)
			return err
		},
		"archive": func() error {
			_, err := f.workflow.MoveMessageToWellKnownFolder(ctx, f.deleted, id, domainmail.FolderKindArchive)
			return err
		},
		"junk": func() error {
			_, err := f.workflow.SetJunkStatus(ctx, f.deleted, id, domainmail.JunkStatusJunk)
			return err
		},
		"move into the folder": func() error {
			_, err := f.workflow.MoveMessage(ctx, f.inbox, f.message, f.deleted)
			return err
		},
		"read state": func() error {
			_, err := f.workflow.SetMessageReadState(ctx, f.deleted, id, domainmail.ReadStateUnread)
			return err
		},
		"second permanent delete": func() error {
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, id)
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
	if got := f.permanentDeleteWrites(); got != 1 {
		t.Errorf("provider requests during dispatch = %d, want 1", got)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("PermanentlyDeleteMessage() error = %v", err)
	}
}
