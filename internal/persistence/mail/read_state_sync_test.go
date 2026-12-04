package mail_test

import (
	"context"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func commitDeltaRound(
	t *testing.T,
	env *mailTestEnv,
	folder domainmail.FolderReference,
	state appmail.SyncState,
	link string,
	changes ...domainmail.DeltaChange,
) appmail.SyncState {
	t.Helper()
	page := domainmail.NewDeltaPage(changes, domainmail.CompletedDeltaRound(domainmail.NewDeltaLink(link)))
	next, err := env.cache.CommitMessageDeltaPage(context.Background(), folder, state, page, time.Date(2030, 1, 4, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("CommitMessageDeltaPage(%s) failed: %v", link, err)
	}
	return next
}

func requireReadState(
	t *testing.T,
	env *mailTestEnv,
	folder domainmail.FolderReference,
	id domainshared.MessageID,
	want domainmail.ReadState,
) {
	t.Helper()
	got, found, err := env.cache.MessageReadState(context.Background(), folder, id)
	if err != nil || !found {
		t.Fatalf("MessageReadState = (%v, %v, %v), want found", got, found, err)
	}
	if got != want {
		t.Fatalf("read state = %v, want %v", got, want)
	}
}

// A confirmed read write must survive later delta pages that leave isRead
// unset (Outlook.com sends "isRead": null), while a non-null value still wins.
func TestConfirmedReadStateSurvivesSparseDeltaAndYieldsToExplicitValue(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	archive := seedFolder(t, env, "archive")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := env.cache.EnsureAccountSyncScope(ctx, env.accountID, cutoff); err != nil {
		t.Fatalf("EnsureAccountSyncScope failed: %v", err)
	}
	state, err := env.cache.EnsureFolderSyncState(ctx, archive, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	id := applicationtest.MessageID("read-drift")
	received := time.Date(2030, 1, 3, 0, 0, 0, 0, time.UTC)
	state = commitDeltaRound(t, env, archive, state, "https://example.test/d1",
		makeUpsert(id, "Synthetic", received, domainmail.ReadStateUnread, ""))

	if err := env.cache.RequireFolderWriteSync(ctx, archive); err != nil {
		t.Fatalf("RequireFolderWriteSync failed: %v", err)
	}
	if err := env.cache.SetMessageReadState(ctx, archive, id, domainmail.ReadStateRead); err != nil {
		t.Fatalf("SetMessageReadState failed: %v", err)
	}

	var sparse domainmail.MessageMetadataPatch
	sparse.SetPreview(domainshared.None[domainmail.Preview]())
	state = commitDeltaRound(t, env, archive, state, "https://example.test/d2", domainmail.NewUpsertChange(id, sparse))
	requireReadState(t, env, archive, id, domainmail.ReadStateRead)

	var explicit domainmail.MessageMetadataPatch
	explicit.SetReadState(domainmail.ReadStateUnread)
	_ = commitDeltaRound(t, env, archive, state, "https://example.test/d3", domainmail.NewUpsertChange(id, explicit))
	requireReadState(t, env, archive, id, domainmail.ReadStateUnread)
}

// A move keeps the confirmed read state in the destination row.
func TestMovedMessageKeepsConfirmedReadState(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := env.cache.EnsureAccountSyncScope(ctx, env.accountID, cutoff); err != nil {
		t.Fatalf("EnsureAccountSyncScope failed: %v", err)
	}
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	id := applicationtest.MessageID("moved-read")
	received := time.Date(2030, 1, 3, 0, 0, 0, 0, time.UTC)
	commitDeltaRound(t, env, inbox, state, "https://example.test/d1",
		makeUpsert(id, "Synthetic", received, domainmail.ReadStateUnread, ""))
	if err := env.cache.SetMessageReadState(ctx, inbox, id, domainmail.ReadStateRead); err != nil {
		t.Fatalf("SetMessageReadState failed: %v", err)
	}

	archive := applicationtest.FolderRef(env.accountID, "archive")
	folders := []domainmail.Folder{
		applicationtest.Folder(inbox, domainshared.None[domainmail.FolderKind]()),
		applicationtest.Folder(archive, domainshared.None[domainmail.FolderKind]()),
	}
	if err := env.cache.ReplaceFolders(ctx, env.accountID, folders); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}
	if err := env.cache.MoveCachedMessage(ctx, inbox, archive, id, id); err != nil {
		t.Fatalf("MoveCachedMessage failed: %v", err)
	}
	requireReadState(t, env, archive, id, domainmail.ReadStateRead)
}
