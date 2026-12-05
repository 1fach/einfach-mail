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

// upsertWithAttachments builds a complete upsert whose attachment flag is set
// to flag, or left unset when flag is nil.
func upsertWithAttachments(id domainshared.MessageID, received time.Time, flag *domainshared.Option[bool]) domainmail.DeltaChange {
	change := makeUpsert(id, "Synthetic subject", received, domainmail.ReadStateUnread, "")
	patch, _ := change.Upsert()
	if flag != nil {
		patch.SetHasAttachments(*flag)
	}
	return domainmail.NewUpsertChange(id, patch)
}

func optionalFlag(value domainshared.Option[bool]) *domainshared.Option[bool] { return &value }

func commitPage(
	t *testing.T,
	env *mailTestEnv,
	folder domainmail.FolderReference,
	state appmail.SyncState,
	changes []domainmail.DeltaChange,
	at time.Time,
) appmail.SyncState {
	t.Helper()
	page := domainmail.NewDeltaPage(changes, domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta")))
	next, err := env.cache.CommitMessageDeltaPage(context.Background(), folder, state, page, at)
	if err != nil {
		t.Fatalf("CommitMessageDeltaPage failed: %v", err)
	}
	return next
}

func TestAttachmentFlagRoundTripsThroughTheEncryptedCache(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	withID := applicationtest.MessageID("with")
	withoutID := applicationtest.MessageID("without")
	unknownID := applicationtest.MessageID("unknown")
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(withID, cutoff.Add(3*time.Hour), optionalFlag(domainshared.Some(true))),
		upsertWithAttachments(withoutID, cutoff.Add(2*time.Hour), optionalFlag(domainshared.Some(false))),
		upsertWithAttachments(unknownID, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(4*time.Hour))

	want := map[domainshared.MessageID]domainshared.Option[bool]{
		withID:    domainshared.Some(true),
		withoutID: domainshared.Some(false),
		unknownID: domainshared.None[bool](),
	}
	check := func(label string) {
		t.Helper()
		messages, err := env.cache.ListMessages(ctx, inbox)
		if err != nil || len(messages) != len(want) {
			t.Fatalf("%s: ListMessages = %d messages, %v", label, len(messages), err)
		}
		for _, message := range messages {
			if got := message.Metadata().HasAttachments(); got != want[message.ID()] {
				t.Errorf("%s: %s flag = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
			read, found, err := env.cache.ReadMessage(ctx, inbox, message.ID())
			if err != nil || !found {
				t.Fatalf("%s: ReadMessage(%s) = %v, %v", label, message.ID().Value(), found, err)
			}
			if got := read.Message.Metadata().HasAttachments(); got != want[message.ID()] {
				t.Errorf("%s: ReadMessage %s flag = %v, want %v", label, message.ID().Value(), got, want[message.ID()])
			}
		}
	}
	check("after commit")

	env.reopen(t)
	check("after reopening the encrypted cache")

	// A sparse update without the field keeps the cached value, a value
	// replaces it, and an explicit unknown clears it.
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(withID, cutoff.Add(3*time.Hour), nil),
		upsertWithAttachments(withoutID, cutoff.Add(2*time.Hour), optionalFlag(domainshared.Some(true))),
		upsertWithAttachments(unknownID, cutoff.Add(time.Hour), optionalFlag(domainshared.Some(false))),
	}, cutoff.Add(5*time.Hour))
	want[withoutID] = domainshared.Some(true)
	want[unknownID] = domainshared.Some(false)
	check("after sparse update")

	commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(withID, cutoff.Add(3*time.Hour), optionalFlag(domainshared.None[bool]())),
	}, cutoff.Add(6*time.Hour))
	want[withID] = domainshared.None[bool]()
	check("after explicit unknown")
}

func TestMovedMessageKeepsItsAttachmentFlag(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	srcID := applicationtest.MessageID("src")
	inbox := seedFolderWithMessage(t, env, "inbox", srcID, false)
	dest := applicationtest.FolderRef(env.accountID, "dest")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(srcID, cutoff.Add(time.Hour), optionalFlag(domainshared.Some(true))),
	}, cutoff.Add(3*time.Hour))

	dstID := applicationtest.MessageID("dst")
	if err := env.cache.MoveCachedMessage(ctx, inbox, dest, srcID, dstID); err != nil {
		t.Fatalf("MoveCachedMessage failed: %v", err)
	}
	moved, found, err := env.cache.ReadMessage(ctx, dest, dstID)
	if err != nil || !found {
		t.Fatalf("moved message missing: %v, %v", found, err)
	}
	if got, ok := moved.Message.Metadata().HasAttachments().Get(); !ok || !got {
		t.Fatalf("moved flag = (%v, %v), want (true, true)", got, ok)
	}
}

// A migrated cache holds rows whose flag is unknown. The forced replacement
// scan must show no icon for them until their folder's scan reaches them, then
// fill the real value and drop rows the server no longer holds.
func TestReplacementScanFillsUnknownAttachmentFlags(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	hasID := applicationtest.MessageID("has")
	hasNotID := applicationtest.MessageID("has-not")
	goneID := applicationtest.MessageID("gone")
	state = commitPage(t, env, inbox, state, []domainmail.DeltaChange{
		upsertWithAttachments(hasID, cutoff.Add(3*time.Hour), nil),
		upsertWithAttachments(hasNotID, cutoff.Add(2*time.Hour), nil),
		upsertWithAttachments(goneID, cutoff.Add(time.Hour), nil),
	}, cutoff.Add(4*time.Hour))

	resync, err := env.cache.BeginMessageFullResync(ctx, inbox, state, domainmail.NewDeltaLink("https://example.test/reset"))
	if err != nil {
		t.Fatalf("BeginMessageFullResync failed: %v", err)
	}
	firstPage := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			upsertWithAttachments(hasID, cutoff.Add(3*time.Hour), optionalFlag(domainshared.Some(true))),
		},
		domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/reset-2")),
	)
	resync, err = env.cache.CommitMessageDeltaPage(ctx, inbox, resync, firstPage, cutoff.Add(5*time.Hour))
	if err != nil {
		t.Fatalf("first replacement page failed: %v", err)
	}

	mid, err := env.cache.ListMessages(ctx, inbox)
	if err != nil || len(mid) != 3 {
		t.Fatalf("mid-scan ListMessages = %d messages, %v; every cached row stays visible", len(mid), err)
	}
	for _, message := range mid {
		got := message.Metadata().HasAttachments()
		if message.ID() == hasID {
			if v, ok := got.Get(); !ok || !v {
				t.Errorf("scanned row flag = %v, want Some(true)", got)
			}
			continue
		}
		if got.IsSome() {
			t.Errorf("%s: unscanned row flag = %v, want unknown so no wrong icon shows", message.ID().Value(), got)
		}
	}

	finalPage := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			upsertWithAttachments(hasNotID, cutoff.Add(2*time.Hour), optionalFlag(domainshared.Some(false))),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-2")),
	)
	if _, err := env.cache.CommitMessageDeltaPage(ctx, inbox, resync, finalPage, cutoff.Add(6*time.Hour)); err != nil {
		t.Fatalf("final replacement page failed: %v", err)
	}
	final, err := env.cache.ListMessages(ctx, inbox)
	if err != nil || len(final) != 2 {
		t.Fatalf("final ListMessages = %d messages, %v; the row the server dropped must go", len(final), err)
	}
	wantFinal := map[domainshared.MessageID]bool{hasID: true, hasNotID: false}
	for _, message := range final {
		if v, ok := message.Metadata().HasAttachments().Get(); !ok || v != wantFinal[message.ID()] {
			t.Errorf("%s: flag = (%v, %v), want (%v, true)", message.ID().Value(), v, ok, wantFinal[message.ID()])
		}
	}
}
