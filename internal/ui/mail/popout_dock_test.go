package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	applicationtest "einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestDockBackToAnotherFolderWaitsForAMailChange(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	click(t, h.tt, "Sent Items")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.sentRef && h.view.listState == listReady
	}, "Sent Items to load")
	wt := w.tester()
	h.view.commit(func() { h.view.messageUpdateActive = true })
	wt.Frame()

	if pill, ok := wt.AccessByRole(ui.RoleButton, dockBackLabel); !ok || !pill.Disabled {
		t.Fatalf("Dock back = %+v (found %v), want it disabled while a mail change runs", pill, ok)
	}
	if action := h.view.readerWindowAction(h.view.popped); action == nil || action.Tooltip != "Wait for the current mail change to finish." {
		t.Fatalf("Dock back action = %+v, want the wait tooltip", action)
	}
	_ = wt.Click(dockBackLabel)
	h.view.commit(h.view.dockReader)
	if w.closed || h.view.popped == nil {
		t.Fatal("docking closed the reader window while a mail change blocked the folder switch")
	}
	if h.view.mainReader.detail.kind != detailEmpty || h.view.dockRestore != nil {
		t.Fatalf("a blocked dock changed the reading pane: kind=%v restore=%v", h.view.mainReader.detail.kind, h.view.dockRestore != nil)
	}

	h.view.commit(func() { h.view.messageUpdateActive = false })
	wt.Frame()
	click(t, wt, dockBackLabel)
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.inboxRef &&
			h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.messageID.Value() == "message-r1"
	}, "the message to open in its own folder")
	if !w.closed || h.view.popped != nil {
		t.Fatal("Dock back left the reader window open once the mail change finished")
	}
}

func TestDockBackWithinTheSameFolderIsNotBlockedByAMailChange(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	h.view.commit(func() { h.view.messageUpdateActive = true })

	if action := h.view.readerWindowAction(h.view.popped); action == nil || action.Disabled {
		t.Fatalf("Dock back action = %+v, want it enabled in the message's own folder", action)
	}
	h.view.commit(h.view.dockReader)
	if !w.closed || h.view.popped != nil {
		t.Fatal("Dock back stayed blocked although no folder switch is needed")
	}
}

func TestSelectingAnotherFolderClearsAPendingDockRestore(t *testing.T) {
	h := newPopoutHarness(t)
	poppedReader(t, h)
	click(t, h.tt, "Sent Items")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.sentRef && h.view.listState == listReady
	}, "Sent Items to load")
	h.view.commit(func() {
		restore := h.view.popped.detail
		h.view.dockRestore = &restore
	})

	h.view.commit(func() { h.view.selectFolder(h.deletedRef) })
	if h.view.dockRestore != nil {
		t.Fatal("selecting another folder left the dock restore pending")
	}
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.deletedRef && h.view.listState == listReady
	}, "Deleted Items to load")
	if h.view.mainReader.detail.kind != detailEmpty {
		t.Fatalf("the old message opened in an unrelated folder: kind=%v", h.view.mainReader.detail.kind)
	}
}

func TestLeavingTheReaderWindowMidSaveKeepsNavigationBlockedOnlyUntilTheSaveEnds(t *testing.T) {
	leave := map[string]func(t *testing.T, h *popoutHarness, w *fakePopoutWindow){
		"dock back":    func(t *testing.T, h *popoutHarness, w *fakePopoutWindow) { click(t, w.tester(), dockBackLabel) },
		"close window": func(t *testing.T, h *popoutHarness, w *fakePopoutWindow) { h.view.commit(h.view.closePoppedReader) },
	}
	for name, leaveWindow := range leave {
		t.Run(name, func(t *testing.T) {
			var first domainmail.Message
			h := newPopoutHarnessWith(t, func(h *mailTestHarness) domainmail.Message {
				first = makeMessageWithHasAttachments(h.inboxRef, "r1", "Original Topic", domainshared.Some(true), h.now.Add(-1))
				return first
			})
			attID := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
			att := applicationtest.Must(domainmail.NewAttachment(attID, "report.pdf", "application/pdf", domainshared.Some(int64(4)), domainmail.AttachmentKindFile, false))
			h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{first.ID(): {att}}
			h.provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("%PDF")}
			gate := make(chan struct{})
			files := newFakeUIAttachmentFiles()
			files.saveChosen, files.chooseGate = true, gate
			files.setSavePath("/synthetic/report.pdf")
			h.view.opts.AttachmentFiles = files

			h.read(t, "Bob <bob@example.test>. Original Topic", "r1")
			waitMailUntil(t, h.tt, func() bool { return h.view.mainReader.detail.attachState == attachLoaded }, "the attachment list")
			click(t, h.tt, popOutLabel)
			w := h.host.only()
			h.view.commit(func() { h.view.startSaveAttachment(h.view.popped, att) })
			h.read(t, secondRow, "r2")
			if h.view.CanNavigateAway() {
				t.Fatal("CanNavigateAway() = true while the reader window saves an attachment")
			}

			leaveWindow(t, h, w)
			if h.view.popped != nil || !w.closed {
				t.Fatal("the reader window stayed open")
			}
			if h.view.CanNavigateAway() {
				t.Fatal("CanNavigateAway() = true while the save of a closed window still runs")
			}

			close(gate)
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
