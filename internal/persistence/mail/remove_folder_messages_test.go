package mail_test

import (
	"context"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestRemoveCachedFolderMessagesDeletesEveryRowBodyAndTheMarkerTogether(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	folder := seedFolderWithMessage(t, env, "deleted", id, true)
	other := applicationtest.FolderRef(env.accountID, "dest")
	if err := env.cache.StoreMessageContent(ctx, folder, id, contentOf(domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic body"))); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.RemoveCachedFolderMessages(ctx, folder); err != nil {
		t.Fatalf("RemoveCachedFolderMessages() error = %v", err)
	}

	reopened := env.reopen(t)
	if _, found, err := reopened.ReadMessage(ctx, folder, id); err != nil || found {
		t.Fatalf("ReadMessage() = found %t, err %v; want the row and body gone", found, err)
	}
	if required, err := reopened.FolderWriteSyncRequired(ctx, folder); err != nil || required {
		t.Fatalf("FolderWriteSyncRequired() = %t, %v; want the marker cleared with the rows", required, err)
	}
	if _, err := reopened.FolderWriteSyncRequired(ctx, other); err != nil {
		t.Fatalf("another folder became unreadable: %v", err)
	}
}

func TestRemoveCachedFolderMessagesLeavesOtherFoldersAlone(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	deleted := seedFolderWithMessage(t, env, "deleted", applicationtest.MessageID("m1"), false)
	sibling := applicationtest.FolderRef(env.accountID, "dest")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, sibling, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	siblingID := applicationtest.MessageID("keep-me")
	page := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{makeUpsert(siblingID, "Kept", cutoff.Add(time.Hour), domainmail.ReadStateRead, "")},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, sibling, state, page, cutoff.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RequireFolderWriteSync(ctx, deleted); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RequireFolderWriteSync(ctx, sibling); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.RemoveCachedFolderMessages(ctx, deleted); err != nil {
		t.Fatalf("RemoveCachedFolderMessages() error = %v", err)
	}
	if _, found, err := env.cache.ReadMessage(ctx, sibling, siblingID); err != nil || !found {
		t.Fatalf("emptying one folder removed another folder's message: found %t, err %v", found, err)
	}
	if required, err := env.cache.FolderWriteSyncRequired(ctx, sibling); err != nil || !required {
		t.Fatalf("emptying one folder changed another's marker: required %t, err %v", required, err)
	}
}

func TestRemoveCachedFolderMessagesOnAnEmptyFolderStillClearsTheMarker(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	folder := seedFolderWithMessage(t, env, "deleted", applicationtest.MessageID("m1"), false)
	if err := env.cache.RemoveCachedFolderMessages(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RemoveCachedFolderMessages(ctx, folder); err != nil {
		t.Fatalf("second RemoveCachedFolderMessages() error = %v", err)
	}
	if required, err := env.cache.FolderWriteSyncRequired(ctx, folder); err != nil || required {
		t.Fatalf("an already empty folder kept the marker: required %t, err %v", required, err)
	}
}
