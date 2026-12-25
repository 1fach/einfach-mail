package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

func TestRemoveCachedMessageDeletesRowBodyAndFolderMarkerTogether(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("m1")
	folder := seedFolderWithMessage(t, env, "deleted", id, true)
	if err := env.cache.StoreMessageContent(ctx, folder, id, contentOf(domainmail.NewMessageBody(domainmail.BodyTypeText, "synthetic body"))); err != nil {
		t.Fatal(err)
	}
	if err := env.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		t.Fatal(err)
	}

	if err := env.cache.RemoveCachedMessage(ctx, folder, id); err != nil {
		t.Fatalf("RemoveCachedMessage() error = %v", err)
	}

	reopened := env.reopen(t)
	if _, found, err := reopened.ReadMessage(ctx, folder, id); err != nil || found {
		t.Fatalf("ReadMessage() = found %t, err %v; want the row and body gone", found, err)
	}
	if required, err := reopened.FolderWriteSyncRequired(ctx, folder); err != nil || required {
		t.Fatalf("FolderWriteSyncRequired() = %t, %v; want the marker cleared with the row", required, err)
	}
}

func TestRemoveCachedMessageRefusesAMessageItDoesNotHold(t *testing.T) {
	t.Parallel()
	env := newMailTestEnv(t)
	ctx := context.Background()
	folder := seedFolderWithMessage(t, env, "deleted", applicationtest.MessageID("m1"), false)
	if err := env.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		t.Fatal(err)
	}

	err := env.cache.RemoveCachedMessage(ctx, folder, applicationtest.MessageID("absent"))
	if !errors.Is(err, appmail.ErrMessageNotCached) {
		t.Fatalf("RemoveCachedMessage(absent) = %v, want ErrMessageNotCached", err)
	}
	if required, err := env.cache.FolderWriteSyncRequired(ctx, folder); err != nil || !required {
		t.Fatalf("a failed removal must keep the marker; got required %t, err %v", required, err)
	}
	if _, found, err := env.cache.ReadMessage(ctx, folder, applicationtest.MessageID("m1")); err != nil || !found {
		t.Fatal("a failed removal deleted another message")
	}
}
