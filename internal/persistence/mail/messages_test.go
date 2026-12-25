package mail_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func seedFolderWithMessage(
	t *testing.T,
	env *mailTestEnv,
	folderName string,
	msgID domainshared.MessageID,
	withPreview bool,
) domainmail.FolderReference {
	t.Helper()
	ctx := context.Background()
	ref := applicationtest.FolderRef(env.accountID, folderName)
	destRef := applicationtest.FolderRef(env.accountID, "dest")
	folders := []domainmail.Folder{
		applicationtest.Folder(ref, domainshared.None[domainmail.FolderKind]()),
		applicationtest.Folder(destRef, domainshared.None[domainmail.FolderKind]()),
	}
	if err := env.cache.ReplaceFolders(ctx, env.accountID, folders); err != nil {
		t.Fatalf("ReplaceFolders failed: %v", err)
	}
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, ref, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	preview := ""
	if withPreview {
		preview = "Source preview"
	}
	page := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(msgID, "Original", cutoff.Add(time.Hour), domainmail.ReadStateUnread, preview),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d1")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, ref, state, page, cutoff.Add(2*time.Hour)); err != nil {
		t.Fatalf("CommitMessageDeltaPage failed: %v", err)
	}
	return ref
}

func TestMessageWriteMarkersReadStateFlagAndBodyPersistence(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	msgID := applicationtest.MessageID("m1")
	inbox := seedFolderWithMessage(t, env, "inbox", msgID, true)

	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatalf("RequireFolderWriteSync failed: %v", err)
	}
	req, err := env.cache.FolderWriteSyncRequired(ctx, inbox)
	if err != nil || !req {
		t.Fatalf("FolderWriteSyncRequired = (%v, %v), want (true, nil)", req, err)
	}
	if err := env.cache.SetMessageReadState(ctx, inbox, msgID, domainmail.ReadStateRead); err != nil {
		t.Fatalf("SetMessageReadState failed: %v", err)
	}
	req, err = env.cache.FolderWriteSyncRequired(ctx, inbox)
	if err != nil || req {
		t.Fatalf("FolderWriteSyncRequired after SetMessageReadState = (%v, %v), want (false, nil)", req, err)
	}

	if err := env.cache.RequireFolderWriteSync(ctx, inbox); err != nil {
		t.Fatalf("RequireFolderWriteSync failed: %v", err)
	}
	if err := env.cache.SetMessageFollowUpFlagStatus(ctx, inbox, msgID, domainmail.FollowUpFlagged); err != nil {
		t.Fatalf("SetMessageFollowUpFlagStatus failed: %v", err)
	}
	if req, err := env.cache.FolderWriteSyncRequired(ctx, inbox); err != nil || req {
		t.Fatalf("FolderWriteSyncRequired after flag = (%v, %v), want (false, nil)", req, err)
	}

	body := domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>Body content</p>")
	if err := env.cache.StoreMessageContent(ctx, inbox, msgID, contentOf(body)); err != nil {
		t.Fatalf("StoreMessageContent failed: %v", err)
	}

	reopened := env.reopen(t)
	gotState, found, err := reopened.MessageReadState(ctx, inbox, msgID)
	if err != nil || !found || gotState != domainmail.ReadStateRead {
		t.Fatalf("MessageReadState = (%v, %v, %v), want (Read, true, nil)", gotState, found, err)
	}
	cached, found, err := reopened.ReadMessage(ctx, inbox, msgID)
	if err != nil || !found {
		t.Fatalf("ReadMessage = (%v, %v), want found", found, err)
	}
	if flag, ok := cached.Message.Metadata().FollowUpFlagStatus().Get(); !ok || flag != domainmail.FollowUpFlagged {
		t.Fatalf("flag = (%v, %v), want Flagged", flag, ok)
	}
	if gotContent, ok := cached.Content.Get(); !ok || gotContent.Body().Content() != "<p>Body content</p>" || gotContent.Body().ContentType() != domainmail.BodyTypeHTML {
		t.Fatalf("content = (%v, %v), want an HTML body", gotContent, ok)
	}

	missingID := applicationtest.MessageID("absent")
	if err := reopened.SetMessageReadState(ctx, inbox, missingID, domainmail.ReadStateRead); !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("SetMessageReadState(absent) = %v, want ErrMessageNotCached", err)
	}
	if err := reopened.StoreMessageContent(ctx, inbox, missingID, contentOf(body)); !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("StoreMessageContent(absent) = %v, want ErrMessageNotCached", err)
	}
}

func TestMoveAndCopyCachedMessageMergeAndValidation(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	srcID := applicationtest.MessageID("src")
	dstID := applicationtest.MessageID("dst")
	inbox := seedFolderWithMessage(t, env, "inbox", srcID, true)
	dest := applicationtest.FolderRef(env.accountID, "dest")
	missing := applicationtest.FolderRef(env.accountID, "missing")

	body := domainmail.NewMessageBody(domainmail.BodyTypeText, "raw body")
	if err := env.cache.StoreMessageContent(ctx, inbox, srcID, contentOf(body)); err != nil {
		t.Fatalf("StoreMessageContent failed: %v", err)
	}

	if err := env.cache.CopyCachedMessage(ctx, inbox, inbox, srcID, dstID); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("Copy same folder error = %v, want ErrCacheInvalidData", err)
	}
	if err := env.cache.CopyCachedMessage(ctx, inbox, dest, srcID, srcID); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("Copy same ID error = %v, want ErrCacheInvalidData", err)
	}
	if err := env.cache.CopyCachedMessage(ctx, inbox, missing, srcID, dstID); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("Copy missing dest error = %v, want ErrCacheInvalidData", err)
	}

	if err := env.cache.CopyCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("CopyCachedMessage failed: %v", err)
	}
	if _, found, err := env.cache.ReadMessage(ctx, inbox, srcID); err != nil || !found {
		t.Fatalf("source missing after copy: %v, %v", found, err)
	}
	copied, found, err := env.cache.ReadMessage(ctx, dest, dstID)
	if err != nil || !found || !copied.Content.IsSome() {
		t.Fatalf("copied message missing or body lost: %v, %v", found, err)
	}

	// The destination subject wins, and its NULL preview and body are filled from
	// the source.
	destState, err := env.cache.EnsureFolderSyncState(ctx, dest, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("EnsureFolderSyncState(dest) failed: %v", err)
	}
	destPatch := makeUpsert(
		dstID,
		"Destination Wins",
		time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC),
		domainmail.ReadStateRead,
		"",
	)
	if _, err := env.cache.CommitMessageDeltaPage(
		ctx,
		dest,
		destState,
		domainmail.NewDeltaPage([]domainmail.DeltaChange{destPatch}, domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2"))),
		time.Date(2030, 1, 2, 1, 0, 0, 0, time.UTC),
	); err != nil {
		t.Fatalf("CommitMessageDeltaPage(dest) failed: %v", err)
	}

	if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("MoveCachedMessage merge failed: %v", err)
	}
	if _, found, err := env.cache.ReadMessage(ctx, inbox, srcID); err != nil || found {
		t.Fatalf("source still present after move: found=%v err=%v", found, err)
	}
	merged, found, err := env.cache.ReadMessage(ctx, dest, dstID)
	if err != nil || !found {
		t.Fatalf("merged message missing: %v, %v", found, err)
	}
	if subj, _ := merged.Message.Metadata().Subject().Get(); subj != "Destination Wins" {
		t.Fatalf("merged subject = %q, want Destination Wins", subj)
	}
	if prev, ok := merged.Message.Metadata().Preview().Get(); !ok || prev.Value() != "Source preview" {
		t.Fatalf("merged preview = (%v, %v), want Source preview", prev, ok)
	}
	if gotContent, ok := merged.Content.Get(); !ok || gotContent.Body().Content() != "raw body" {
		t.Fatalf("merged content = (%v, %v), want raw body", gotContent, ok)
	}
}
