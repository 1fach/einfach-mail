package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

func syntheticSignature(t *testing.T, text string) domainmail.Signature {
	t.Helper()
	return applicationtest.Must(domainmail.ParseSignature(text))
}

func TestSignatureSaveAndLoadStayOffTheProvider(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	loaded, err := f.workflow.LoadSignature(ctx)
	if err != nil || !loaded.IsEmpty() {
		t.Fatalf("LoadSignature() on a fresh account = (%v, %v), want empty", loaded.IsEmpty(), err)
	}

	want := syntheticSignature(t, "Synthetic Sender\nExample Org")
	if err := f.workflow.SaveSignature(ctx, want); err != nil {
		t.Fatalf("SaveSignature() failed: %v", err)
	}
	got, err := f.workflow.LoadSignature(ctx)
	if err != nil || got.Text() != want.Text() {
		t.Fatalf("LoadSignature() = (%q, %v), want %q", got.Text(), err, want.Text())
	}
	if calls := f.provider.Calls(); len(calls) != 0 {
		t.Fatalf("signature storage called the provider: %v", calls)
	}
}

func TestSignatureSaveEmptyClearsIt(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()

	if err := f.workflow.SaveSignature(ctx, syntheticSignature(t, "Synthetic Sender")); err != nil {
		t.Fatalf("SaveSignature() failed: %v", err)
	}
	if err := f.workflow.SaveSignature(ctx, domainmail.Signature{}); err != nil {
		t.Fatalf("SaveSignature(empty) failed: %v", err)
	}
	got, err := f.workflow.LoadSignature(ctx)
	if err != nil || !got.IsEmpty() {
		t.Fatalf("LoadSignature() after clearing = (%q, %v), want empty", got.Text(), err)
	}
}

func TestSignatureCacheFailuresSurface(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	ctx := context.Background()
	f.cache.Fail("SaveSignature", appshared.ErrCacheUnavailable)
	f.cache.Fail("LoadSignature", appshared.ErrCacheUnavailable)

	if err := f.workflow.SaveSignature(ctx, syntheticSignature(t, "Synthetic Sender")); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("SaveSignature() error = %v, want ErrCacheUnavailable", err)
	}
	if _, err := f.workflow.LoadSignature(ctx); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("LoadSignature() error = %v, want ErrCacheUnavailable", err)
	}
}
