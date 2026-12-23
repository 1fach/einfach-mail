package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
)

// unresolvedDelete leaves one message with an unknown permanent-delete outcome
// and returns its target.
func unresolvedDelete(t *testing.T, h *mailTestHarness, tt *ui.Tester) permanentDeleteTarget {
	t.Helper()
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	openConfirmation(t, h, tt)
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("may or may not have been deleted") }, "the unknown-outcome notice")
	if h.view.permanentDelete.unresolved == nil {
		t.Fatal("the unknown outcome was not remembered")
	}
	return *h.view.permanentDelete.unresolved
}

// A read that was already running when the user retried describes the earlier
// operation. Applying it would show a notice about a delete that a newer
// request has superseded.
func TestPermanentDeleteLateReconciliationAfterARetryShowsNoStaleNotice(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	target := unresolvedDelete(t, h, tt)

	h.view.commit(func() { h.view.permanentDelete.unresolved = nil })
	staleSeq := h.view.permanentDelete.beginReconciliation()
	// The user retries before the old cache read comes back.
	h.view.commit(h.view.permanentDelete.beginOperation)
	h.view.commit(func() { h.view.settlePermanentDeleteReconciliation(staleSeq, target, true, nil) })

	if h.view.permanentDelete.kept != nil {
		t.Fatal("a late cache read from before the retry set a not-deleted notice")
	}
}

func TestPermanentDeleteCurrentReconciliationStillShowsTheNotice(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	target := unresolvedDelete(t, h, tt)

	h.view.commit(func() { h.view.permanentDelete.unresolved = nil })
	seq := h.view.permanentDelete.beginReconciliation()
	h.view.commit(func() { h.view.settlePermanentDeleteReconciliation(seq, target, true, nil) })

	if h.view.permanentDelete.kept == nil {
		t.Fatal("the latest reconciliation must show that the message was not deleted")
	}
}

// A cache read that fails decides nothing: no notice, and the outcome stays
// unresolved so that the next completed sync asks again.
func TestPermanentDeleteReconciliationCacheErrorShowsNoNoticeAndRetriesOnTheNextSync(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	target := unresolvedDelete(t, h, tt)

	h.view.commit(func() { h.view.permanentDelete.unresolved = nil })
	seq := h.view.permanentDelete.beginReconciliation()
	h.view.commit(func() {
		h.view.settlePermanentDeleteReconciliation(seq, target, false, errors.New("synthetic cache failure"))
	})
	if h.view.permanentDelete.kept != nil {
		t.Fatal("an unreadable cache produced a verdict")
	}
	if got := h.view.permanentDelete.unresolved; got == nil || *got != target {
		t.Fatal("the outcome must stay unresolved so the next sync decides it")
	}

	if err := tt.Click("Sync mail"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("The message was not deleted") }, "the notice once the cache can be read")
}

func TestPermanentDeleteNotDeletedNoticeClearsWhenTheUserOpensThatFolderAgain(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	unresolvedDelete(t, h, tt)
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("The message was not deleted") }, "the notice")

	if err := tt.Click("Archive"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("The message was not deleted") {
		t.Fatal("the notice must follow the user to other folders")
	}
	if err := tt.Click("Deleted Items"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return !tt.HasText("The message was not deleted") }, "the notice to clear")
}

func TestPermanentDeleteNotDeletedNoticeClearsWhenAnotherDeleteStarts(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	unresolvedDelete(t, h, tt)
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("The message was not deleted") }, "the notice")

	h.provider.PermanentDeleteFn = func() error { return nil }
	if err := tt.Click("Alice <alice@example.test>. Synthetic m1"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for m1") }, "message opened")
	clickCommandBarAction(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("This cannot be undone.") }, "confirmation dialog")
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("PermanentDeleteMessage") == 2 }, "the retry")
	if tt.HasText("The message was not deleted") {
		t.Fatal("the earlier notice survived a new delete")
	}
}

// The same race through the real retry: a read begins, the user retries from
// the UI, and the read then returns.
func TestPermanentDeleteRetryFromTheUIDropsAnEarlierReconciliationRead(t *testing.T) {
	h := newMailTestHarness(t, fullCaps())
	tt := newTester(t, h.renderShell, 1600, 800)
	defer h.view.Close()
	target := unresolvedDelete(t, h, tt)

	h.view.commit(func() { h.view.permanentDelete.unresolved = nil })
	staleSeq := h.view.permanentDelete.beginReconciliation()
	h.view.commit(func() { h.view.permanentDelete.confirmOpen = false })
	h.provider.PermanentDeleteFn = func() error { return nil }
	if err := tt.Click("Sync mail"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Alice <alice@example.test>. Synthetic m1"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for m1") }, "message opened")
	clickCommandBarAction(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return tt.HasText("This cannot be undone.") }, "confirmation dialog")
	clickDialogButton(t, tt, permanentDeleteLabel)
	waitMailUntil(t, tt, func() bool { return h.provider.Count("PermanentDeleteMessage") == 2 }, "the retry")

	h.view.commit(func() { h.view.settlePermanentDeleteReconciliation(staleSeq, target, true, nil) })
	if h.view.permanentDelete.kept != nil {
		t.Fatal("a read that began before the retry set a notice after it")
	}
}
