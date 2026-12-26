package mail_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

func syntheticRecovery(t *testing.T, subject string) domainmail.ComposerRecovery {
	t.Helper()
	return applicationtest.Must(domainmail.NewComposerRecovery(domainmail.ComposerRecoveryInput{
		Kind:    domainmail.RecoveryNewMessage,
		To:      "ada@example.test",
		Subject: subject,
		Body:    "{}",
	}))
}

func TestComposerRecoveryStaysOffTheProviderAndTheWriteMarkers(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	if _, found, err := f.workflow.LoadComposerRecovery(ctx); err != nil || found {
		t.Fatalf("LoadComposerRecovery() on a fresh account = (found %v, %v), want none", found, err)
	}
	if err := f.workflow.KeepComposerRecovery(ctx, f.workflow.NextComposerRecoveryTicket(), syntheticRecovery(t, "first")); err != nil {
		t.Fatalf("KeepComposerRecovery() failed: %v", err)
	}
	got, found, err := f.workflow.LoadComposerRecovery(ctx)
	if err != nil || !found || got.Input().Subject != "first" {
		t.Fatalf("LoadComposerRecovery() = (found %v, %v), want the kept message", found, err)
	}
	if err := f.workflow.DropComposerRecovery(ctx, f.workflow.NextComposerRecoveryTicket()); err != nil {
		t.Fatalf("DropComposerRecovery() failed: %v", err)
	}
	if _, found, err := f.workflow.LoadComposerRecovery(ctx); err != nil || found {
		t.Fatalf("LoadComposerRecovery() after a drop = (found %v, %v), want none", found, err)
	}
	if calls := f.provider.Calls(); len(calls) != 0 {
		t.Fatalf("keeping a message called the provider: %v", calls)
	}
	if _, found, err := f.workflow.LoadPendingSend(ctx); err != nil || found {
		t.Fatalf("LoadPendingSend() = (found %v, %v), want no marker", found, err)
	}
	if _, found, err := f.workflow.LoadPendingDraftSave(ctx); err != nil || found {
		t.Fatalf("LoadPendingDraftSave() = (found %v, %v), want no marker", found, err)
	}
}

// A save that was asked before a clear can run after it, because each is a
// goroutine. The kept message must stay cleared.
func TestComposerRecoveryClearIsNotUndoneByAnEarlierSave(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	save := f.workflow.NextComposerRecoveryTicket()
	clear := f.workflow.NextComposerRecoveryTicket()
	if err := f.workflow.DropComposerRecovery(ctx, clear); err != nil {
		t.Fatalf("DropComposerRecovery() failed: %v", err)
	}
	if err := f.workflow.KeepComposerRecovery(ctx, save, syntheticRecovery(t, "late")); !errors.Is(err, appmail.ErrComposerRecoveryStale) {
		t.Fatalf("KeepComposerRecovery(earlier ticket) error = %v, want ErrComposerRecoveryStale", err)
	}
	if _, found := f.cache.ComposerRecovery(); found {
		t.Fatal("an earlier save brought back what a later clear removed")
	}
}

func TestComposerRecoveryLaterSaveReplacesAnEarlierOne(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	first := f.workflow.NextComposerRecoveryTicket()
	second := f.workflow.NextComposerRecoveryTicket()
	if err := f.workflow.KeepComposerRecovery(ctx, second, syntheticRecovery(t, "second")); err != nil {
		t.Fatalf("KeepComposerRecovery(second) failed: %v", err)
	}
	if err := f.workflow.KeepComposerRecovery(ctx, first, syntheticRecovery(t, "first")); !errors.Is(err, appmail.ErrComposerRecoveryStale) {
		t.Fatalf("KeepComposerRecovery(first) error = %v, want ErrComposerRecoveryStale", err)
	}
	if got, found := f.cache.ComposerRecovery(); !found || got.Input().Subject != "second" {
		t.Fatalf("kept message = (found %v), want the later save", found)
	}
}

// Every interleaving of a hundred goroutines ends on the write with the highest
// ticket.
func TestComposerRecoveryConcurrentWritesEndOnTheLatest(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	const writes = 100
	tickets := make([]uint64, writes)
	for i := range tickets {
		tickets[i] = f.workflow.NextComposerRecoveryTicket()
	}
	var wg sync.WaitGroup
	for i := writes - 1; i >= 0; i-- {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if i == writes-1 {
				_ = f.workflow.DropComposerRecovery(ctx, tickets[i])
				return
			}
			_ = f.workflow.KeepComposerRecovery(ctx, tickets[i], syntheticRecovery(t, "stale"))
		}()
	}
	wg.Wait()
	if _, found := f.cache.ComposerRecovery(); found {
		t.Fatal("a save older than the final clear was kept")
	}
}

func TestComposerRecoveryFailedWriteStillTakesItsTurn(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	older := f.workflow.NextComposerRecoveryTicket()
	newer := f.workflow.NextComposerRecoveryTicket()
	f.cache.Fail("SaveComposerRecovery", appshared.ErrCacheUnavailable)
	if err := f.workflow.KeepComposerRecovery(ctx, newer, syntheticRecovery(t, "newer")); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("KeepComposerRecovery() error = %v, want ErrCacheUnavailable", err)
	}
	f.cache.Fail("SaveComposerRecovery", nil)
	if err := f.workflow.KeepComposerRecovery(ctx, older, syntheticRecovery(t, "older")); !errors.Is(err, appmail.ErrComposerRecoveryStale) {
		t.Fatalf("KeepComposerRecovery(older) error = %v, want ErrComposerRecoveryStale", err)
	}
}
