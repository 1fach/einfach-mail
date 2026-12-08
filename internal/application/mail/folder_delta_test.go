package mail_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *mailFixture) fid(name string) domainshared.FolderID {
	return applicationtest.FolderRef(f.account, name).FolderID()
}

// change is one synthetic folder delta upsert. An empty parent names no parent.
func (f *mailFixture) change(t *testing.T, name, parent string, unread domainshared.Option[domainmail.UnreadCount], hidden bool) domainmail.FolderDeltaChange {
	t.Helper()
	parentID := domainshared.None[domainshared.FolderID]()
	if parent != "" {
		parentID = domainshared.Some(f.fid(parent))
	}
	change, err := domainmail.NewFolderDeltaUpsertChange(f.fid(name), parentID, "Synthetic "+name, unread, hidden)
	if err != nil {
		t.Fatal(err)
	}
	return change
}

func (f *mailFixture) gone(name string) domainmail.FolderDeltaChange {
	return domainmail.NewFolderDeltaRemovedChange(f.fid(name))
}

func count(n uint32) domainshared.Option[domainmail.UnreadCount] {
	return domainshared.Some(domainmail.UnreadCount(n))
}

func unknownCount() domainshared.Option[domainmail.UnreadCount] {
	return domainshared.None[domainmail.UnreadCount]()
}

// initialTree is the fixture's folder tree as an initial folder delta lists it.
func (f *mailFixture) initialTree(t *testing.T) []domainmail.FolderDeltaChange {
	t.Helper()
	return []domainmail.FolderDeltaChange{
		f.change(t, "inbox", "root", count(1), false),
		f.change(t, "archive", "root", count(0), false),
		f.change(t, "deleted", "root", count(0), false),
		f.change(t, "junk", "root", unknownCount(), false),
		f.change(t, "custom", "root", count(2), false),
		f.change(t, "child", "custom", count(0), false),
	}
}

type folderDeltaStep struct {
	round domainmail.FolderDeltaRound
	err   error
}

func initialRound(link string, changes ...domainmail.FolderDeltaChange) folderDeltaStep {
	return folderDeltaStep{round: domainmail.NewFolderDeltaRound(changes, domainmail.NewDeltaLink(link), true)}
}

func continuationRound(link string, changes ...domainmail.FolderDeltaChange) folderDeltaStep {
	return folderDeltaStep{round: domainmail.NewFolderDeltaRound(changes, domainmail.NewDeltaLink(link), false)}
}

// scriptFolderDelta makes the provider answer folder delta calls with steps in
// order and returns the continuations those calls carried.
func (f *mailFixture) scriptFolderDelta(steps ...folderDeltaStep) *[]domainshared.Option[domainmail.FolderDeltaCursor] {
	var seen []domainshared.Option[domainmail.FolderDeltaCursor]
	f.provider.FolderDeltaFn = func(continuation domainshared.Option[domainmail.FolderDeltaCursor]) (domainmail.FolderDeltaRound, error) {
		seen = append(seen, continuation)
		if len(steps) == 0 {
			return domainmail.FolderDeltaRound{}, appshared.ErrServiceUnavailable
		}
		step := steps[0]
		steps = steps[1:]
		return step.round, step.err
	}
	return &seen
}

// scriptUnread makes the provider answer unread reads from counts and returns the folders it was asked about.
func (f *mailFixture) scriptUnread(counts map[string]domainshared.Option[domainmail.UnreadCount]) *[]string {
	var asked []string
	f.provider.FolderUnreadFn = func(folder domainmail.FolderReference) (domainshared.Option[domainmail.UnreadCount], error) {
		asked = append(asked, folder.FolderID().Value())
		for name, value := range counts {
			if f.fid(name) == folder.FolderID() {
				return value, nil
			}
		}
		return unknownCount(), nil
	}
	return &asked
}

func (f *mailFixture) sync(t *testing.T) {
	t.Helper()
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err != nil {
		t.Fatalf("SynchronizeAccount() error = %v", err)
	}
}

func (f *mailFixture) cachedFolders(t *testing.T) map[string]domainmail.Folder {
	t.Helper()
	folders, err := f.cache.ListFolders(context.Background(), f.account)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]domainmail.Folder, len(folders))
	for _, folder := range folders {
		byID[folder.Reference().FolderID().Value()] = folder
	}
	return byID
}

func (f *mailFixture) cursor(t *testing.T) (domainmail.FolderDeltaCursor, bool) {
	t.Helper()
	cursor, found, err := f.cache.LoadFolderDeltaCursor(context.Background(), f.account)
	if err != nil {
		t.Fatal(err)
	}
	return cursor, found
}

func (f *mailFixture) requireFullListing(t *testing.T) {
	t.Helper()
	if f.provider.Count("ListFolders") != 1 || f.cache.Count("ReplaceFolders") != 1 {
		t.Fatalf("ListFolders = %d, ReplaceFolders = %d; want the full listing once", f.provider.Count("ListFolders"), f.cache.Count("ReplaceFolders"))
	}
	if _, found := f.cursor(t); found {
		t.Fatal("a full listing left a folder delta cursor")
	}
	if len(f.cachedFolders(t)) != len(f.provider.Folders) {
		t.Fatalf("cached folders = %d, want the provider's %d", len(f.cachedFolders(t)), len(f.provider.Folders))
	}
}

func TestInitialFolderDeltaStoresTheVisibleTreeAndItsCursorWithoutListing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(initialRound("link-1", f.initialTree(t)...))
	asked := f.scriptUnread(nil)

	f.sync(t)

	if f.provider.Count("ListFolders") != 0 || f.cache.Count("ReplaceFolders") != 0 {
		t.Fatalf("ListFolders = %d, ReplaceFolders = %d; an initial delta needs neither", f.provider.Count("ListFolders"), f.cache.Count("ReplaceFolders"))
	}
	if f.cache.Count("ReplaceFoldersWithCursor") != 1 {
		t.Fatalf("ReplaceFoldersWithCursor calls = %d, want 1", f.cache.Count("ReplaceFoldersWithCursor"))
	}
	cursor, found := f.cursor(t)
	if !found || cursor.DeltaLink().Value() != "link-1" || cursor.MailboxRoot() != f.root.FolderID() {
		t.Fatalf("cursor = %v, found %v; want link-1 and the root", cursor, found)
	}
	folders := f.cachedFolders(t)
	if len(folders) != 6 {
		t.Fatalf("cached folders = %d, want 6", len(folders))
	}
	if parent, ok := folders[f.child.FolderID().Value()].Parent().Get(); !ok || parent != f.custom {
		t.Fatalf("child parent = (%v, %v), want custom", parent, ok)
	}
	if folders[f.inbox.FolderID().Value()].Parent().IsSome() {
		t.Fatal("a top-level folder kept the mailbox root as its parent")
	}
	if len(*asked) != 0 {
		t.Fatalf("unread reads after an initial delta = %v, want none", *asked)
	}
}

func TestInitialFolderDeltaDropsRemovedHiddenAndHiddenDescendantsAndKeepsTheLastChange(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(initialRound("link-1",
		f.change(t, "inbox", "root", count(1), false),
		f.change(t, "custom", "root", count(2), true),
		f.change(t, "child", "custom", count(0), false),
		f.change(t, "archive", "root", count(0), false),
		f.gone("archive"),
		f.change(t, "deleted", "root", count(5), false),
		f.change(t, "deleted", "root", count(7), false),
	))

	f.sync(t)

	folders := f.cachedFolders(t)
	if len(folders) != 2 {
		t.Fatalf("cached folders = %v, want only inbox and deleted", folders)
	}
	if unread, _ := folders[f.deleted.FolderID().Value()].UnreadCount().Get(); unread != 7 {
		t.Fatalf("deleted unread = %d, want the last change's 7", unread)
	}
}

func TestInitialFolderDeltaThatIsNotATreeFallsBackToTheFullListing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		round func(f *mailFixture, t *testing.T) folderDeltaStep
	}{
		{"a continuation round answers a first sync", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return continuationRound("link-1", f.initialTree(t)...)
		}},
		{"no visible folder", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return initialRound("link-1", f.change(t, "inbox", "root", count(1), true), f.gone("archive"))
		}},
		{"two folders name different parents outside the tree", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return initialRound("link-1", f.change(t, "inbox", "root", count(1), false), f.change(t, "archive", "elsewhere", count(1), false))
		}},
		{"a visible folder names no parent", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return initialRound("link-1", f.change(t, "inbox", "root", count(1), false), f.change(t, "archive", "", count(1), false))
		}},
		{"a folder under a removed parent", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return initialRound("link-1", f.change(t, "inbox", "root", count(1), false), f.gone("custom"), f.change(t, "child", "custom", count(0), false))
		}},
		{"folders form a cycle", func(f *mailFixture, t *testing.T) folderDeltaStep {
			return initialRound("link-1", f.change(t, "inbox", "root", count(1), false),
				f.change(t, "custom", "child", count(1), false), f.change(t, "child", "custom", count(1), false))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.scriptFolderDelta(tc.round(f, t))
			f.sync(t)
			f.requireFullListing(t)
		})
	}
}

func TestProviderWithoutFolderDeltaListsEveryFolder(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)

	f.sync(t)

	if f.provider.Count("FolderDelta") != 1 {
		t.Fatalf("FolderDelta calls = %d, want one attempt", f.provider.Count("FolderDelta"))
	}
	f.requireFullListing(t)
}

func TestIncrementalFolderDeltaAddsRenamesMovesAndRemovesFolders(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	seen := f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2",
			f.change(t, "fresh", "inbox", count(4), false),
			f.change(t, "custom", "root", count(2), false),
			f.change(t, "child", "inbox", count(0), false),
			f.gone("archive"),
		),
	)
	f.sync(t)

	f.sync(t)

	if len(*seen) != 2 || (*seen)[0].IsSome() {
		t.Fatalf("continuations = %v, want none then a cursor", *seen)
	}
	if cursor, ok := (*seen)[1].Get(); !ok || cursor.DeltaLink().Value() != "link-1" || cursor.MailboxRoot() != f.root.FolderID() {
		t.Fatalf("second round continued from %v, want the saved link-1 cursor", cursor)
	}
	if f.provider.Count("ListFolders") != 0 {
		t.Fatal("an incremental delta listed every folder")
	}
	folders := f.cachedFolders(t)
	if _, kept := folders[f.archive.FolderID().Value()]; kept || len(folders) != 6 {
		t.Fatalf("cached folders = %d (archive kept %v), want 6 without archive", len(folders), kept)
	}
	if parent, ok := folders[f.child.FolderID().Value()].Parent().Get(); !ok || parent != f.inbox {
		t.Fatalf("child parent = (%v, %v), want inbox", parent, ok)
	}
	if parent, ok := folders[f.fid("fresh").Value()].Parent().Get(); !ok || parent.FolderID() != f.inbox.FolderID() {
		t.Fatalf("fresh parent = (%v, %v), want inbox", parent, ok)
	}
	if kind, ok := folders[f.inbox.FolderID().Value()].Kind().Get(); !ok || kind != domainmail.FolderKindInbox {
		t.Fatal("the inbox lost its kind")
	}
	if cursor, found := f.cursor(t); !found || cursor.DeltaLink().Value() != "link-2" {
		t.Fatalf("cursor = %v, found %v; want link-2", cursor, found)
	}
}

func TestIncrementalFolderDeltaRemovesAFolderThatBecameHidden(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2", f.change(t, "custom", "root", count(2), true)),
	)
	f.sync(t)

	f.sync(t)

	folders := f.cachedFolders(t)
	if _, kept := folders[f.custom.FolderID().Value()]; kept {
		t.Fatal("a hidden folder stayed cached")
	}
	if _, kept := folders[f.child.FolderID().Value()]; kept {
		t.Fatal("a folder below a hidden one stayed cached")
	}
}

func TestExpiredFolderDeltaCursorIsDroppedAndTheTreeRebuiltFromTheFullListing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		folderDeltaStep{err: appshared.ErrDeltaCursorRejected},
	)
	f.sync(t)

	f.sync(t)

	if f.cache.Count("ClearFolderDeltaCursor") != 1 {
		t.Fatalf("ClearFolderDeltaCursor calls = %d, want 1", f.cache.Count("ClearFolderDeltaCursor"))
	}
	f.requireFullListing(t)
}

func TestRejectedCursorWithoutASavedCursorFailsTheSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(folderDeltaStep{err: appshared.ErrDeltaCursorRejected})

	_, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)

	if !errors.Is(err, appshared.ErrDeltaCursorRejected) {
		t.Fatalf("SynchronizeAccount() error = %v, want the rejection reported", err)
	}
	if f.provider.Count("ListFolders") != 0 {
		t.Fatal("a rejection with no saved cursor fell back to the listing")
	}
}

func TestFolderDeltaFailureOtherThanRejectionFailsTheSyncAndKeepsTheCursor(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		folderDeltaStep{err: appshared.ErrServiceUnavailable},
	)
	f.sync(t)

	_, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)

	if !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("SynchronizeAccount() error = %v, want ErrServiceUnavailable", err)
	}
	if _, found := f.cursor(t); !found || f.cache.Count("ClearFolderDeltaCursor") != 0 || f.provider.Count("ListFolders") != 0 {
		t.Fatal("a transient failure dropped the cursor or listed every folder")
	}
	if f.recovery.MailSyncReady() {
		t.Fatal("a failed sync left mail writes enabled")
	}
}

func TestIncrementalFolderDeltaThatBreaksTheTreeFallsBackToTheFullListing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(f *mailFixture, t *testing.T) domainmail.FolderDeltaChange
	}{
		{"an upsert names an uncached parent", func(f *mailFixture, t *testing.T) domainmail.FolderDeltaChange {
			return f.change(t, "fresh", "nowhere", count(1), false)
		}},
		{"an upsert names no parent", func(f *mailFixture, t *testing.T) domainmail.FolderDeltaChange {
			return f.change(t, "fresh", "", count(1), false)
		}},
		{"a folder is moved under its own child", func(f *mailFixture, t *testing.T) domainmail.FolderDeltaChange {
			return f.change(t, "custom", "child", count(1), false)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.scriptFolderDelta(
				initialRound("link-1", f.initialTree(t)...),
				continuationRound("link-2", tc.change(f, t)),
			)
			f.sync(t)

			f.sync(t)

			if f.cache.Count("ClearFolderDeltaCursor") != 1 {
				t.Fatalf("ClearFolderDeltaCursor calls = %d, want 1", f.cache.Count("ClearFolderDeltaCursor"))
			}
			f.requireFullListing(t)
		})
	}
}

func TestIncrementalFolderDeltaAnsweredAsAnInitialRoundFallsBackToTheFullListing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		initialRound("link-2", f.initialTree(t)...),
	)
	f.sync(t)

	f.sync(t)

	f.requireFullListing(t)
}

func TestFolderUnreadIsReadOnlyForChangedRebuiltOrUnknownFoldersTheDeltaDidNotReport(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2", f.change(t, "archive", "root", count(3), false)),
	)
	asked := f.scriptUnread(map[string]domainshared.Option[domainmail.UnreadCount]{
		"inbox": count(9), "deleted": count(4), "junk": count(6),
	})
	f.sync(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		// inbox changed; archive changed but the folder delta already reported its count;
		// deleted was rebuilt by a cursor reset; custom is idle with a known count.
		f.inbox:   {deltaPage("inbox-2", true, 10, applicationtest.UpsertChange(f.message))},
		f.archive: {deltaPage("archive-2", true, 10, applicationtest.UpsertChange(applicationtest.MessageID("archived")))},
		f.deleted: {deltaReset("reset-1"), deltaPage("deleted-2", true, 10)},
	}

	f.sync(t)

	want := []string{f.inbox.FolderID().Value(), f.deleted.FolderID().Value(), f.junk.FolderID().Value()}
	slices.Sort(*asked)
	slices.Sort(want)
	if !slices.Equal(*asked, want) {
		t.Fatalf("unread reads = %v, want %v (changed, rebuilt, unknown; not the reported or idle folders)", *asked, want)
	}
	folders := f.cachedFolders(t)
	if unread, _ := folders[f.inbox.FolderID().Value()].UnreadCount().Get(); unread != 9 {
		t.Fatalf("inbox unread = %d, want the provider's 9", unread)
	}
	if unread, _ := folders[f.archive.FolderID().Value()].UnreadCount().Get(); unread != 3 {
		t.Fatalf("archive unread = %d, want the delta's 3", unread)
	}
	if unread, _ := folders[f.junk.FolderID().Value()].UnreadCount().Get(); unread != 6 {
		t.Fatalf("junk unread = %d, want the provider's 6", unread)
	}
}

func TestFolderUnreadIsNotReadWhenNoFolderChanged(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2"),
		continuationRound("link-3"),
	)
	asked := f.scriptUnread(map[string]domainshared.Option[domainmail.UnreadCount]{"junk": count(1)})
	f.sync(t)
	f.sync(t) // reads the one folder whose count the initial round left unknown
	*asked = nil

	f.sync(t)

	if len(*asked) != 0 {
		t.Fatalf("unread reads on a quiet sync = %v, want none", *asked)
	}
}

func TestFolderUnreadIsNotReadAfterAFullListing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	asked := f.scriptUnread(nil)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaPage("inbox-1", true, 10, applicationtest.UpsertChange(f.message))},
	}

	f.sync(t)

	if len(*asked) != 0 {
		t.Fatalf("unread reads after a full listing = %v, want none", *asked)
	}
}

func TestFolderUnreadRefreshFailuresLeaveTheCountUnknownSoTheNextSyncRetries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		readErr error
		wantErr error
	}{
		{"the folder vanished", appmail.ErrFolderNotFound, nil},
		{"the provider failed", appshared.ErrServiceUnavailable, appshared.ErrServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t)
			f.scriptFolderDelta(
				initialRound("link-1", f.initialTree(t)...),
				continuationRound("link-2"),
				continuationRound("link-3"),
			)
			f.sync(t)
			f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
				f.inbox: {deltaPage("inbox-2", true, 10, applicationtest.UpsertChange(f.message))},
			}
			f.provider.FolderUnreadFn = func(domainmail.FolderReference) (domainshared.Option[domainmail.UnreadCount], error) {
				return unknownCount(), tc.readErr
			}

			_, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil)

			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("SynchronizeAccount() error = %v, want %v", err, tc.wantErr)
			}
			if f.cachedFolders(t)[f.inbox.FolderID().Value()].UnreadCount().IsSome() {
				t.Fatal("a failed unread read left a count that no later sync would revisit")
			}
		})
	}
}

func TestFolderUnreadUnsupportedProviderKeepsTheCountAndTheSync(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2"),
	)
	f.sync(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaPage("inbox-2", true, 10, applicationtest.UpsertChange(f.message))},
	}

	f.sync(t)

	if f.provider.Count("FolderUnreadCount") == 0 {
		t.Fatal("a changed folder never asked for its unread count")
	}
	if unread, ok := f.cachedFolders(t)[f.inbox.FolderID().Value()].UnreadCount().Get(); !ok || unread != 1 {
		t.Fatalf("inbox unread = (%d, %v), want the stored 1 kept", unread, ok)
	}
}

func TestFolderUnreadIsReadAfterAnInterruptedFolderScanResumes(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	f.scriptFolderDelta(
		initialRound("link-1", f.initialTree(t)...),
		continuationRound("link-2"),
		continuationRound("link-3"),
	)
	asked := f.scriptUnread(map[string]domainshared.Option[domainmail.UnreadCount]{"inbox": count(8)})
	f.sync(t)
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {
			deltaPage("inbox-next", false, 10, applicationtest.UpsertChange(f.message)),
			{Err: appshared.ErrServiceUnavailable},
		},
	}
	if _, err := f.workflow.SynchronizeAccount(context.Background(), syncStart, nil); err == nil {
		t.Fatal("the interrupted sync succeeded")
	}
	*asked = nil
	f.provider.Deltas = map[domainmail.FolderReference][]applicationtest.DeltaStep{
		f.inbox: {deltaPage("inbox-done", true, 10)},
	}

	f.sync(t)

	if !slices.Contains(*asked, f.inbox.FolderID().Value()) {
		t.Fatalf("unread reads after the resumed scan = %v, want the inbox read although the last page was empty", *asked)
	}
}
