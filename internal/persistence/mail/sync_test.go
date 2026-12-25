package mail_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func seedFolder(t *testing.T, env *mailTestEnv, name string) domainmail.FolderReference {
	t.Helper()
	ref := applicationtest.FolderRef(env.accountID, name)
	folder := applicationtest.Folder(ref, domainshared.None[domainmail.FolderKind]())
	if err := env.cache.ReplaceFolders(context.Background(), env.accountID, []domainmail.Folder{folder}); err != nil {
		t.Fatalf("ReplaceFolders(%s) failed: %v", name, err)
	}
	return ref
}

func makeUpsert(
	id domainshared.MessageID,
	subject string,
	received time.Time,
	readState domainmail.ReadState,
	previewText string,
) domainmail.DeltaChange {
	from, _ := domainmail.NewMailbox("ada@example.test", domainshared.Some("Ada Lovelace"))
	var patch domainmail.MessageMetadataPatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetFrom(domainshared.Some(from))
	patch.SetSender(domainshared.None[domainmail.Mailbox]())
	patch.SetReceivedAt(received)
	patch.SetReadState(readState)
	if previewText != "" {
		if prev, ok := domainmail.PreviewFromUntrusted(previewText); ok {
			patch.SetPreview(domainshared.Some(prev))
		}
	}
	return domainmail.NewUpsertChange(id, patch)
}

func TestSyncDeltaPagesCutoffPreviewAndOptimisticCheckpoint(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")

	cutoff := time.Date(2030, 1, 5, 0, 0, 0, 0, time.UTC)
	if err := env.cache.EnsureAccountSyncScope(ctx, env.accountID, cutoff); err != nil {
		t.Fatalf("EnsureAccountSyncScope failed: %v", err)
	}
	// A later cutoff must not replace the first.
	if err := env.cache.EnsureAccountSyncScope(ctx, env.accountID, cutoff.Add(48*time.Hour)); err != nil {
		t.Fatalf("second EnsureAccountSyncScope failed: %v", err)
	}

	state, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff.Add(96*time.Hour))
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	if !state.Cutoff().Equal(cutoff) {
		t.Fatalf("state.Cutoff() = %v, want %v", state.Cutoff(), cutoff)
	}

	longPreview := "  Hello\u200B\nworld\u202E  " + strings.Repeat("x", 300)
	oldID := applicationtest.MessageID("old-before-cutoff")
	edgeID := applicationtest.MessageID("at-cutoff")
	newID := applicationtest.MessageID("newest")

	page1 := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(oldID, "Too old", cutoff.Add(-time.Second), domainmail.ReadStateRead, "ignored"),
			makeUpsert(edgeID, "At cutoff", cutoff, domainmail.ReadStateUnread, longPreview),
		},
		domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/next-1")),
	)
	state1, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state, page1, cutoff.Add(time.Minute))
	if err != nil {
		t.Fatalf("CommitMessageDeltaPage page1 failed: %v", err)
	}
	if state1.IsSynchronized() || state1.CheckpointRevision() != 1 {
		t.Fatalf("state1 = %v, want unsynchronized revision 1", state1)
	}

	if _, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state, page1, cutoff.Add(time.Minute)); !errors.Is(err, appmail.ErrSyncStateChanged) {
		t.Fatalf("stale CommitMessageDeltaPage error = %v, want ErrSyncStateChanged", err)
	}

	page2 := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(newID, "Newest", cutoff.Add(time.Hour), domainmail.ReadStateUnread, "short preview"),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-1")),
	)
	state2, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state1, page2, cutoff.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("CommitMessageDeltaPage page2 failed: %v", err)
	}
	if !state2.IsSynchronized() || state2.CheckpointRevision() != 2 {
		t.Fatalf("state2 = %v, want synchronized revision 2", state2)
	}

	msgs, err := env.cache.ListMessages(ctx, inbox)
	if err != nil {
		t.Fatalf("ListMessages failed: %v", err)
	}
	if len(msgs) != 2 || msgs[0].ID() != newID || msgs[1].ID() != edgeID {
		t.Fatalf("msgs = %v, want [newest, at-cutoff]", msgs)
	}
	preview, hasPreview := msgs[1].Metadata().Preview().Get()
	if !hasPreview {
		t.Fatal("edge message missing preview")
	}
	if len([]rune(preview.Value())) != domainmail.MaxPreviewChars {
		t.Fatalf("preview rune len = %d, want %d", len([]rune(preview.Value())), domainmail.MaxPreviewChars)
	}
	if !strings.HasPrefix(preview.Value(), "Hello world ") {
		t.Fatalf("preview not normalized: %q", preview.Value()[:20])
	}
}

func TestFullResyncPreservesVisibilityUntilCompletionAndInvalidatesBodies(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	state0, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	idKeep := applicationtest.MessageID("keep")
	idDrop := applicationtest.MessageID("drop")
	idNew := applicationtest.MessageID("new")

	initialPage := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(idKeep, "Keep", cutoff.Add(time.Hour), domainmail.ReadStateUnread, "keep"),
			makeUpsert(idDrop, "Drop", cutoff.Add(2*time.Hour), domainmail.ReadStateRead, "drop"),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d1")),
	)
	state1, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state0, initialPage, cutoff.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("initial CommitMessageDeltaPage failed: %v", err)
	}
	if err := env.cache.StoreMessageContent(
		ctx,
		inbox,
		idKeep,
		contentOf(domainmail.NewMessageBody(domainmail.BodyTypeHTML, "<p>stale body</p>")),
	); err != nil {
		t.Fatalf("StoreMessageContent failed: %v", err)
	}

	resyncState, err := env.cache.BeginMessageFullResync(
		ctx,
		inbox,
		state1,
		domainmail.NewDeltaLink("https://example.test/reset-1"),
	)
	if err != nil {
		t.Fatalf("BeginMessageFullResync failed: %v", err)
	}
	if !resyncState.IsRebuilding() {
		t.Fatal("expected IsRebuilding() == true")
	}

	resyncPage1 := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(idKeep, "Keep Updated", cutoff.Add(time.Hour), domainmail.ReadStateRead, "keep2"),
			domainmail.NewRemovedChange(idDrop),
		},
		domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/reset-2")),
	)
	resyncState2, err := env.cache.CommitMessageDeltaPage(ctx, inbox, resyncState, resyncPage1, cutoff.Add(4*time.Hour))
	if err != nil {
		t.Fatalf("resync page1 failed: %v", err)
	}
	midMsgs, err := env.cache.ListMessages(ctx, inbox)
	if err != nil {
		t.Fatalf("ListMessages mid-resync failed: %v", err)
	}
	if len(midMsgs) != 2 {
		t.Fatalf("mid-resync messages = %d, want 2", len(midMsgs))
	}

	resyncPage2 := domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{
			makeUpsert(idNew, "Fresh", cutoff.Add(5*time.Hour), domainmail.ReadStateUnread, "fresh"),
		},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2")),
	)
	finalState, err := env.cache.CommitMessageDeltaPage(ctx, inbox, resyncState2, resyncPage2, cutoff.Add(6*time.Hour))
	if err != nil {
		t.Fatalf("resync page2 failed: %v", err)
	}
	if finalState.IsRebuilding() || !finalState.IsSynchronized() {
		t.Fatalf("finalState = %v, want synchronized and not rebuilding", finalState)
	}

	finalMsgs, err := env.cache.ListMessages(ctx, inbox)
	if err != nil {
		t.Fatalf("ListMessages after resync failed: %v", err)
	}
	if len(finalMsgs) != 2 || finalMsgs[0].ID() != idNew || finalMsgs[1].ID() != idKeep {
		t.Fatalf("finalMsgs = %v, want [idNew, idKeep]", finalMsgs)
	}

	cachedKeep, found, err := env.cache.ReadMessage(ctx, inbox, idKeep)
	if err != nil || !found {
		t.Fatalf("ReadMessage(idKeep) = (%v, %v), want found", found, err)
	}
	if cachedKeep.Content.IsSome() {
		t.Fatal("cached body survived replacement scan")
	}
}

func TestReplacementScanClearsContentStoredWhileItRuns(t *testing.T) {
	t.Parallel()
	for _, isDraft := range []bool{false, true} {
		t.Run(fmt.Sprintf("draft=%t", isDraft), func(t *testing.T) {
			t.Parallel()
			replacementScanClearsContentStoredWhileItRuns(t, isDraft)
		})
	}
}

func replacementScanClearsContentStoredWhileItRuns(t *testing.T, isDraft bool) {
	t.Helper()
	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	state0, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}
	id := applicationtest.MessageID("keep")
	state1, err := env.cache.CommitMessageDeltaPage(ctx, inbox, state0, domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{makeUpsert(id, "Keep", cutoff.Add(time.Hour), domainmail.ReadStateUnread, "keep")},
		domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d1")),
	), cutoff.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("initial CommitMessageDeltaPage failed: %v", err)
	}
	resync, err := env.cache.BeginMessageFullResync(ctx, inbox, state1, domainmail.NewDeltaLink("https://example.test/reset"))
	if err != nil {
		t.Fatalf("BeginMessageFullResync failed: %v", err)
	}
	scanning, err := env.cache.CommitMessageDeltaPage(ctx, inbox, resync, domainmail.NewDeltaPage(
		[]domainmail.DeltaChange{makeUpsert(id, "Keep", cutoff.Add(time.Hour), domainmail.ReadStateUnread, "keep")},
		domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/reset-2")),
	), cutoff.Add(3*time.Hour))
	if err != nil {
		t.Fatalf("first resync page failed: %v", err)
	}

	if _, err := env.accountDB.DB().ExecContext(ctx, `UPDATE mail_messages SET is_draft = ?1 WHERE message_id = ?2`, isDraft, id.Value()); err != nil {
		t.Fatalf("mark the draft flag: %v", err)
	}
	// The message is opened after the scan upserted it and before the scan ends.
	if err := env.cache.StoreMessageContent(ctx, inbox, id, recipientContent("opened mid-scan", untrustedRecipients())); err != nil {
		t.Fatalf("StoreMessageContent failed: %v", err)
	}
	if _, err := env.cache.CommitMessageDeltaPage(ctx, inbox, scanning, domainmail.NewDeltaPage(
		nil, domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/d2")),
	), cutoff.Add(4*time.Hour)); err != nil {
		t.Fatalf("final resync page failed: %v", err)
	}
	if body, recipients := env.rawRecipients(t, inbox, id.Value()); body != nil || recipients != nil {
		t.Fatalf("after the scan, body %v and recipients %v remain, want both cleared", body != nil, recipients != nil)
	}
}

func TestConcurrentDeltaCommitsSerializeCleanly(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	inbox := seedFolder(t, env, "inbox")
	cutoff := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	initialState, err := env.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		t.Fatalf("EnsureFolderSyncState failed: %v", err)
	}

	const workers = 6
	var wg sync.WaitGroup
	results := make(chan error, workers)
	start := make(chan struct{})

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			page := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{
					makeUpsert(
						applicationtest.MessageID(fmt.Sprintf("race-%d", idx)),
						fmt.Sprintf("Subject %d", idx),
						cutoff.Add(time.Duration(idx+1)*time.Minute),
						domainmail.ReadStateUnread,
						"body",
					),
				},
				domainmail.CompletedDeltaRound(domainmail.NewDeltaLink(fmt.Sprintf("https://example.test/d-%d", idx))),
			)
			_, err := env.cache.CommitMessageDeltaPage(ctx, inbox, initialState, page, cutoff.Add(time.Hour))
			results <- err
		}(i)
	}

	close(start)
	wg.Wait()
	close(results)

	var succeeded, stale int
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, appmail.ErrSyncStateChanged):
			stale++
		default:
			t.Fatalf("unexpected concurrent commit error: %v", err)
		}
	}
	if succeeded != 1 || stale != workers-1 {
		t.Fatalf("concurrent delta commits: succeeded=%d, stale=%d; want 1 and %d", succeeded, stale, workers-1)
	}
}
