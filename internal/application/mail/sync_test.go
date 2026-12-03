package mail_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestSynchronizeAccountCommitsPagesWithNinetyDayCutoff(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	first, second := applicationtest.MessageID("first"), applicationtest.MessageID("second")
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {
			deltaPage("next-1", false, 100, applicationtest.UpsertChange(first)),
			deltaPage("done", true, 100, applicationtest.UpsertChange(second)),
		},
	}

	report, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)
	if err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	if report.FolderCount != len(f.provider.Folders) || report.PageCount != len(f.provider.Folders)+1 {
		t.Fatalf("report = %+v", report)
	}
	if cutoff, _ := f.cache.Cutoff(); !cutoff.Equal(syncStart.AddDate(0, 0, -90)) {
		t.Fatalf("stored cutoff = %v, want 90 days before %v", cutoff, syncStart)
	}
	f.cached(t, f.inbox, first)
	f.cached(t, f.inbox, second)
	state, found, err := f.workflow.CachedSyncState(context.Background(), f.inbox)
	if err != nil || !found || !state.IsSynchronized() {
		t.Fatalf("CachedSyncState() = synchronized %t, found %t, err %v", state.IsSynchronized(), found, err)
	}
	folders, err := f.workflow.ListCachedFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		if folder.Reference() == f.archive {
			if kind, ok := folder.Kind().Get(); !ok || kind != domainmail.FolderKindArchive {
				t.Fatal("archive kind not stored")
			}
		}
	}
	if !f.recovery.MailSyncReady() {
		t.Fatal("successful sync left mail writes blocked")
	}
}

func TestSynchronizeAccountIgnoresFolderKindFailure(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Kinds = func() (domainmail.FolderKindResolution, error) {
		return domainmail.FolderKindResolution{}, appshared.ErrServiceUnavailable
	}
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v; a kind lookup failure must not fail sync", err)
	}
	if f.cache.Count("StoreFolderKinds") != 0 {
		t.Fatal("kinds stored after provider failure")
	}
}

func TestSynchronizeAccountRebuildsAfterExpiredCursor(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaReset("reset-1"), deltaPage("done", true, 10, applicationtest.UpsertChange(f.message))},
	}
	var progress []appmail.SyncProgress
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, func(p appmail.SyncProgress) {
		progress = append(progress, p)
	}); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	if len(progress) != 1 || progress[0] != appmail.SyncRebuilding {
		t.Fatalf("progress = %v, want [SyncRebuilding]", progress)
	}
	if f.cache.Count("BeginMessageFullResync") != 1 {
		t.Fatal("replacement scan not started")
	}
	f.cached(t, f.inbox, f.message)
}

func TestSynchronizeAccountFailuresKeepWritesBlocked(t *testing.T) {
	t.Parallel()
	tooManyPages := make([]applicationtest.DeltaStep, appshared.MaxDeltaPagesPerAttempt)
	for index := range tooManyPages {
		tooManyPages[index] = deltaPage(fmt.Sprintf("next-%d", index), false, 1)
	}
	tests := []struct {
		name  string
		steps []applicationtest.DeltaStep
		want  error
	}{
		{"repeated reset", []applicationtest.DeltaStep{deltaReset("r1"), deltaReset("r2")}, appshared.ErrRepeatedDeltaReset},
		{"repeated cursor", []applicationtest.DeltaStep{deltaPage("same", false, 1), deltaPage("same", false, 1)}, appshared.ErrRepeatedCursor},
		{"response bytes", []applicationtest.DeltaStep{deltaPage("done", true, appshared.MaxSyncResponseBytes+1)}, appshared.ErrResponseLimitExceeded},
		{"page limit", tooManyPages, appshared.ErrPageLimitExceeded},
		{"provider error", []applicationtest.DeltaStep{{Err: appshared.ErrServiceUnavailable}}, appshared.ErrServiceUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{f.archive: test.steps}
			if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, test.want) {
				t.Fatalf("SynchronizeAccount() error = %v, want %v", err, test.want)
			}
			if f.recovery.MailSyncReady() {
				t.Fatal("failed sync allowed mail writes")
			}
			_, err := f.workflow.SetMessageReadState(context.Background(), f.inbox, f.message, domainmail.ReadStateRead)
			if !errors.Is(err, appmail.ErrAccountSyncRequired) {
				t.Fatalf("write after failed sync error = %v, want ErrAccountSyncRequired", err)
			}
		})
	}
}

func TestSynchronizeAccountOversizedPageCommitsNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaPage("done", true, appshared.MaxSyncResponseBytes+1, applicationtest.UpsertChange(f.message))},
	}
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, appshared.ErrResponseLimitExceeded) {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
	if _, _, found := f.cache.Entry(f.inbox, f.message); found {
		t.Fatal("oversized page was committed")
	}
}

func TestSynchronizeAccountWhileFolderReservedIsInProgress(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	held, err := f.reservations.ReserveFolders(f.inbox)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("SynchronizeAccount() error = %v, want ErrOperationInProgress", err)
	}
	if len(f.provider.Calls()) != 0 {
		t.Fatal("provider called without a reservation")
	}
}

func TestSynchronizeAccountRejectsForeignFolders(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	foreign := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
	f.provider.Folders = append(f.provider.Folders, applicationtest.Folder(foreign, domainshared.None[domainmail.FolderKind]()))
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("SynchronizeAccount() error = %v, want ErrAccountMismatch", err)
	}
	if f.cache.Count("ReplaceFolders") != 0 {
		t.Fatal("foreign folders were cached")
	}
}
