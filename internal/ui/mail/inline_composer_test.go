package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func openInline(t *testing.T, h *popoutHarness) *composerState {
	t.Helper()
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	return h.view.composer
}

func TestInlineComposerSitsInTheReadingPaneSlotNotInAModal(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	for _, want := range []string{"New message", "To", "Subject", "Discard", "Save draft", "Send", firstRow} {
		if !h.tt.HasText(want) {
			t.Errorf("the inline composer screen lacks %q; texts=%q", want, h.tt.Texts())
		}
	}
	composer, ok := h.tt.AccessByRole(ui.RoleGroup, "Composer")
	if !ok {
		t.Fatal("the composer is not a group named Composer")
	}
	row, _ := h.tt.Find(firstRow)
	if composer.Bounds.X < row.X+row.W-1 {
		t.Errorf("the composer at x=%v overlaps the list row ending at %v", composer.Bounds.X, row.X+row.W)
	}
	if roleOf(h.tt, ui.RoleDialog, "New message") {
		t.Error("the composer still opens as a dialog")
	}
	if !h.view.inlineComposerOpen() {
		t.Error("inlineComposerOpen is false for an open inline composer")
	}
}

func TestInlineComposerHeaderCarriesTheTitleAndPopOut(t *testing.T) {
	h := newPopoutHarness(t)
	openInline(t, h)
	title, ok := h.tt.AccessByRole(ui.RoleHeading, "New message")
	if !ok {
		t.Fatal("the composer title is not a heading")
	}
	pop, ok := h.tt.AccessByRole(ui.RoleButton, "Pop out")
	if !ok {
		t.Fatal("Pop out is missing with a pop-out host")
	}
	if pop.Bounds.X <= title.Bounds.X {
		t.Errorf("Pop out sits left of the title: %v vs %v", pop.Bounds, title.Bounds)
	}
	if pop.Bounds.Y < title.Bounds.Y-30 || pop.Bounds.Y > title.Bounds.Y+30 {
		t.Errorf("Pop out is not on the title's strip: %v vs %v", pop.Bounds, title.Bounds)
	}
}

func TestInlineComposerHasNoPopOutWithoutAHost(t *testing.T) {
	h := newPopoutHarness(t)
	h.view.opts.PopoutHost = nil
	openInline(t, h)
	if roleOf(h.tt, ui.RoleButton, "Pop out") {
		t.Fatal("Pop out shows without a window host")
	}
	h.view.commit(h.view.popOutComposer)
	if h.view.composerWindow != nil || len(h.host.windows) != 0 {
		t.Fatal("the composer popped out without a window host")
	}
}

func TestInlineComposerFillsTheCompactPaneWithTheSidebarToggle(t *testing.T) {
	h := newPopoutHarness(t)
	built := 0
	h.view.opts.BuildSidebarToggle = func() {
		built++
		ui.Button("Sidebar").Key("test-sidebar-toggle").Label("Sidebar toggle")
	}
	h.tt.Resize(640, 720)
	h.tt.Frame()
	h.view.commit(h.view.openNewComposer)
	h.tt.Frame()
	if !h.view.inlineComposerOpen() || !h.tt.HasText("New message") {
		t.Fatalf("the composer did not open in the compact pane; texts=%q", h.tt.Texts())
	}
	if built == 0 || !roleOf(h.tt, ui.RoleButton, "Sidebar toggle") {
		t.Error("the compact composer strip lacks the sidebar toggle")
	}
	if h.tt.HasText(firstRow) {
		t.Error("the list still shows beside a compact composer")
	}
}

func TestFooterNoteSaysWhatToChangeToSaveADraft(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	noNote := func() bool { return !h.tt.HasText(draftAttachmentsNote) }
	if !noNote() {
		t.Fatal("a draft note shows although Save draft is available")
	}
	openedComposer(t, h.mailTestHarness, h.tt)
	if !noNote() {
		t.Fatalf("a draft note shows with no file attached; texts=%q", h.tt.Texts())
	}
	if save, ok := h.tt.AccessByRole(ui.RoleButton, "Save draft"); !ok || save.Disabled {
		t.Errorf("Save draft: found=%v disabled=%v", ok, save.Disabled)
	}
	h.view.commit(func() {
		cs.attachments = []SelectedLocalFile{{Path: "/synthetic/a.txt", Name: "a.txt", ContentType: "text/plain", Size: 1}}
	})
	h.tt.Frame()
	if noNote() {
		t.Fatalf("a file lacks the attachments note; texts=%q", h.tt.Texts())
	}
	h.view.commit(func() { cs.attachments = nil })
	h.tt.Frame()
	if !noNote() {
		t.Fatal("a draft note stayed after its cause went")
	}
}

func TestFooterDiscardLabelsFollowTheDraftBinding(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	if !roleOf(h.tt, ui.RoleButton, "Discard") {
		t.Fatal("an unbound composer lacks Discard")
	}
	if roleOf(h.tt, ui.RoleButton, "Discard draft") || roleOf(h.tt, ui.RoleButton, "Close") {
		t.Error("an unbound composer shows the bound draft's buttons")
	}

	h.view.commit(func() { cs.bindDraft(newOpenedDraft(t, h)) })
	h.tt.Frame()
	if !roleOf(h.tt, ui.RoleButton, "Discard draft") || !roleOf(h.tt, ui.RoleButton, "Close") {
		t.Fatalf("a bound composer lacks Discard draft and Close; texts=%q", h.tt.Texts())
	}
	if roleOf(h.tt, ui.RoleButton, "Discard") {
		t.Error("a bound composer still shows a plain Discard")
	}
	click(t, h.tt, "Close")
	if h.view.composer != nil {
		t.Fatal("Close did not close the bound composer")
	}
}

func TestClickingAListRowDoesNotReplaceTheInlineComposer(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	cs.subject.Set("Synthetic plan")
	cs.setBodyText("Synthetic body")
	h.tt.Frame()

	click(t, h.tt, secondRow)
	if !h.tt.Focused(secondRow) {
		t.Error("the clicked row does not have the focus")
	}
	if h.view.composer != cs || cs.subject.Peek() != "Synthetic plan" || cs.bodyText() != "Synthetic body" {
		t.Fatal("clicking a row destroyed or replaced the inline composer")
	}
	if !h.tt.HasText("New message") {
		t.Error("the composer left the reading pane")
	}
	if h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.messageID.Value() == "message-r2" {
		t.Error("a row opened a message under the composer")
	}

	click(t, h.tt, "Discard")
	h.read(t, secondRow, "r2")
}

func TestNoPathOpensAMessageUnderTheInlineComposer(t *testing.T) {
	h := newPopoutHarness(t)
	h.read(t, firstRow, "r1")
	cs := openInline(t, h)
	cs.subject.Set("Synthetic plan")
	h.tt.Frame()

	opened := func() string {
		if h.view.mainReader.detail.kind != detailOpened {
			return ""
		}
		return h.view.mainReader.detail.messageID.Value()
	}
	before := opened()
	t.Run("keyboard navigation", func(t *testing.T) {
		if err := h.tt.Click(firstRow); err != nil {
			t.Fatal(err)
		}
		h.tt.Key(0, ui.KeyDown)
		h.tt.Key(0, ui.KeyEnter)
		h.tt.Frame()
		if opened() != before || h.view.composer != cs {
			t.Fatalf("the keyboard opened %q under the composer", opened())
		}
	})
	t.Run("direct open", func(t *testing.T) {
		h.view.commit(func() { h.view.openMessage(h.view.listMessages()[1].ID()) })
		h.tt.Frame()
		if opened() != before || h.view.composer != cs {
			t.Fatalf("openMessage replaced the reading pane with %q", opened())
		}
	})
	t.Run("row menu", func(t *testing.T) {
		click(t, h.tt, "Subject")
		h.tt.Key(0, ui.KeyEnd)
		// By its place: RightClick by name refuses a row that opens no menu.
		row, ok := h.tt.Find(secondRow)
		if !ok {
			t.Fatal("the second row is not shown")
		}
		h.tt.RightClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		h.tt.Frame()
		if menu := shownMenu(h.tt); len(menu) != 0 {
			t.Errorf("a row menu opened over the inline composer: %q", menu)
			closeMenu(h.tt)
		}
		if !h.tt.Focused("Subject") {
			t.Error("right-clicking a row took the focus from Subject")
		}
		h.tt.Type(" two")
		if got, want := cs.subject.Peek(), "Synthetic plan two"; got != want {
			t.Errorf("subject = %q, want %q", got, want)
		}
	})
	t.Run("row menu after the composer closes", func(t *testing.T) {
		h.view.commit(h.view.closeComposer)
		h.tt.Frame()
		if err := h.tt.RightClick(secondRow); err != nil {
			t.Fatal(err)
		}
		if len(shownMenu(h.tt)) == 0 {
			t.Error("the row menu did not come back")
		}
	})
}

func TestOpeningAnotherComposerKeepsTheDraftBeingWritten(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	cs.subject.Set("Synthetic plan")
	h.view.commit(h.view.openNewComposer)
	h.view.commit(func() { h.view.openReplyComposer(h.view.mainReader) })
	h.view.commit(func() { h.view.openReplyAllComposer(h.view.mainReader) })
	h.view.commit(func() { h.view.openForwardComposer(h.view.mainReader) })
	if h.view.composer != cs || cs.subject.Peek() != "Synthetic plan" || cs.mode != composerNewMessage {
		t.Fatal("a second composer replaced the draft being written")
	}
}

func TestDiscardDraftConfirmationRendersInTheMainWindowWhileInline(t *testing.T) {
	h := newPopoutHarness(t)
	cs := openInline(t, h)
	h.view.commit(func() { cs.bindDraft(newOpenedDraft(t, h)) })
	h.tt.Frame()
	click(t, h.tt, "Discard draft")
	if !cs.confirmDiscard {
		t.Fatalf("Discard draft did not ask; texts=%q", h.tt.Texts())
	}
	if !roleOf(h.tt, ui.RoleAlertDialog, "Discard this draft?") && !roleOf(h.tt, ui.RoleDialog, "Discard this draft?") {
		t.Errorf("the confirmation is not in the main window; texts=%q", h.tt.Texts())
	}
}
