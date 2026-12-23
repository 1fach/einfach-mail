package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	applicationtest "einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// A window's own state stays in its own readerPane. These tests start work in
// the reader window and look at which pane, and which window, it lands in.

// poppedAttachment is the reader window of message r1, which has one
// attachment. Saving it waits on gate.
type poppedAttachment struct {
	h     *popoutHarness
	w     *fakePopoutWindow
	att   domainmail.Attachment
	files *fakeUIAttachmentFiles
	gate  chan struct{}
}

const attachmentRow = "Bob <bob@example.test>. Original Topic"

func newPoppedAttachment(t *testing.T) *poppedAttachment {
	t.Helper()
	var first domainmail.Message
	h := newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first = makeMessageWithHasAttachments(h.inboxRef, "r1", "Original Topic", domainshared.Some(true), h.now.Add(-1))
		return first, domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")
	})
	attID := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	att := applicationtest.Must(domainmail.NewAttachment(attID, "report.pdf", "application/pdf", domainshared.Some(int64(4)), domainmail.AttachmentKindFile, false))
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{first.ID(): {att}}
	h.provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("%PDF")}
	files := newFakeUIAttachmentFiles()
	gate := make(chan struct{})
	files.saveChosen, files.chooseGate = true, gate
	files.setSavePath("/synthetic/report.pdf")
	h.view.opts.AttachmentFiles = files

	h.read(t, attachmentRow, "r1")
	waitMailUntil(t, h.tt, func() bool { return h.view.mainReader.detail.attachState == attachLoaded }, "the attachment list")
	click(t, h.tt, popOutLabel)
	return &poppedAttachment{h: h, w: h.host.only(), att: att, files: files, gate: gate}
}

func (p *poppedAttachment) startSave() {
	p.h.view.commit(func() { p.h.view.startSaveAttachment(p.h.view.popped, p.att) })
}

func TestLeavingTheReaderWindowMidSaveKeepsNavigationBlockedOnlyUntilTheSaveEnds(t *testing.T) {
	leave := map[string]func(t *testing.T, p *poppedAttachment){
		"dock back":    func(t *testing.T, p *poppedAttachment) { click(t, p.w.tester(), dockBackLabel) },
		"close window": func(t *testing.T, p *poppedAttachment) { p.h.view.commit(p.h.view.closePoppedReader) },
	}
	for name, leaveWindow := range leave {
		t.Run(name, func(t *testing.T) {
			p := newPoppedAttachment(t)
			h := p.h
			p.startSave()
			h.read(t, secondRow, "r2")
			if h.view.CanNavigateAway() {
				t.Fatal("CanNavigateAway() = true while the reader window saves an attachment")
			}

			leaveWindow(t, p)
			if h.view.popped != nil || !p.w.closed {
				t.Fatal("the reader window stayed open")
			}
			if h.view.CanNavigateAway() {
				t.Fatal("CanNavigateAway() = true while the save of a closed window still runs")
			}

			close(p.gate)
			waitMailUntil(t, h.tt, func() bool { return h.view.CanNavigateAway() }, "the save to end")
			if h.view.attachSavesInFlight != 0 {
				t.Fatalf("attachSavesInFlight = %d after the save ended", h.view.attachSavesInFlight)
			}
			if name != "dock back" {
				return
			}
			h.tt.Frame()
			if detail := h.view.mainReader.detail; detail.attachSaveActive || detail.attachSaveID != "" {
				t.Fatalf("the docked message kept its save lock: active=%v id=%q", detail.attachSaveActive, detail.attachSaveID)
			}
			if save, ok := h.tt.AccessByRole(ui.RoleButton, "Save…"); !ok || save.Disabled {
				t.Errorf("the docked message's Save… = %+v (found %v), want it enabled", save, ok)
			}
		})
	}
}

func TestASaveStartedInTheReaderWindowLocksOnlyThatPane(t *testing.T) {
	p := newPoppedAttachment(t)
	p.startSave()
	if !p.h.view.popped.detail.attachSaveActive || p.h.view.mainReader.detail.attachSaveActive {
		t.Fatalf("save lock: reader pane=%v main pane=%v, want only the reader pane",
			p.h.view.popped.detail.attachSaveActive, p.h.view.mainReader.detail.attachSaveActive)
	}
	close(p.gate)
	waitMailUntil(t, p.h.tt, func() bool { return p.h.view.CanNavigateAway() }, "the save to end")
}

func TestOpenConfirmationOfASavedAttachmentShowsInTheReaderWindow(t *testing.T) {
	p := newPoppedAttachment(t)
	close(p.gate)
	p.startSave()
	waitMailUntil(t, p.h.tt, func() bool {
		_, saved := p.h.view.popped.detail.savedAttachments["att-1"]
		return saved && p.h.view.CanNavigateAway()
	}, "the attachment to be saved")
	saved := p.h.view.popped.detail.savedAttachments["att-1"]

	p.h.view.commit(func() { p.h.view.askOpenSavedAttachment(p.h.view.popped, saved) })
	if !p.h.view.popped.confirmOpenAttach || p.h.view.mainReader.confirmOpenAttach {
		t.Fatalf("open confirmation: reader pane=%v main pane=%v, want only the reader pane",
			p.h.view.popped.confirmOpenAttach, p.h.view.mainReader.confirmOpenAttach)
	}
	wt := p.w.tester()
	wt.Frame()
	if !roleOf(wt, ui.RoleAlertDialog, "Open saved attachment?") {
		t.Errorf("the confirmation is not in the reader window; texts=%q", wt.Texts())
	}
	p.h.tt.Frame()
	if roleOf(p.h.tt, ui.RoleAlertDialog, "Open saved attachment?") {
		t.Error("the confirmation also opened in the main window")
	}
}

func TestAControlOfAClosedReaderWindowRunsNothing(t *testing.T) {
	h := newPopoutHarness(t)
	poppedReader(t, h)
	runs := 0
	control := h.view.actIn(h.view.popped, func() { runs++ })
	control()
	if runs != 1 {
		t.Fatalf("a control of the open window ran %d times, want 1", runs)
	}
	h.view.commit(h.view.closePoppedReader)
	control()
	if runs != 1 {
		t.Fatal("a control ran for a reader window that had closed")
	}
}

func TestLinksMenuOfTheReaderWindowIsItsOwn(t *testing.T) {
	h := newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		return first, domainmail.NewMessageBody(domainmail.BodyTypeHTML, `<p>Read <a href="https://site001.example.test/docs/page001">link 001</a></p>`)
	})
	w := poppedReader(t, h)
	wt := w.tester()
	wt.Frame()

	if err := wt.Click("Message links"); err != nil {
		t.Fatalf("open the Links menu of the reader window: %v", err)
	}
	if !h.view.popped.linksOpen.Peek() || h.view.mainReader.linksOpen.Peek() {
		t.Errorf("links menu: reader pane=%v main pane=%v, want only the reader pane",
			h.view.popped.linksOpen.Peek(), h.view.mainReader.linksOpen.Peek())
	}
	closeMenu(wt)
}

func TestCategoriesPickerOpensInTheReaderWindowThatAskedForIt(t *testing.T) {
	h := newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first := categorized(t, makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), "Urgent")
		return first, domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")
	})
	w := poppedReader(t, h)
	wt := w.tester()
	clickCommandBarAction(t, wt, "Categories…")
	if !h.view.categoryPicker.open || h.view.dialogPane != h.view.popped {
		t.Fatalf("category picker: open=%v in the reader window=%v", h.view.categoryPicker.open, h.view.dialogPane == h.view.popped)
	}
	if !roleOf(wt, ui.RoleButton, "Apply") {
		t.Errorf("the picker is not in the reader window; texts=%q", wt.Texts())
	}
	h.tt.Frame()
	if roleOf(h.tt, ui.RoleButton, "Apply") {
		t.Error("the picker also opened in the main window")
	}
}

func TestClosingTheReaderWindowTakesItsDialogWithIt(t *testing.T) {
	h := newPopoutHarness(t)
	h.seedAndOpen(t, h.tt, h.deletedRef, "Deleted Items", "d1")
	click(t, h.tt, popOutLabel)
	clickCommandBarAction(t, h.host.only().tester(), "Delete permanently")
	if !h.view.permanentDelete.confirmOpen || h.view.dialogPane != h.view.popped {
		t.Fatal("the confirmation did not open in the reader window")
	}

	h.view.commit(h.view.closePoppedReader)
	if h.view.permanentDelete.confirmOpen {
		t.Error("the confirmation outlived the window that asked for it")
	}
	if h.view.dialogPane != h.view.mainReader {
		t.Error("the dialogs still belong to a window that closed")
	}
}
