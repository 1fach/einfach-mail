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

func upsertWithIsDraft(id domainshared.MessageID, received time.Time, flag *domainshared.Option[bool]) domainmail.DeltaChange {
	change := makeUpsert(id, "Synthetic subject", received, domainmail.ReadStateUnread, "")
	patch, _ := change.Upsert()
	if flag != nil {
		patch.SetIsDraft(*flag)
	}
	return domainmail.NewUpsertChange(id, patch)
}

func TestIsDraftFlagRoundTripsThroughTheEncryptedCache(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	drafts := seedFolder(t, env, "drafts")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, drafts, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	yes := applicationtest.MessageID("yes")
	no := applicationtest.MessageID("no")
	unknown := applicationtest.MessageID("unknown")
	state = commitPage(t, env, drafts, state, []domainmail.DeltaChange{
		upsertWithIsDraft(yes, cutoff.Add(3*time.Hour), &[]domainshared.Option[bool]{domainshared.Some(true)}[0]),
		upsertWithIsDraft(no, cutoff.Add(2*time.Hour), &[]domainshared.Option[bool]{domainshared.Some(false)}[0]),
		upsertWithIsDraft(unknown, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(4*time.Hour))

	want := map[domainshared.MessageID]domainshared.Option[bool]{
		yes:     domainshared.Some(true),
		no:      domainshared.Some(false),
		unknown: domainshared.None[bool](),
	}
	check := func(label string) {
		t.Helper()
		messages, err := env.cache.ListMessages(ctx, drafts)
		if err != nil || len(messages) != len(want) {
			t.Fatalf("%s: ListMessages = %d messages, %v", label, len(messages), err)
		}
		for _, message := range messages {
			if got := message.Metadata().IsDraft(); got != want[message.ID()] {
				t.Errorf("%s: %s flag = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
			read, found, err := env.cache.ReadMessage(ctx, drafts, message.ID())
			if err != nil || !found {
				t.Fatalf("%s: ReadMessage(%s) = %v, %v", label, message.ID().Value(), found, err)
			}
			if got := read.Message.Metadata().IsDraft(); got != want[message.ID()] {
				t.Errorf("%s: ReadMessage %s flag = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
		}
	}
	check("after commit")
	env.reopen(t)
	check("after reopening the encrypted cache")

	// A sparse update without the field keeps the cached value, a value
	// replaces it, and an explicit unknown clears it.
	some := func(v bool) *domainshared.Option[bool] { o := domainshared.Some(v); return &o }
	state = commitPage(t, env, drafts, state, []domainmail.DeltaChange{
		upsertWithIsDraft(yes, cutoff.Add(3*time.Hour), nil),
		upsertWithIsDraft(no, cutoff.Add(2*time.Hour), some(true)),
		upsertWithIsDraft(unknown, cutoff.Add(time.Hour), some(false)),
	}, cutoff.Add(5*time.Hour))
	want[no] = domainshared.Some(true)
	want[unknown] = domainshared.Some(false)
	check("after sparse update")

	clear := domainshared.None[bool]()
	commitPage(t, env, drafts, state, []domainmail.DeltaChange{
		upsertWithIsDraft(yes, cutoff.Add(3*time.Hour), &clear),
	}, cutoff.Add(6*time.Hour))
	want[yes] = domainshared.None[bool]()
	check("after explicit unknown")
}

func TestMovedMessageKeepsItsDraftFlag(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	srcID := applicationtest.MessageID("src")
	drafts := seedFolderWithMessage(t, env, "drafts", srcID, false)
	dest := applicationtest.FolderRef(env.accountID, "dest")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, drafts, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	flag := domainshared.Some(true)
	commitPage(t, env, drafts, state, []domainmail.DeltaChange{
		upsertWithIsDraft(srcID, cutoff.Add(time.Hour), &flag),
	}, cutoff.Add(3*time.Hour))

	dstID := applicationtest.MessageID("dst")
	if err := env.cache.MoveCachedMessage(ctx, drafts, dest, srcID, dstID); err != nil {
		t.Fatalf("MoveCachedMessage failed: %v", err)
	}
	moved, found, err := env.cache.ReadMessage(ctx, dest, dstID)
	if err != nil || !found {
		t.Fatalf("moved message missing: %v, %v", found, err)
	}
	if got, ok := moved.Message.Metadata().IsDraft().Get(); !ok || !got {
		t.Fatalf("moved flag = (%v, %v), want (true, true)", got, ok)
	}
}

func TestDamagedDraftFlagFailsClosed(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	id := applicationtest.MessageID("damaged")
	drafts := seedFolderWithMessage(t, env, "drafts", id, false)
	db := env.accountDB.DB()
	for _, statement := range []string{
		`PRAGMA ignore_check_constraints = ON`,
		`UPDATE mail_messages SET is_draft = 2`,
		`PRAGMA ignore_check_constraints = OFF`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("damage the cache (%s): %v", statement, err)
		}
	}
	if _, _, err := env.cache.ReadMessage(ctx, drafts, id); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("ReadMessage error = %v, want ErrCacheInvalidData for a damaged draft flag", err)
	}
}
