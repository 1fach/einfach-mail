package mail_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type folderSpec struct {
	name   string
	parent string
	unread domainshared.Option[domainmail.UnreadCount]
}

func someUnread(n uint32) domainshared.Option[domainmail.UnreadCount] {
	return domainshared.Some(domainmail.UnreadCount(n))
}

func (e *mailTestEnv) folder(t *testing.T, spec folderSpec) domainmail.Folder {
	t.Helper()
	parent := domainshared.None[domainmail.FolderReference]()
	if spec.parent != "" {
		parent = domainshared.Some(applicationtest.FolderRef(e.accountID, spec.parent))
	}
	folder, err := domainmail.NewFolder(applicationtest.FolderRef(e.accountID, spec.name), parent, "Synthetic "+spec.name)
	if err != nil {
		t.Fatal(err)
	}
	return folder.WithUnreadCount(spec.unread)
}

func (e *mailTestEnv) folders(t *testing.T, specs ...folderSpec) []domainmail.Folder {
	t.Helper()
	folders := make([]domainmail.Folder, 0, len(specs))
	for _, spec := range specs {
		folders = append(folders, e.folder(t, spec))
	}
	return folders
}

func (e *mailTestEnv) ids(names ...string) []domainshared.FolderID {
	ids := make([]domainshared.FolderID, 0, len(names))
	for _, name := range names {
		ids = append(ids, applicationtest.FolderRef(e.accountID, name).FolderID())
	}
	return ids
}

func testCursor(link string) domainmail.FolderDeltaCursor {
	return domainmail.NewFolderDeltaCursor(domainmail.NewDeltaLink(link), applicationtest.Must(domainshared.NewFolderID("synthetic-root")))
}

func (e *mailTestEnv) listed(t *testing.T) map[string]domainmail.Folder {
	t.Helper()
	folders, err := e.cache.ListFolders(context.Background(), e.accountID)
	if err != nil {
		t.Fatalf("ListFolders failed: %v", err)
	}
	byID := make(map[string]domainmail.Folder, len(folders))
	for _, folder := range folders {
		byID[folder.Reference().FolderID().Value()] = folder
	}
	return byID
}

func (e *mailTestEnv) displayedUnread(t *testing.T, name string) domainshared.Option[domainmail.UnreadCount] {
	t.Helper()
	folder, ok := e.listed(t)[applicationtest.FolderRef(e.accountID, name).FolderID().Value()]
	if !ok {
		t.Fatalf("folder %s is not cached", name)
	}
	return folder.UnreadCount()
}

func (e *mailTestEnv) commitRound(t *testing.T, name string, changes ...domainmail.DeltaChange) {
	t.Helper()
	ctx := context.Background()
	ref := applicationtest.FolderRef(e.accountID, name)
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := e.cache.EnsureFolderSyncState(ctx, ref, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState(%s) failed: %v", name, err)
	}
	page := domainmail.NewDeltaPage(changes, domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/done")))
	if _, err := e.cache.CommitMessageDeltaPage(ctx, ref, state, page, cutoff.Add(time.Hour)); err != nil {
		t.Fatalf("CommitMessageDeltaPage(%s) failed: %v", name, err)
	}
}

func wantUnread(t *testing.T, label string, got domainshared.Option[domainmail.UnreadCount], want uint32) {
	t.Helper()
	if count, ok := got.Get(); !ok || count != domainmail.UnreadCount(want) {
		t.Fatalf("%s unread = (%v, %v), want %d", label, count, ok, want)
	}
}

func TestFolderDeltaCursorSavesWithTreeAndClearsOnPlainReplace(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()

	if _, found, err := env.cache.LoadFolderDeltaCursor(ctx, env.accountID); err != nil || found {
		t.Fatalf("LoadFolderDeltaCursor on a new cache = (found %v, %v), want none", found, err)
	}
	folders := env.folders(t, folderSpec{name: "inbox"}, folderSpec{name: "child", parent: "inbox"})
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, folders, testCursor("link-1")); err != nil {
		t.Fatalf("ReplaceFoldersWithCursor failed: %v", err)
	}
	reopened := env.reopen(t)
	cursor, found, err := reopened.LoadFolderDeltaCursor(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadFolderDeltaCursor = (found %v, %v), want the saved cursor", found, err)
	}
	if cursor.DeltaLink().Value() != "link-1" || cursor.MailboxRoot().Value() != "synthetic-root" {
		t.Fatalf("cursor = %v, want link-1 and synthetic-root", cursor)
	}

	if err := reopened.ReplaceFolders(ctx, env.accountID, folders); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}
	if _, found, err := reopened.LoadFolderDeltaCursor(ctx, env.accountID); err != nil || found {
		t.Fatalf("cursor after a plain replacement = (found %v, %v), want none", found, err)
	}
}

func TestReplaceFoldersWithCursorRejectsAnInvalidTreeWithoutSavingTheCursor(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()

	orphan := env.folders(t, folderSpec{name: "orphan", parent: "missing"})
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, orphan, testCursor("link")); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("orphan tree error = %v, want ErrCacheInvalidData", err)
	}
	if _, found, _ := env.cache.LoadFolderDeltaCursor(ctx, env.accountID); found {
		t.Fatal("a rejected snapshot left a cursor")
	}
	valid := env.folders(t, folderSpec{name: "inbox"})
	empty := domainmail.NewFolderDeltaCursor(domainmail.NewDeltaLink(""), applicationtest.Must(domainshared.NewFolderID("root")))
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, valid, empty); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("empty link error = %v, want ErrCacheInvalidData", err)
	}
	if len(env.listed(t)) != 0 {
		t.Fatal("a rejected cursor left the folder snapshot applied")
	}
}

func TestClearFolderDeltaCursorForgetsOnlyTheCursor(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	folders := env.folders(t, folderSpec{name: "inbox"})
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, folders, testCursor("link")); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.ClearFolderDeltaCursor(ctx, env.accountID); err != nil {
		t.Fatalf("ClearFolderDeltaCursor failed: %v", err)
	}
	if _, found, _ := env.cache.LoadFolderDeltaCursor(ctx, env.accountID); found {
		t.Fatal("cursor survived ClearFolderDeltaCursor")
	}
	if len(env.listed(t)) != 1 {
		t.Fatal("ClearFolderDeltaCursor changed the cached folders")
	}
	if err := env.cache.ClearFolderDeltaCursor(ctx, env.accountID); err != nil {
		t.Fatalf("clearing an absent cursor failed: %v", err)
	}
}

func TestApplyFolderDeltaAddsRenamesReparentsAndRemovesKeepingKindsAndUncachedCounts(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t,
		folderSpec{name: "inbox", unread: someUnread(5)},
		folderSpec{name: "work"},
		folderSpec{name: "old"},
		folderSpec{name: "stale", parent: "old"},
	), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	var kinds domainmail.FolderKindResolution
	kinds.Assign(domainmail.FolderKindInbox, applicationtest.FolderRef(env.accountID, "inbox").FolderID())
	if err := env.cache.StoreFolderKinds(ctx, env.accountID, kinds); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "inbox", applicationtest.UpsertChange(applicationtest.MessageID("u1")))
	wantUnread(t, "inbox before the delta", env.displayedUnread(t, "inbox"), 5)

	renamedInbox := env.folder(t, folderSpec{name: "inbox", unread: someUnread(9)})
	upserts := []domainmail.Folder{
		renamedInbox,
		env.folder(t, folderSpec{name: "fresh", parent: "work"}),
		env.folder(t, folderSpec{name: "work", parent: "inbox"}),
	}
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID, upserts, env.ids("old"), testCursor("link-2")); err != nil {
		t.Fatalf("ApplyFolderDelta failed: %v", err)
	}

	listed := env.listed(t)
	if len(listed) != 3 {
		t.Fatalf("cached folders = %d, want inbox, work and fresh (old and its child removed)", len(listed))
	}
	inbox := listed["folder-inbox"]
	if kind, ok := inbox.Kind().Get(); !ok || kind != domainmail.FolderKindInbox {
		t.Fatalf("inbox kind = (%v, %v), want the stored Inbox kind kept", kind, ok)
	}
	if parent, ok := listed["folder-work"].Parent().Get(); !ok || parent.FolderID().Value() != "folder-inbox" {
		t.Fatalf("work parent = (%v, %v), want inbox", parent, ok)
	}
	if parent, ok := listed["folder-fresh"].Parent().Get(); !ok || parent.FolderID().Value() != "folder-work" {
		t.Fatalf("fresh parent = (%v, %v), want work", parent, ok)
	}
	// The uncached count stays 4 (5 reported minus 1 cached) until a round rebaselines it.
	wantUnread(t, "inbox after the delta", inbox.UnreadCount(), 5)
	env.commitRound(t, "inbox")
	wantUnread(t, "inbox after the next round", env.displayedUnread(t, "inbox"), 9)

	cursor, _, _ := env.cache.LoadFolderDeltaCursor(ctx, env.accountID)
	if cursor.DeltaLink().Value() != "link-2" {
		t.Fatalf("cursor link = %q, want link-2", cursor.DeltaLink().Value())
	}
}

func TestApplyFolderDeltaReparentsBeforeRemovingSoTheMovedFolderKeepsItsMessages(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t,
		folderSpec{name: "doomed"},
		folderSpec{name: "keeper"},
		folderSpec{name: "moved", parent: "doomed"},
	), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "moved", applicationtest.UpsertChange(applicationtest.MessageID("m1")))

	moved := env.folder(t, folderSpec{name: "moved", parent: "keeper"})
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID, []domainmail.Folder{moved}, env.ids("doomed"), testCursor("link-2")); err != nil {
		t.Fatalf("ApplyFolderDelta failed: %v", err)
	}
	listed := env.listed(t)
	if _, ok := listed["folder-moved"]; !ok || len(listed) != 2 {
		t.Fatalf("cached folders = %v, want keeper and the moved folder", listed)
	}
	messages, err := env.cache.ListMessages(ctx, applicationtest.FolderRef(env.accountID, "moved"))
	if err != nil || len(messages) != 1 {
		t.Fatalf("moved folder messages = (%d, %v), want its cached message kept", len(messages), err)
	}
}

func TestApplyFolderDeltaRollsBackWhenTheRoundLeavesAnOrphanOrACycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cases := []struct {
		name    string
		upserts []folderSpec
	}{
		{"upsert names a parent that is not cached", []folderSpec{{name: "a", parent: "nowhere"}}},
		{"upserts form a cycle", []folderSpec{{name: "top", parent: "leaf"}}},
		{"new folders form a cycle", []folderSpec{{name: "x", parent: "y"}, {name: "y", parent: "x"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newMailTestEnv(t)
			if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t,
				folderSpec{name: "top", unread: someUnread(2)},
				folderSpec{name: "leaf", parent: "top"},
				folderSpec{name: "a"},
			), testCursor("link-1")); err != nil {
				t.Fatal(err)
			}
			err := env.cache.ApplyFolderDelta(ctx, env.accountID, env.folders(t, tc.upserts...), nil, testCursor("link-2"))
			if !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("ApplyFolderDelta error = %v, want ErrCacheInvalidData", err)
			}
			if len(env.listed(t)) != 3 {
				t.Fatalf("folders after a rejected round = %d, want the 3 original folders", len(env.listed(t)))
			}
			cursor, found, _ := env.cache.LoadFolderDeltaCursor(ctx, env.accountID)
			if !found || cursor.DeltaLink().Value() != "link-1" {
				t.Fatalf("cursor after a rejected round = (%v, %v), want link-1 kept", cursor, found)
			}
		})
	}
}

func TestApplyFolderDeltaRejectsRepeatedIDs(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t, folderSpec{name: "a"}), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	dup := env.folders(t, folderSpec{name: "a"}, folderSpec{name: "a"})
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID, dup, nil, testCursor("link-2")); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("duplicate upserts error = %v, want ErrCacheInvalidData", err)
	}
	one := env.folders(t, folderSpec{name: "a"})
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID, one, env.ids("a"), testCursor("link-2")); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("upsert and removal of one folder error = %v, want ErrCacheInvalidData", err)
	}
}

func TestIdleFolderKeepsItsUncachedUnreadWhenARoundCompletesAfterAFolderDelta(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t,
		folderSpec{name: "idle", unread: someUnread(4)},
		folderSpec{name: "busy", unread: someUnread(4)},
	), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	idleRef := applicationtest.FolderRef(env.accountID, "idle")
	env.commitRound(t, "idle", applicationtest.UpsertChange(applicationtest.MessageID("i1")))
	env.commitRound(t, "busy", applicationtest.UpsertChange(applicationtest.MessageID("b1")))
	wantUnread(t, "idle", env.displayedUnread(t, "idle"), 4)

	// The user reads the cached message, so the cached part drops while the provider report stays at 4.
	if err := env.cache.SetMessageReadState(ctx, idleRef, applicationtest.MessageID("i1"), domainmail.ReadStateRead); err != nil {
		t.Fatal(err)
	}
	wantUnread(t, "idle after the local read", env.displayedUnread(t, "idle"), 3)

	// The folder delta refreshes only busy; idle's reported 4 is now stale.
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID,
		env.folders(t, folderSpec{name: "busy", unread: someUnread(2)}), nil, testCursor("link-2")); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "idle")
	wantUnread(t, "idle after an unrefreshed round", env.displayedUnread(t, "idle"), 3)
	env.commitRound(t, "busy")
	wantUnread(t, "busy after a refreshed round", env.displayedUnread(t, "busy"), 2)
}

func TestFolderUpsertWithoutAUnreadCountIsNotFreshAndKeepsTheKnownCount(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID,
		env.folders(t, folderSpec{name: "a", unread: someUnread(3)}), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "a")
	wantUnread(t, "a", env.displayedUnread(t, "a"), 3)

	if err := env.cache.ApplyFolderDelta(ctx, env.accountID,
		env.folders(t, folderSpec{name: "a"}), nil, testCursor("link-2")); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "a")
	wantUnread(t, "a after a rename with no count", env.displayedUnread(t, "a"), 3)
}

func TestRebaselineFolderUnreadDerivesTheUncachedCountAndSpendsTheReport(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID,
		env.folders(t, folderSpec{name: "a"}, folderSpec{name: "b", unread: someUnread(1)}), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}
	aRef := applicationtest.FolderRef(env.accountID, "a")
	env.commitRound(t, "a", applicationtest.UpsertChange(applicationtest.MessageID("a1")))
	if env.displayedUnread(t, "a").IsSome() {
		t.Fatal("a folder with no reported count shows one")
	}

	if err := env.cache.RebaselineFolderUnread(ctx, aRef, someUnread(6)); err != nil {
		t.Fatalf("RebaselineFolderUnread failed: %v", err)
	}
	wantUnread(t, "a after a report of 6 with 1 cached unread", env.displayedUnread(t, "a"), 6)

	if err := env.cache.SetMessageReadState(ctx, aRef, applicationtest.MessageID("a1"), domainmail.ReadStateRead); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "a")
	wantUnread(t, "a after a round that must not reuse the spent report", env.displayedUnread(t, "a"), 5)

	if err := env.cache.RebaselineFolderUnread(ctx, aRef, domainshared.None[domainmail.UnreadCount]()); err != nil {
		t.Fatal(err)
	}
	if env.displayedUnread(t, "a").IsSome() {
		t.Fatal("an unknown report left a displayed count")
	}
	if err := env.cache.RebaselineFolderUnread(ctx, aRef, someUnread(0)); err != nil {
		t.Fatal(err)
	}
	wantUnread(t, "a after a report of 0", env.displayedUnread(t, "a"), 0)

	missing := applicationtest.FolderRef(env.accountID, "missing")
	if err := env.cache.RebaselineFolderUnread(ctx, missing, someUnread(1)); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("uncached folder error = %v, want ErrCacheInvalidData", err)
	}
}

func TestApplyFolderDeltaExpiresAReportAnEarlierInterruptedSyncLeftFresh(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	// The folder list stores a fresh report, and the sync is interrupted before any message round spends it.
	if err := env.cache.ReplaceFoldersWithCursor(ctx, env.accountID, env.folders(t,
		folderSpec{name: "idle", unread: someUnread(4)},
		folderSpec{name: "other"},
	), testCursor("link-1")); err != nil {
		t.Fatal(err)
	}

	// The next sync's folder delta does not mention idle, so its report is no longer current.
	if err := env.cache.ApplyFolderDelta(ctx, env.accountID,
		env.folders(t, folderSpec{name: "other", unread: someUnread(1)}), nil, testCursor("link-2")); err != nil {
		t.Fatal(err)
	}
	env.commitRound(t, "idle", applicationtest.UpsertChange(applicationtest.MessageID("i1")))

	if env.displayedUnread(t, "idle").IsSome() {
		t.Fatal("a round derived a count from a report that an earlier sync left behind")
	}
}
