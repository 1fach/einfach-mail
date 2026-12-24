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
	_, tt := newComposerFormHarness(t)

	if _, ok := tt.AccessByRole(ui.RoleComboBox, "Bcc"); ok {
		t.Fatal("Bcc row shown on a fresh composer")
	}
	if err := tt.Click("Show Bcc"); err != nil {
		t.Fatalf("Bcc button: %v", err)
	}
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleComboBox, "Bcc"); !ok {
		t.Fatal("Bcc row not shown after pressing the Bcc button")
	}
	if _, ok := tt.Find("Show Bcc"); ok {
		t.Fatal("Bcc button stays after the row opened")
	}
}

func TestComposerBccRowShowsAtOnceWhenItHoldsAnAddress(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)

	h.view.composer.bcc.Set("hidden@example.test")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleComboBox, "Bcc"); !ok {
		t.Fatal("a Bcc address must never sit in a hidden row")
	}
	// Clearing the address does not pull the row away under the user.
	h.view.commit(func() { h.view.composer.bccShown = true })
	h.view.composer.bcc.Set("")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleComboBox, "Bcc"); !ok {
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

func TestComposerOversizedFileExplainsItselfWithNoChipToShow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files := composerAttachmentHarness(t)
	files.mu.Lock()
	files.picked = []SelectedLocalFile{{Path: "/tmp/big.bin", Name: "big.bin", ContentType: "application/octet-stream", Size: 26 * 1024 * 1024}}
	files.mu.Unlock()
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool { return !h.view.composer.attachPicking }, "picker settled")
	tt.Frame()
	if len(h.view.composer.attachments) != 0 || !tt.HasText("Attachments must be 25 MiB or smaller.") {
		t.Fatalf("attached %d, texts=%q", len(h.view.composer.attachments), tt.Texts())
	}
}

func TestComposerAttachmentChipRemovesItsFile(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := composerAttachmentHarness(t)
	h.view.commit(func() {
		h.view.composer.addPickedAttachments([]SelectedLocalFile{
			{Path: "/tmp/a.txt", Name: "a.txt", ContentType: "text/plain", Size: 1},
			{Path: "/tmp/b.txt", Name: "b.txt", ContentType: "text/plain", Size: 1},
		})
	})
	tt.Frame()
	if err := tt.Click("Remove a.txt"); err != nil {
		t.Fatalf("remove button: %v", err)
	}
	tt.Frame()
	got := h.view.composer.attachments
	if len(got) != 1 || got[0].Name != "b.txt" || tt.HasText("a.txt") {
		t.Fatalf("attachments after removing a.txt = %+v, texts=%q", got, tt.Texts())
	}
}

func TestComposerSaysSendingWithCcOrBccNeedsADraftOnlyWhenThereIsOne(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newComposerFormHarness(t)
	note := ccBccNote(true)
	if tt.HasText(note) {
		t.Fatal("the note shows with no Cc or Bcc")
	}
	for _, row := range []struct {
		name  string
		value func(*composerState) *ui.Signal[string]
	}{
		{"Cc", func(cs *composerState) *ui.Signal[string] { return cs.cc }},
		{"Bcc", func(cs *composerState) *ui.Signal[string] { return cs.bcc }},
	} {
		value := row.value(h.view.composer)
		value.Set("someone@example.test")
		tt.Frame()
		if !tt.HasText(note) {
			t.Fatalf("no %q with only a %s; texts=%q", note, row.name, tt.Texts())
		}
		value.Set("")
		tt.Frame()
		if tt.HasText(note) {
			t.Fatalf("the note stays after the %s was cleared", row.name)
		}
	}
}

func TestComposerEditorFillsTheRoomBelowTheForm(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := newComposerFormHarness(t)
	body, ok := tt.AccessByRole(ui.RoleTextField, "Plain-text message")
	if !ok {
		t.Fatal("no message field")
	}
	if body.Bounds.H < 400 {
		t.Fatalf("the message field is %v high in a 900 px window, want it to fill the room", body.Bounds.H)
	}
}

func TestComposerShowBccByKeyboardMovesTheFocusToTheBccField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt := newComposerFormHarness(t)
	if err := tt.Focus("Show Bcc"); err != nil {
		t.Fatalf("focus the button: %v", err)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.Focused("Bcc") {
		t.Fatal("the focus is not in the Bcc field after the button went")
	}
	if _, ok := tt.Find("Show Bcc"); ok {
		t.Fatal("the button stays")
	}
}
