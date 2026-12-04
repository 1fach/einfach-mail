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

func TestReplaceFoldersPreservesKindsAndRebaselinesUnreadOnSync(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()

	inboxRef := applicationtest.FolderRef(env.accountID, "inbox")
	childRef := applicationtest.FolderRef(env.accountID, "child")
	staleRef := applicationtest.FolderRef(env.accountID, "stale")

	inbox, _ := domainmail.NewFolder(inboxRef, domainshared.None[domainmail.FolderReference](), "Inbox")
	inbox = inbox.WithUnreadCount(domainshared.Some(domainmail.UnreadCount(5))).
		WithKind(domainshared.Some(domainmail.FolderKindInbox))
	child, _ := domainmail.NewFolder(childRef, domainshared.Some(inboxRef), "Projects")
	stale, _ := domainmail.NewFolder(staleRef, domainshared.None[domainmail.FolderReference](), "Stale")

	if err := env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{child, inbox, stale}); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}

	// ReplaceFolders ignores folder kinds from the input slice until StoreFolderKinds sets them.
	listed, err := env.cache.ListFolders(ctx, env.accountID)
	if err != nil {
		t.Fatalf("ListFolders failed: %v", err)
	}
	if len(listed) != 3 {
		t.Fatalf("len(listed) = %d, want 3", len(listed))
	}
	for _, f := range listed {
		if f.Kind().IsSome() {
			t.Fatalf("folder %v unexpectedly has kind %v before StoreFolderKinds", f.Reference(), f.Kind())
		}
		if f.UnreadCount().IsSome() {
			t.Fatalf("folder %v has displayed unread count %v before delta sync completes", f.Reference(), f.UnreadCount())
		}
	}

	// Store partial resolution: inbox assigned, archive absent, others unresolved.
	var partial domainmail.FolderKindResolution
	partial.Assign(domainmail.FolderKindInbox, inboxRef.FolderID())
	partial.ConfirmAbsent(domainmail.FolderKindArchive)
	if err := env.cache.StoreFolderKinds(ctx, env.accountID, partial); err != nil {
		t.Fatalf("StoreFolderKinds partial failed: %v", err)
	}
	unresolved, err := env.cache.HasUnresolvedFolderKinds(ctx, env.accountID)
	if err != nil || !unresolved {
		t.Fatalf("HasUnresolvedFolderKinds after partial = (%v, %v), want (true, nil)", unresolved, err)
	}

	// Store complete resolution: marks unmatched folders ordinary and clears retry row.
	var complete domainmail.FolderKindResolution
	for _, k := range domainmail.FolderKinds() {
		if k == domainmail.FolderKindInbox {
			complete.Assign(k, inboxRef.FolderID())
		} else {
			complete.ConfirmAbsent(k)
		}
	}
	if err := env.cache.StoreFolderKinds(ctx, env.accountID, complete); err != nil {
		t.Fatalf("StoreFolderKinds complete failed: %v", err)
	}
	unresolved, err = env.cache.HasUnresolvedFolderKinds(ctx, env.accountID)
	if err != nil || unresolved {
		t.Fatalf("HasUnresolvedFolderKinds after complete = (%v, %v), want (false, nil)", unresolved, err)
	}

	// ReplaceFolders removing stale folder must preserve inbox's stored kind.
	updatedInbox, _ := domainmail.NewFolder(inboxRef, domainshared.None[domainmail.FolderReference](), "Inbox Renamed")
	updatedInbox = updatedInbox.WithUnreadCount(domainshared.Some(domainmail.UnreadCount(4)))
	if err := env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{updatedInbox, child}); err != nil {
		t.Fatalf("second ReplaceFolders failed: %v", err)
	}

	// Complete delta sync on inbox with 1 cached unread message => unread_uncached = 3, total displayed = 4.
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inboxRef, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	page := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{applicationtest.UpsertChange(applicationtest.MessageID("u1"))},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/done")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, inboxRef, state, page, cutoff.Add(time.Hour)); err != nil {
		t.Fatalf("CommitMessageDeltaPage failed: %v", err)
	}

	// Reopen DB and verify persisted folders, kind, and unread counts.
	reopened := env.reopen(t)
	after, err := reopened.ListFolders(ctx, env.accountID)
	if err != nil {
		t.Fatalf("ListFolders after reopen failed: %v", err)
	}
	if len(after) != 2 {
		t.Fatalf("len(after) = %d, want 2", len(after))
	}
	var gotInbox domainmail.Folder
	for _, f := range after {
		if f.Reference() == inboxRef {
			gotInbox = f
		}
	}
	if kind, ok := gotInbox.Kind().Get(); !ok || kind != domainmail.FolderKindInbox {
		t.Fatalf("inbox kind after ReplaceFolders + reopen = (%v, %v), want Inbox", kind, ok)
	}
	if unread, ok := gotInbox.UnreadCount().Get(); !ok || unread != 4 {
		t.Fatalf("inbox unread = (%v, %v), want 4", unread, ok)
	}

	// Marking the single cached unread message read decrements displayed unread count to 3.
	if err := reopened.SetMessageReadState(
		ctx,
		inboxRef,
		applicationtest.MessageID("u1"),
		domainmail.ReadStateRead,
	); err != nil {
		t.Fatalf("SetMessageReadState failed: %v", err)
	}
	afterRead, err := reopened.ListFolders(ctx, env.accountID)
	if err != nil {
		t.Fatalf("ListFolders after mark read failed: %v", err)
	}
	for _, f := range afterRead {
		if f.Reference() == inboxRef {
			if unread, ok := f.UnreadCount().Get(); !ok || unread != 3 {
				t.Fatalf("inbox unread after mark read = (%v, %v), want 3", unread, ok)
			}
		}
	}
}

func TestReplaceFoldersValidationErrors(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	ref1 := applicationtest.FolderRef(env.accountID, "f1")
	missingParent := applicationtest.FolderRef(env.accountID, "missing")

	f1, _ := domainmail.NewFolder(ref1, domainshared.None[domainmail.FolderReference](), "F1")
	f1Dup, _ := domainmail.NewFolder(ref1, domainshared.None[domainmail.FolderReference](), "F1 Dup")
	if err := env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{f1, f1Dup}); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("duplicate folder error = %v, want ErrCacheInvalidData", err)
	}

	orphan, _ := domainmail.NewFolder(ref1, domainshared.Some(missingParent), "Orphan")
	if err := env.cache.ReplaceFolders(ctx, env.accountID, []domainmail.Folder{orphan}); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("missing parent error = %v, want ErrCacheInvalidData", err)
	}
}
