package mail_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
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

// baseEntries lists the fixture folders as ordinary hierarchy entries.
func (f *mailFixture) baseEntries() []appmail.FolderHierarchyEntry {
	var entries []appmail.FolderHierarchyEntry
	for _, folder := range f.provider.Folders {
		entries = append(entries, appmail.NewFolderHierarchyEntry(
			folder.Reference(), folder.Parent(), false, appmail.FolderEntryOrdinaryMail,
		))
	}
	return entries
}

// setHierarchy serves the fixture entries plus extra from FreshFolderHierarchy.
// An extra entry whose reference is already listed replaces it.
func (f *mailFixture) setHierarchy(t *testing.T, extra ...appmail.FolderHierarchyEntry) {
	t.Helper()
	f.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
		return f.snapshotWith(t, extra...), nil
	}
}

func (f *mailFixture) snapshotWith(t *testing.T, extra ...appmail.FolderHierarchyEntry) appmail.FolderHierarchySnapshot {
	t.Helper()
	var entries []appmail.FolderHierarchyEntry
	for _, entry := range f.baseEntries() {
		replaced := false
		for _, override := range extra {
			replaced = replaced || override.Reference() == entry.Reference()
		}
		if !replaced {
			entries = append(entries, entry)
		}
	}
	entries = append(entries, extra...)
	snapshot, err := appmail.NewFolderHierarchySnapshot(f.account, f.root, entries)
	if err != nil {
		t.Fatalf("NewFolderHierarchySnapshot() error = %v", err)
	}
	return snapshot
}

func hierarchyEntry(
	reference domainmail.FolderReference,
	parent domainmail.FolderReference,
	hidden bool,
	kind appmail.FolderHierarchyEntryKind,
) appmail.FolderHierarchyEntry {
	return appmail.NewFolderHierarchyEntry(reference, domainshared.Some(parent), hidden, kind)
}

func rootEntry(
	reference domainmail.FolderReference,
	hidden bool,
	kind appmail.FolderHierarchyEntryKind,
) appmail.FolderHierarchyEntry {
	return appmail.NewFolderHierarchyEntry(reference, domainshared.None[domainmail.FolderReference](), hidden, kind)
}

func TestDeleteFolderMovesTheSubtreeValidatesTwiceAndSyncs(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	outcome, err := f.workflow.DeleteFolder(context.Background(), appmail.FolderDeleteRequest{Folder: f.custom})
	if err != nil || outcome.Kind() != appmail.FolderConfirmedAndSynced {
		t.Fatalf("DeleteFolder() = %v, %v", outcome.Kind(), err)
	}
	if reference, ok := outcome.Reference(); !ok || reference != f.custom {
		t.Fatal("confirmed outcome does not name the deleted folder")
	}
	if got := f.provider.Count("DeleteFolder"); got != 1 {
		t.Fatalf("DeleteFolder dispatched %d times, want 1", got)
	}
	if got := f.provider.Count("FreshFolderHierarchy"); got != 2 {
		t.Fatalf("FreshFolderHierarchy called %d times, want 2", got)
	}
	if !f.recovery.MailSyncReady() || f.provider.Count("ListFolders") != 2 {
		t.Fatal("confirmed delete was not followed by an account sync")
	}
}

func TestDeleteFolderRefusesBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	trash := applicationtest.FolderRef(applicationtest.AccountID("mail"), "trash")
	deepTrash := applicationtest.FolderRef(applicationtest.AccountID("mail"), "deep-trash")
	searchChild := applicationtest.FolderRef(applicationtest.AccountID("mail"), "search-child")
	oddChild := applicationtest.FolderRef(applicationtest.AccountID("mail"), "odd-child")
	hiddenFolder := applicationtest.FolderRef(applicationtest.AccountID("mail"), "hidden")
	tests := []struct {
		name   string
		setup  func(*testing.T, *mailFixture)
		folder func(*mailFixture) domainmail.FolderReference
		want   error
	}{
		{"well-known inbox", nil, func(f *mailFixture) domainmail.FolderReference { return f.inbox }, appmail.ErrWellKnownFolder},
		{"well-known deleted items", nil, func(f *mailFixture) domainmail.FolderReference { return f.deleted }, appmail.ErrWellKnownFolder},
		{"unresolved kinds", func(_ *testing.T, f *mailFixture) { f.provider.Kinds = nil },
			func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderKindsUnresolved},
		{"kinds with an unresolved role", func(_ *testing.T, f *mailFixture) {
			f.provider.Kinds = func() (domainmail.FolderKindResolution, error) { return domainmail.FolderKindResolution{}, nil }
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrFolderKindsUnresolved},
		{"missing folder", nil, func(*mailFixture) domainmail.FolderReference {
			return applicationtest.FolderRef(applicationtest.AccountID("mail"), "missing")
		}, appmail.ErrFolderNotFound},
		{"hidden folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(hiddenFolder, true, appmail.FolderEntryOrdinaryMail))
		}, func(*mailFixture) domainmail.FolderReference { return hiddenFolder }, appmail.ErrFolderNotFound},
		{"search folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(searchChild, false, appmail.FolderEntrySearch))
		}, func(*mailFixture) domainmail.FolderReference { return searchChild }, appmail.ErrUnsupportedFolderType},
		{"unsupported folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, rootEntry(oddChild, false, appmail.FolderEntryUnsupported))
		}, func(*mailFixture) domainmail.FolderReference { return oddChild }, appmail.ErrUnsupportedFolderType},
		{"subtree holds a search folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, hierarchyEntry(searchChild, f.child, false, appmail.FolderEntrySearch))
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrUnsupportedFolderType},
		{"subtree holds an unsupported folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, hierarchyEntry(oddChild, f.custom, false, appmail.FolderEntryUnsupported))
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrUnsupportedFolderType},
		{"subtree holds a well-known folder", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, hierarchyEntry(f.archive, f.child, false, appmail.FolderEntryOrdinaryMail))
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrWellKnownFolder},
		{"folder inside deleted items", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t, hierarchyEntry(trash, f.deleted, false, appmail.FolderEntryOrdinaryMail))
		}, func(*mailFixture) domainmail.FolderReference { return trash }, appmail.ErrDeleteFolderInDeletedItems},
		{"folder nested deeper inside deleted items", func(t *testing.T, f *mailFixture) {
			f.setHierarchy(t,
				hierarchyEntry(trash, f.deleted, false, appmail.FolderEntryOrdinaryMail),
				hierarchyEntry(deepTrash, trash, false, appmail.FolderEntryOrdinaryMail),
			)
		}, func(*mailFixture) domainmail.FolderReference { return deepTrash }, appmail.ErrDeleteFolderInDeletedItems},
		{"another account", nil, func(*mailFixture) domainmail.FolderReference {
			return applicationtest.FolderRef(applicationtest.AccountID("other"), "custom")
		}, appshared.ErrAccountMismatch},
		{"capability missing", func(_ *testing.T, f *mailFixture) {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionRenameFolder)
		}, func(f *mailFixture) domainmail.FolderReference { return f.custom }, appshared.ErrUnsupportedOperation},
		{"before sync", func(_ *testing.T, f *mailFixture) { f.recovery.MarkMailSyncRequired() },
			func(f *mailFixture) domainmail.FolderReference { return f.custom }, appmail.ErrAccountSyncRequired},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if test.setup != nil {
				test.setup(t, f)
			}
			_, err := f.workflow.DeleteFolder(ctx, appmail.FolderDeleteRequest{Folder: test.folder(f)})
			if !errors.Is(err, test.want) {
				t.Fatalf("DeleteFolder() error = %v, want %v", err, test.want)
			}
			if f.writes() != 0 {
				t.Fatal("refused delete reached the provider")
			}
		})
	}
}

func TestDeleteFolderRechecksTheSubtreeUnderReservation(t *testing.T) {
	t.Parallel()
	searchChild := applicationtest.FolderRef(applicationtest.AccountID("mail"), "search-child")
	tests := []struct {
		name  string
		drift func(*mailFixture) appmail.FolderHierarchyEntry
		want  error
	}{
		{"a search folder appears", func(f *mailFixture) appmail.FolderHierarchyEntry {
			return hierarchyEntry(searchChild, f.child, false, appmail.FolderEntrySearch)
		}, appmail.ErrUnsupportedFolderType},
		{"the folder moves into deleted items", func(f *mailFixture) appmail.FolderHierarchyEntry {
			return hierarchyEntry(f.custom, f.deleted, false, appmail.FolderEntryOrdinaryMail)
		}, appmail.ErrDeleteFolderInDeletedItems},
		{"the folder becomes hidden", func(f *mailFixture) appmail.FolderHierarchyEntry {
			return rootEntry(f.custom, true, appmail.FolderEntryOrdinaryMail)
		}, appmail.ErrFolderNotFound},
		{"the folder disappears", nil, appmail.ErrFolderNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			calls := 0
			f.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
				calls++
				switch {
				case calls == 1:
					return f.snapshotWith(t), nil
				case test.drift == nil:
					return f.hierarchy(t, f.custom, f.child), nil
				default:
					return f.snapshotWith(t, test.drift(f)), nil
				}
			}
			_, err := f.workflow.DeleteFolder(context.Background(), appmail.FolderDeleteRequest{Folder: f.custom})
			if !errors.Is(err, test.want) || f.writes() != 0 {
				t.Fatalf("DeleteFolder() error = %v after %d writes, want %v before any write", err, f.writes(), test.want)
			}
			if got := f.provider.Count("FreshFolderHierarchy"); got != 2 {
				t.Fatalf("FreshFolderHierarchy called %d times, want 2 (before and under the reservation)", got)
			}
			if !f.recovery.MailSyncReady() {
				t.Fatal("a refused delete blocked mail writes")
			}
		})
	}
}

func TestDeleteFolderOutcomes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	request := func(f *mailFixture) appmail.FolderDeleteRequest { return appmail.FolderDeleteRequest{Folder: f.custom} }
	t.Run("definite failure keeps writes unblocked", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.DeleteFolderFn = func() error { return appshared.ErrAccessDenied }
		_, err := f.workflow.DeleteFolder(ctx, request(f))
		if !errors.Is(err, appshared.ErrAccessDenied) || errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
			t.Fatalf("DeleteFolder() error = %v", err)
		}
		if !f.recovery.MailSyncReady() || f.provider.Count("DeleteFolder") != 1 {
			t.Fatal("a definite failure blocked writes or was retried")
		}
	})
	t.Run("uncertain failure blocks writes until sync and is never retried", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.DeleteFolderFn = func() error { return appmail.ErrFolderWriteOutcomeUnknown }
		outcome, err := f.workflow.DeleteFolder(ctx, request(f))
		if err != nil || outcome.Kind() != appmail.FolderOutcomeUnknownNeedsSync {
			t.Fatalf("DeleteFolder() = %v, %v", outcome.Kind(), err)
		}
		if _, ok := outcome.Reference(); ok {
			t.Fatal("an unknown outcome claims a confirmed reference")
		}
		if f.recovery.MailSyncReady() || f.provider.Count("DeleteFolder") != 1 {
			t.Fatal("an uncertain delete left writes allowed or was retried")
		}
		if _, err := f.workflow.DeleteFolder(ctx, request(f)); !errors.Is(err, appmail.ErrAccountSyncRequired) {
			t.Fatalf("second delete error = %v, want ErrAccountSyncRequired", err)
		}
	})
	t.Run("cancelled context is uncertain", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.DeleteFolderFn = func() error { return context.Canceled }
		outcome, err := f.workflow.DeleteFolder(ctx, request(f))
		if err != nil || outcome.Kind() != appmail.FolderOutcomeUnknownNeedsSync || f.recovery.MailSyncReady() {
			t.Fatalf("DeleteFolder() = %v, %v, ready %t", outcome.Kind(), err, f.recovery.MailSyncReady())
		}
	})
	t.Run("confirmed and synced", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		outcome, err := f.workflow.DeleteFolder(ctx, request(f))
		if err != nil || outcome.Kind() != appmail.FolderConfirmedAndSynced || !f.recovery.MailSyncReady() {
			t.Fatalf("DeleteFolder() = %v, %v", outcome.Kind(), err)
		}
	})
	t.Run("confirmed but the sync fails", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
			f.inbox: {{Err: appshared.ErrServiceUnavailable}},
		}
		outcome, err := f.workflow.DeleteFolder(ctx, request(f))
		if err != nil || outcome.Kind() != appmail.FolderConfirmedNeedsSync {
			t.Fatalf("DeleteFolder() = %v, %v", outcome.Kind(), err)
		}
		if f.recovery.MailSyncReady() {
			t.Fatal("an unsynced delete left writes allowed")
		}
	})
}

func TestDeleteFolderHoldsTheAccountReservation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.provider.DeleteFolderFn = func() error {
		close(entered)
		<-release
		return nil
	}
	ctx := context.Background()
	done := make(chan error, 1)
	go func() {
		_, err := f.workflow.DeleteFolder(ctx, appmail.FolderDeleteRequest{Folder: f.custom})
		done <- err
	}()
	<-entered
	if _, err := f.workflow.DeleteFolder(ctx, appmail.FolderDeleteRequest{Folder: f.custom}); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("second delete error = %v, want ErrOperationInProgress", err)
	}
	if _, err := f.workflow.MoveMessage(ctx, f.inbox, f.message, f.archive); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Errorf("message move error = %v, want ErrOperationInProgress", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("DeleteFolder() error = %v", err)
	}
	if got := f.provider.Count("DeleteFolder"); got != 1 {
		t.Fatalf("DeleteFolder dispatched %d times, want 1", got)
	}
}

func TestFolderRequestsAreRedacted(t *testing.T) {
	t.Parallel()
	request := appmail.FolderDeleteRequest{Folder: applicationtest.FolderRef(applicationtest.AccountID("mail"), "secret-folder-id")}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if got := fmt.Sprintf(format, request); strings.Contains(got, "secret-folder-id") {
			t.Errorf("Sprintf(%q) leaked the folder: %s", format, got)
		}
	}
}

// ListFolderMoveDestinations reads the cache once for display labels and never
// changes it (#500, reviewer note on PR #613).
func TestListFolderMoveDestinationsReadsTheCacheOnceAndNeverMutatesIt(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	before := len(f.cache.Calls())

	destinations, err := f.workflow.ListFolderMoveDestinations(context.Background(), f.custom)
	if err != nil || len(destinations) == 0 {
		t.Fatalf("ListFolderMoveDestinations() = %d folders, %v", len(destinations), err)
	}
	got := f.cache.Calls()[before:]
	if len(got) != 1 || got[0] != "ListFolders" {
		t.Fatalf("cache calls = %v, want exactly one ListFolders and no mutation", got)
	}
	if f.writes() != 0 {
		t.Fatal("listing destinations wrote to the provider")
	}
}
