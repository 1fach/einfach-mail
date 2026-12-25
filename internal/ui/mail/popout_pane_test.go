package mail

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	applicationtest "einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// A window's own state stays in its own readerPane. These tests start work in
// the reader window and look at which pane, and which window, it lands in.

// poppedAttachment is message r1, which has one attachment, in the main
// window until pop is called and then in the reader window. Saving it waits on
// gate.
type poppedAttachment struct {
	h     *popoutHarness
	w     *fakePopoutWindow
	att   domainmail.Attachment
	files *fakeUIAttachmentFiles
	gate  chan struct{}
}

const attachmentRow = "Bob <bob@example.test>. Original Topic"

func newOpenAttachment(t *testing.T) *poppedAttachment {
	t.Helper()
	var first domainmail.Message
	h := newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first = makeMessageWithHasAttachments(h.inboxRef, "r1", "Original Topic", domainshared.Some(true), h.now.Add(-1))
		return first, domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")
	})
	attID := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	data := []byte("%PDF-1.7")
	att := applicationtest.Must(domainmail.NewAttachment(attID, "report.pdf", "application/pdf", domainshared.Some(int64(len(data))), domainmail.AttachmentKindFile, false))
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{first.ID(): {att}}
	h.provider.AttachmentBytesByID = map[string][]byte{"att-1": data}
	files := newFakeUIAttachmentFiles()
	gate := make(chan struct{})
	files.saveChosen, files.chooseGate = true, gate
	files.setSavePath("/synthetic/report.pdf")
	h.view.opts.AttachmentFiles = files

	h.read(t, attachmentRow, "r1")
	waitMailUntil(t, h.tt, func() bool { return h.view.mainReader.detail.attachState == attachLoaded }, "the attachment list")
	return &poppedAttachment{h: h, att: att, files: files, gate: gate}
}

func (p *poppedAttachment) pop(t *testing.T) {
	t.Helper()
	click(t, p.h.tt, popOutLabel)
	p.w = p.h.host.only()
}

func newPoppedAttachment(t *testing.T) *poppedAttachment {
	t.Helper()
	p := newOpenAttachment(t)
	p.pop(t)
	return p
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
			if save, ok := attachmentMenuItem(t, h.tt, "report.pdf", "Save as…"); !ok || save.Disabled {
				t.Errorf("the docked message's Save as… = %+v (found %v), want it enabled", save, ok)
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

func TestReaderWindowReportsAttachmentSaveFailuresWhereTheyStarted(t *testing.T) {
	for _, stage := range []string{"choose", "download", "write", "reader closed"} {
		t.Run(stage, func(t *testing.T) {
			p := newPoppedAttachment(t)
			h, reader := p.h, p.w.tester()
			errUnavailable := errors.New("synthetic attachment failure")
			want := "Could not choose a save location for the attachment."
			switch stage {
			case "choose", "reader closed":
				p.files.saveErr = errUnavailable
			case "download":
				h.view.Hide()
				h.provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
					return nil, errUnavailable
				}
				want = attachmentDownloadErrorMessage(errUnavailable)
			case "write":
				p.files.writeErr = errUnavailable
				want = "Could not save the attachment file safely to the chosen location."
			}
			chooseAttachmentMenuItem(t, reader, "report.pdf", "Save as…")
			if stage == "reader closed" {
				p.w.userClose()
			}
			close(p.gate)
			waitMailUntil(t, h.tt, h.view.CanNavigateAway, "the failed save")
			if stage != "reader closed" {
				reader.Frame()
				if !roleOf(reader, ui.RoleAlert, want) {
					t.Fatalf("the reader did not show %q", want)
				}
			}
			if stage == "download" {
				h.view.Show("")
			}
			h.tt.Frame()
			if h.tt.HasText(want) {
				t.Error("the reader's failure appeared in the main window")
			}
		})
	}
}

func TestReaderReportsFailedSystemOpenInItsOwnNotice(t *testing.T) {
	p := newPoppedAttachment(t)
	h, reader := p.h, p.w.tester()
	p.files.openErr = errors.New("synthetic open failure")
	close(p.gate)
	chooseAttachmentMenuItem(t, reader, "report.pdf", "Save as…")
	waitMailUntil(t, h.tt, h.view.CanNavigateAway, "the completed save")
	chooseAttachmentMenuItem(t, reader, "report.pdf", "Open…")
	click(t, reader, "Open")
	const want = "Could not open the saved attachment with the system application."
	waitMailUntil(t, reader, func() bool { return roleOf(reader, ui.RoleAlert, want) }, "the open failure")
	h.tt.Frame()
	if h.tt.HasText(want) {
		t.Error("the open failure also showed in the main window")
	}
}

func TestReaderReportsFailedViewerPopOutInTheOverlay(t *testing.T) {
	p := newPoppedAttachment(t)
	h, reader := p.h, p.w.tester()
	openViewerOn(t, reader, "report.pdf")
	h.host.err = errSyntheticWindow
	click(t, reader, "Pop out")
	overlay, ok := reader.AccessNamed("Attachment preview")
	if !ok {
		t.Fatal("the attachment preview closed")
	}
	notice, ok := reader.AccessByRole(ui.RoleAlert, openWindowFailed)
	if !ok || !overlay.Bounds.Contains(ui.Point{X: notice.Bounds.X + 1, Y: notice.Bounds.Y + 1}) {
		t.Fatal("the preview did not report the window failure inside its overlay")
	}
	h.tt.Frame()
	if h.tt.HasText(openWindowFailed) {
		t.Error("the failure also showed in the main window")
	}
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

// messageDialogOpeners are the four ways to open a dialog about the message a
// pane shows. They share one dialogPane.
func messageDialogOpeners(h *popoutHarness) map[string]func(pane *readerPane) {
	return map[string]func(pane *readerPane){
		"Move…": func(pane *readerPane) { h.view.openMessagePicker(pane, false) },
		"Copy…": func(pane *readerPane) { h.view.openMessagePicker(pane, true) },
		"Categories…": func(pane *readerPane) {
			id, _ := pane.selectedMessageID()
			h.view.openCategoryPicker(pane, id)
		},
		"Delete permanently": func(pane *readerPane) { h.view.askPermanentDelete(pane) },
	}
}

func (h *popoutHarness) closeMessageDialogs() {
	h.view.commit(func() {
		h.view.messagePicker.open = false
		h.view.categoryPicker.open = false
		h.view.permanentDelete.confirmOpen = false
		h.view.dialogPane = h.view.mainReader
	})
}

// twoDeletedMessages pops out d1 and opens d2 in the main window. Both are in
// Deleted Items.
func twoDeletedMessages(t *testing.T) *popoutHarness {
	t.Helper()
	h := newPopoutHarness(t)
	for _, id := range []string{"d1", "d2"} {
		m := categorized(t, makeTestMessage(h.deletedRef, id, "Alice", "alice@example.test", "Synthetic "+id, "Preview", h.now.Add(-time.Hour),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]()), "Urgent")
		h.cache.SeedMessage(m, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id)))
	}
	h.waitSynced(t, h.tt)
	click(t, h.tt, "Deleted Items")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Synthetic d1") && h.tt.HasText("Synthetic d2") }, "Deleted Items to list")
	h.read(t, "Alice <alice@example.test>. Synthetic d1", "d1")
	click(t, h.tt, popOutLabel)
	h.read(t, "Alice <alice@example.test>. Synthetic d2", "d2")
	return h
}

func TestEveryMessageDialogOpensInTheWindowThatAsksWhenNoneIsOpen(t *testing.T) {
	h := twoDeletedMessages(t)
	for name, open := range messageDialogOpeners(h) {
		for paneName, pane := range map[string]*readerPane{"main": h.view.mainReader, "reader": h.view.popped} {
			h.view.commit(func() { open(pane) })
			if !h.view.messageDialogOpen() || h.view.dialogPane != pane {
				t.Errorf("%s from the %s window: open=%v in that window=%v", name, paneName, h.view.messageDialogOpen(), h.view.dialogPane == pane)
			}
			h.closeMessageDialogs()
		}
	}
}

func TestADialogOfOneWindowStaysWhenTheOtherWindowAsksForAnother(t *testing.T) {
	for _, tc := range []struct {
		name         string
		owner, asker func(h *popoutHarness) *readerPane
		ownerMessage string
	}{
		{"reader window then main window", func(h *popoutHarness) *readerPane { return h.view.popped }, func(h *popoutHarness) *readerPane { return h.view.mainReader }, "message-d1"},
		{"main window then reader window", func(h *popoutHarness) *readerPane { return h.view.mainReader }, func(h *popoutHarness) *readerPane { return h.view.popped }, "message-d2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := twoDeletedMessages(t)
			owner, asker := tc.owner(h), tc.asker(h)
			h.view.commit(func() { h.view.askPermanentDelete(owner) })
			if !h.view.permanentDelete.confirmOpen || h.view.dialogPane != owner {
				t.Fatal("setup: the confirmation did not open in its own window")
			}
			for name, open := range messageDialogOpeners(h) {
				h.view.commit(func() { open(asker) })
				if h.view.dialogPane != owner {
					t.Errorf("%s from the other window took the dialogs away from their window", name)
				}
				if got := h.view.permanentDelete.target.messageID.Value(); got != tc.ownerMessage || !h.view.permanentDelete.confirmOpen {
					t.Errorf("%s from the other window changed the confirmation: target=%q open=%v", name, got, h.view.permanentDelete.confirmOpen)
				}
				if h.view.messagePicker.open || h.view.categoryPicker.open {
					t.Errorf("%s from the other window opened a second dialog", name)
				}
			}
			h.tt.Frame()
			h.host.only().tester().Frame()
			inMain := roleOf(h.tt, ui.RoleAlertDialog, "Delete this message permanently?")
			inReader := roleOf(h.host.only().tester(), ui.RoleAlertDialog, "Delete this message permanently?")
			if inMain != (owner == h.view.mainReader) || inReader != (owner == h.view.popped) {
				t.Errorf("confirmation shown in main window=%v reader window=%v, want it only in the owner's window", inMain, inReader)
			}
		})
	}
}

func TestEverySaveEndReleasesTheNavigationLock(t *testing.T) {
	signIn := errors.Join(errors.New("rejected"), appshared.ErrSignInRequired)
	for name, fail := range map[string]func(p *poppedAttachment){
		"picker error":   func(p *poppedAttachment) { p.files.saveErr = errors.New("picker failed") },
		"picker cancel":  func(p *poppedAttachment) { p.files.saveChosen = false },
		"write error":    func(p *poppedAttachment) { p.files.writeErr = errors.New("disk full") },
		"saved":          func(p *poppedAttachment) {},
		"download error": func(p *poppedAttachment) { p.h.provider.AttachmentBytesByID = nil },
		"sign-in error": func(p *poppedAttachment) {
			p.h.provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
				return nil, signIn
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPoppedAttachment(t)
			fail(p)
			p.startSave()
			if p.h.view.CanNavigateAway() {
				t.Fatal("CanNavigateAway() = true while the save runs")
			}
			close(p.gate)
			waitMailUntil(t, p.h.tt, func() bool {
				return p.h.view.CanNavigateAway() && !p.h.view.popped.detail.attachSaveActive
			}, "the save to end")
			// A second decrement would arrive after the first one.
			for range 20 {
				p.h.tt.Frame()
				time.Sleep(2 * time.Millisecond)
			}
			if got := p.h.view.attachSavesInFlight; got != 0 {
				t.Errorf("attachSavesInFlight = %d after the save ended", got)
			}
			if !p.h.view.CanNavigateAway() {
				t.Error("CanNavigateAway() = false after the save ended")
			}
		})
	}
}

func TestPoppingOutDuringAMainWindowSaveLeavesTheReaderWindowUnlocked(t *testing.T) {
	p := newOpenAttachment(t)
	p.h.view.commit(func() { p.h.view.startSaveAttachment(p.h.view.mainReader, p.att) })
	if !p.h.view.mainReader.detail.attachSaveActive {
		t.Fatal("setup: the save did not start in the main window")
	}
	p.pop(t)

	popped := p.h.view.popped.detail
	if popped.attachSaveActive || popped.attachSaveID != "" {
		t.Fatalf("the reader window copied the save lock: active=%v id=%q", popped.attachSaveActive, popped.attachSaveID)
	}
	wt := p.w.tester()
	wt.Frame()
	if save, ok := attachmentMenuItem(t, wt, "report.pdf", "Save as…"); !ok || save.Disabled {
		t.Errorf("the reader window's Save as… = %+v (found %v), want it enabled", save, ok)
	}
	close(p.gate)
	waitMailUntil(t, p.h.tt, func() bool { return p.h.view.CanNavigateAway() }, "the save to end")
}

func TestDockBackIsNotBlockedWhenTheReadingPaneAlreadyShowsThatMessage(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	click(t, h.tt, "Sent Items")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.sentRef && h.view.listState == listReady
	}, "Sent Items to load")
	// A search hit from another folder shows its message in the reading pane
	// while the list keeps the folder that was selected.
	h.view.commit(func() {
		h.view.mainReader.detail = h.view.popped.detail
		h.view.messageUpdateActive = true
	})

	if action := h.view.readerWindowAction(h.view.popped); action == nil || action.Disabled {
		t.Fatalf("Dock back action = %+v, want it enabled when no folder switch is needed", action)
	}
	h.view.commit(h.view.dockReader)
	if !w.closed || h.view.popped != nil {
		t.Fatal("Dock back stayed blocked although the reading pane already shows the message")
	}
}
