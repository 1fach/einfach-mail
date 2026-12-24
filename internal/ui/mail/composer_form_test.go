package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func newComposerFormHarness(t *testing.T) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h, tt, _ := composerAttachmentHarness(t)
	return h, tt
}

func TestComposerBccRowStaysHiddenUntilRevealed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)

	if _, ok := tt.AccessByRole(ui.RoleTextField, "Bcc"); ok {
		t.Fatal("Bcc row shown on a fresh composer")
	}
	if err := tt.Click("Show Bcc"); err != nil {
		t.Fatalf("Bcc button: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Bcc"); !ok {
		t.Fatal("Bcc row not shown after pressing the Bcc button")
	}
	if _, ok := tt.Find("Show Bcc"); ok {
		t.Fatal("Bcc button stays after the row opened")
	}
	if !h.view.composer.bccShown {
		t.Fatal("the reveal is not remembered")
	}
}

func TestComposerBccRowShowsAtOnceWhenItHoldsAnAddress(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)

	h.view.composer.bcc.Set("hidden@example.test")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Bcc"); !ok {
		t.Fatal("a Bcc address must never sit in a hidden row")
	}
	// Clearing the address does not pull the row away under the user.
	h.view.commit(func() { h.view.composer.bccShown = true })
	h.view.composer.bcc.Set("")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Bcc"); !ok {
		t.Fatal("the row closed after it was cleared")
	}
}

func TestComposerShowsTheSenderEvenWithASingleAddress(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := newComposerFormHarness(t)
	if !tt.HasText("From") || !tt.HasText(primaryAddress) {
		t.Fatalf("sender row missing: %q", tt.Texts())
	}
}

func TestComposerEditorKeepsItsRowsReachableInAShortWindow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, _, _ := composerAttachmentHarness(t)
	short := newTester(t, h.renderShell, 1000, 420)
	h.view.commit(h.view.openNewComposer)
	short.Frame()
	for _, label := range []string{"To", "Subject"} {
		if _, ok := short.Find(label); !ok {
			t.Fatalf("no %q in a short window", label)
		}
	}
	if _, ok := short.AccessByRole(ui.RoleButton, "Send"); !ok {
		t.Fatal("Send is out of reach in a short window")
	}
}
