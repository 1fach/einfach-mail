package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func folderName(t *testing.T) domainmail.FolderDisplayName {
	t.Helper()
	return applicationtest.Must(domainmail.NewFolderDisplayName("Synthetic projects"))
}

func TestCreateFolderValidatesTwiceAndSyncs(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	outcome, err := f.workflow.CreateFolder(context.Background(), appmail.FolderCreateRequest{
		Parent:      domainshared.Some(f.custom),
		DisplayName: folderName(t),
	})
	if err != nil || outcome.Kind() != appmail.FolderConfirmedAndSynced {
		t.Fatalf("CreateFolder() = %v, %v", outcome.Kind(), err)
	}
	if reference, ok := outcome.Reference(); !ok || reference.AccountID() != f.account {
		t.Fatal("confirmed outcome has no folder reference")
	}
	if got := f.provider.Count("FreshFolderHierarchy"); got != 2 {
		t.Fatalf("FreshFolderHierarchy called %d times, want 2", got)
	}
	if !f.recovery.MailSyncReady() || f.provider.Count("ListFolders") != 2 {
		t.Fatal("confirmed folder change was not followed by an account sync")
	}
}

func TestFolderWritesRefuseInvalidTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tests := []struct {
		name  string
		setup func(*mailFixture)
		run   func(*mailFixture) error
		want  error
	}{
		{"rename well-known", nil, func(f *mailFixture) error {
			_, err := f.workflow.RenameFolder(ctx, appmail.FolderRenameRequest{Folder: f.inbox, DisplayName: folderName(t)})
			return err
		}, appmail.ErrWellKnownFolder},
		{"rename with unresolved kinds", func(f *mailFixture) { f.provider.Kinds = nil }, func(f *mailFixture) error {
			_, err := f.workflow.RenameFolder(ctx, appmail.FolderRenameRequest{Folder: f.custom, DisplayName: folderName(t)})
			return err
		}, appmail.ErrFolderKindsUnresolved},
		{"move into own descendant", nil, func(f *mailFixture) error {
			_, err := f.workflow.MoveFolder(ctx, appmail.FolderMoveRequest{Folder: f.custom, Destination: f.child})
			return err
		}, appmail.ErrInvalidFolderDestination},
		{"move onto itself", nil, func(f *mailFixture) error {
			_, err := f.workflow.MoveFolder(ctx, appmail.FolderMoveRequest{Folder: f.custom, Destination: f.custom})
			return err
		}, appmail.ErrInvalidFolderDestination},
		{"move well-known", nil, func(f *mailFixture) error {
			_, err := f.workflow.MoveFolder(ctx, appmail.FolderMoveRequest{Folder: f.archive, Destination: f.custom})
			return err
		}, appmail.ErrWellKnownFolder},
		{"missing folder", nil, func(f *mailFixture) error {
			missing := applicationtest.FolderRef(f.account, "missing")
			_, err := f.workflow.RenameFolder(ctx, appmail.FolderRenameRequest{Folder: missing, DisplayName: folderName(t)})
			return err
		}, appmail.ErrFolderNotFound},
		{"missing parent", nil, func(f *mailFixture) error {
			missing := applicationtest.FolderRef(f.account, "missing")
			_, err := f.workflow.CreateFolder(ctx, appmail.FolderCreateRequest{Parent: domainshared.Some(missing), DisplayName: folderName(t)})
			return err
		}, appmail.ErrFolderNotFound},
		{"before sync", func(f *mailFixture) { f.recovery.MarkMailSyncRequired() }, func(f *mailFixture) error {
			_, err := f.workflow.CreateFolder(ctx, appmail.FolderCreateRequest{DisplayName: folderName(t)})
			return err
		}, appmail.ErrAccountSyncRequired},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if test.setup != nil {
				test.setup(f)
			}
			if err := test.run(f); !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
			if f.writes() != 0 {
				t.Fatal("refused folder change reached the provider")
			}
		})
	}
}

func TestFolderWriteRechecksHierarchyUnderReservation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	calls := 0
	f.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
		calls++
		if calls == 1 {
			return f.hierarchy(t), nil
		}
		return f.hierarchy(t, f.child), nil
	}
	_, err := f.workflow.RenameFolder(context.Background(), appmail.FolderRenameRequest{Folder: f.child, DisplayName: folderName(t)})
	if !errors.Is(err, appmail.ErrFolderNotFound) || f.writes() != 0 {
		t.Fatalf("RenameFolder() error = %v after %d writes, want ErrFolderNotFound", err, f.writes())
	}
}

func TestFolderWriteOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("unknown blocks writes", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.FolderWriteFn = func(domainshared.AccountID) (domainmail.FolderReference, error) {
			return domainmail.FolderReference{}, appmail.ErrFolderWriteOutcomeUnknown
		}
		outcome, err := f.workflow.MoveFolder(context.Background(), appmail.FolderMoveRequest{Folder: f.child, Destination: f.archive})
		if err != nil || outcome.Kind() != appmail.FolderOutcomeUnknownNeedsSync {
			t.Fatalf("MoveFolder() = %v, %v", outcome.Kind(), err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("uncertain folder change left writes allowed")
		}
	})
	t.Run("rejection keeps writes allowed", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.FolderWriteFn = func(domainshared.AccountID) (domainmail.FolderReference, error) {
			return domainmail.FolderReference{}, appshared.ErrAccessDenied
		}
		if _, err := f.workflow.CreateFolder(context.Background(), appmail.FolderCreateRequest{DisplayName: folderName(t)}); !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("CreateFolder() error = %v", err)
		}
		if !f.recovery.MailSyncReady() {
			t.Fatal("rejected folder change blocked writes")
		}
	})
	t.Run("foreign confirmation is uncertain", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.FolderWriteFn = func(domainshared.AccountID) (domainmail.FolderReference, error) {
			return applicationtest.FolderRef(applicationtest.AccountID("other"), "x"), nil
		}
		outcome, err := f.workflow.CreateFolder(context.Background(), appmail.FolderCreateRequest{DisplayName: folderName(t)})
		if err != nil || outcome.Kind() != appmail.FolderOutcomeUnknownNeedsSync {
			t.Fatalf("CreateFolder() = %v, %v", outcome.Kind(), err)
		}
	})
	t.Run("follow-up sync failure needs sync", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
			f.inbox: {{Err: appshared.ErrServiceUnavailable}},
		}
		outcome, err := f.workflow.RenameFolder(context.Background(), appmail.FolderRenameRequest{Folder: f.custom, DisplayName: folderName(t)})
		if err != nil || outcome.Kind() != appmail.FolderConfirmedNeedsSync {
			t.Fatalf("RenameFolder() = %v, %v", outcome.Kind(), err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("unsynced folder change left writes allowed")
		}
	})
}

func TestListFolderMoveDestinationsExcludesSubtree(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	destinations, err := f.workflow.ListFolderMoveDestinations(context.Background(), f.custom)
	if err != nil {
		t.Fatalf("ListFolderMoveDestinations() error = %v", err)
	}
	if len(destinations) != 4 {
		t.Fatalf("got %d destinations, want 4", len(destinations))
	}
	for _, folder := range destinations {
		if folder.Reference() == f.custom || folder.Reference() == f.child {
			t.Fatal("destinations include the source subtree")
		}
	}
	if _, err := f.workflow.ListFolderMoveDestinations(context.Background(), f.inbox); !errors.Is(err, appmail.ErrWellKnownFolder) {
		t.Fatalf("ListFolderMoveDestinations(inbox) error = %v", err)
	}
}

func TestFolderHierarchySnapshotValidation(t *testing.T) {
	t.Parallel()
	account := applicationtest.AccountID("h")
	root := applicationtest.FolderRef(account, "root")
	a := applicationtest.FolderRef(account, "a")
	b := applicationtest.FolderRef(account, "b")
	entry := func(reference domainmail.FolderReference, parent ...domainmail.FolderReference) appmail.FolderHierarchyEntry {
		option := domainshared.None[domainmail.FolderReference]()
		if len(parent) == 1 {
			option = domainshared.Some(parent[0])
		}
		return appmail.NewFolderHierarchyEntry(reference, option, false, appmail.FolderEntryOrdinaryMail)
	}
	tests := []struct {
		name    string
		root    domainmail.FolderReference
		entries []appmail.FolderHierarchyEntry
		want    error
	}{
		{"valid", root, []appmail.FolderHierarchyEntry{entry(a), entry(b, a)}, nil},
		{"root as parent", root, []appmail.FolderHierarchyEntry{entry(a, root)}, appmail.ErrHierarchyMissingParent},
		{"duplicate", root, []appmail.FolderHierarchyEntry{entry(a), entry(a)}, appmail.ErrHierarchyDuplicateFolderID},
		{"root listed", root, []appmail.FolderHierarchyEntry{entry(root)}, appmail.ErrHierarchyDuplicateFolderID},
		{"foreign entry", root, []appmail.FolderHierarchyEntry{entry(applicationtest.FolderRef(applicationtest.AccountID("x"), "a"))}, appmail.ErrHierarchyAccountMismatch},
		{"foreign root", applicationtest.FolderRef(applicationtest.AccountID("x"), "root"), nil, appmail.ErrHierarchyAccountMismatch},
		{"missing parent", root, []appmail.FolderHierarchyEntry{entry(a, b)}, appmail.ErrHierarchyMissingParent},
		{"self parent", root, []appmail.FolderHierarchyEntry{entry(a, a)}, appmail.ErrHierarchySelfParent},
		{"cycle", root, []appmail.FolderHierarchyEntry{entry(a, b), entry(b, a)}, appmail.ErrHierarchyCycle},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := appmail.NewFolderHierarchySnapshot(account, test.root, test.entries)
			if !errors.Is(err, test.want) || (test.want == nil) != (err == nil) {
				t.Fatalf("NewFolderHierarchySnapshot() error = %v, want %v", err, test.want)
			}
		})
	}
}
