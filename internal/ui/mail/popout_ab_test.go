package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// The tests here pop message A (r1) out and leave message B (r2) open in the
// main window. A write started from the reader window finishes on the main
// pane, and none of its completions may touch B.

func popoutAB(t *testing.T, h *popoutHarness) *fakePopoutWindow {
	t.Helper()
	w := poppedReader(t, h)
	h.read(t, secondRow, "r2")
	return w
}

func requireMainKeepsB(t *testing.T, h *popoutHarness) {
	t.Helper()
	h.tt.Frame()
	if h.view.mainReader.detail.kind != detailOpened || h.view.mainReader.detail.messageID.Value() != "message-r2" || !h.tt.HasText("Hello second") {
		t.Fatalf("the main pane lost message B: detail kind %d; texts=%q", h.view.mainReader.detail.kind, h.tt.Texts())
	}
}

func TestArchiveFromTheReaderWindowLeavesTheOtherMessageInTheMainPane(t *testing.T) {
	h := newPopoutHarness(t)
	var moved []string
	h.provider.MoveFn = func(id domainshared.MessageID) (domainshared.MessageID, error) {
		moved = append(moved, id.Value())
		return id, nil
	}
	w := popoutAB(t, h)
	clickCommandBarAction(t, w.tester(), "Archive")
	waitMailUntil(t, h.tt, func() bool { return w.closed }, "the reader window to close")
	if len(moved) != 1 || moved[0] != "message-r1" {
		t.Fatalf("moved %v, want only message A", moved)
	}
	requireMainKeepsB(t, h)
}

func TestMarkAsUnreadFromTheReaderWindowChangesOnlyItsOwnMessage(t *testing.T) {
	h := newPopoutHarness(t)
	w := popoutAB(t, h)
	messageA, messageB := h.view.popped.msgID, h.view.mainReader.detail.messageID
	clickCommandBarAction(t, w.tester(), "Mark as unread")
	waitMailUntil(t, h.tt, h.view.CanNavigateAway, "the update to finish")
	if state, ok := h.view.cachedReadState(messageA); !ok || state != domainmail.ReadStateUnread {
		t.Errorf("message A read state = %v (cached %v), want unread", state, ok)
	}
	if state, ok := h.view.cachedReadState(messageB); !ok || state != domainmail.ReadStateRead {
		t.Errorf("message B read state = %v (cached %v), want it left read", state, ok)
	}
	requireMainKeepsB(t, h)
}

func TestJunkWithUnknownOutcomeFromTheReaderWindowLeavesTheMainPaneAlone(t *testing.T) {
	h := newPopoutHarness(t)
	h.provider.JunkFn = func(domainshared.MessageID) (domainshared.MessageID, error) {
		return domainshared.MessageID{}, appmail.ErrMoveOutcomeUnknown
	}
	w := popoutAB(t, h)
	clickCommandBarAction(t, w.tester(), "Mark as junk")
	waitMailUntil(t, h.tt, func() bool { return h.view.writeRecovery == recoveryMoveOutcomeUnknown }, "the recovery state")
	w.tester().Frame()
	requireMainKeepsB(t, h)
	if w.closed || h.view.popped == nil {
		t.Fatal("an unknown outcome closed the reader window")
	}
	if !w.tester().HasText("The message may have moved. Sync mail before trying again.") {
		t.Errorf("the reader window lost its recovery banner; texts=%q", w.tester().Texts())
	}
}

func TestPermanentDeleteWithUnknownOutcomeFromTheReaderWindowLeavesTheMainPaneAlone(t *testing.T) {
	h := newPopoutHarness(t)
	h.provider.PermanentDeleteFn = func() error { return appmail.ErrPermanentDeleteOutcomeUnknown }
	deleted := makeTestMessage(h.deletedRef, "d1", "Alice", "alice@example.test", "Synthetic d1", "Preview", h.now.Add(-1),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	other := makeTestMessage(h.deletedRef, "d2", "Bob", "bob@example.test", "Synthetic d2", "Preview", h.now.Add(-2),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(deleted, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for d1")))
	h.cache.SeedMessage(other, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for d2")))
	click(t, h.tt, "Deleted Items")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Synthetic d1") && h.tt.HasText("Synthetic d2") }, "the folder to list")
	if err := h.tt.Click("Alice <alice@example.test>. Synthetic d1"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Body for d1") }, "A opened")
	click(t, h.tt, "Pop out")
	w := h.host.only()
	if err := h.tt.Click("Bob <bob@example.test>. Synthetic d2"); err != nil {
		t.Fatal(err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("Body for d2") }, "B opened")

	wt := w.tester()
	clickCommandBarAction(t, wt, "Delete permanently")
	if !h.view.permanentDelete.confirmOpen {
		t.Fatalf("the confirmation did not open; texts=%q", wt.Texts())
	}
	click(t, wt, "Delete permanently")
	waitMailUntil(t, h.tt, func() bool { return h.view.writeRecovery == recoveryPermanentDeleteOutcomeUnknown }, "the recovery state")
	h.tt.Frame()
	if !h.tt.HasText("Body for d2") || h.view.mainReader.detail.kind != detailOpened {
		t.Fatalf("the main pane lost message B; texts=%q", h.tt.Texts())
	}
	if w.closed {
		t.Error("an unknown outcome closed the reader window")
	}
}

func TestConfirmedMoveNeedingASyncFromTheReaderWindowClosesItAndKeepsTheMainPane(t *testing.T) {
	h := newPopoutHarness(t)
	h.cache.Fail("MoveCachedMessage", errors.New("synthetic cache failure"))
	w := popoutAB(t, h)
	clickCommandBarAction(t, w.tester(), "Archive")
	waitMailUntil(t, h.tt, func() bool { return h.view.writeRecovery == recoveryMoveCacheNeedsSync }, "the cache recovery state")
	requireMainKeepsB(t, h)
	if !w.closed || h.view.popped != nil || !w.renderer.destroyed() {
		t.Fatalf("the server confirmed the move, yet the reader window stayed: closed=%v popped=%v", w.closed, h.view.popped != nil)
	}
	if h.view.writeRecovery != recoveryMoveCacheNeedsSync {
		t.Error("the recovery banner is gone")
	}
}

func TestMoveToOtherFromTheReaderWindowLeavesTheMainPaneAlone(t *testing.T) {
	for _, tc := range []struct {
		name     string
		override func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error)
	}{
		{name: "plain move"},
		{name: "always move with the rule not saved", override: func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
			return 0, errors.New("synthetic rule failure")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newClassificationHarness(t, fullCaps())
			host := &fakePopoutHost{t: t}
			h.view.opts.PopoutHost = host
			h.view.mainReader.renderer = &fakeHTMLRenderer{}
			if tc.override != nil {
				h.provider.SetSenderOverrideFn = tc.override
			}
			h.open(t, focusedRow, "message-f1")
			click(t, h.tt, "Pop out")
			w := host.only()
			h.open(t, unlabeledRow, "message-u1")

			label := "Move to Other"
			if tc.override != nil {
				label = "Always move to Other"
			}
			clickCommandBarAction(t, w.tester(), label)
			waitMailUntil(t, h.tt, func() bool {
				return !h.view.messageUpdateActive && h.provider.Count("SetMessageInferenceClassification") == 1
			}, "the move")
			h.tt.Frame()
			if h.view.mainReader.detail.kind != detailOpened || h.view.mainReader.detail.messageID.Value() != "message-u1" || !h.tt.HasText("Body for message-u1") {
				t.Fatalf("the main pane lost message B; detail kind %d; texts=%q", h.view.mainReader.detail.kind, h.tt.Texts())
			}
			if h.tt.HasText("Moved to Other") && !h.view.toastShowing {
				t.Error("the completion card replaced message B")
			}
			if w.closed {
				t.Error("the reader window closed although the move left the message readable")
			}
		})
	}
}

func TestDockBackAfterTheMainWindowChangedFolderReturnsToTheMessagesFolder(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	click(t, h.tt, "Sent Items")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.sentRef && h.view.listState == listReady
	}, "Sent Items to load")

	click(t, w.tester(), "Dock back")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.inboxRef &&
			h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.messageID.Value() == "message-r1"
	}, "the message to open in its own folder")
	if !w.closed || h.view.popped != nil {
		t.Fatal("Dock back left the reader window open")
	}
	h.tt.Frame()
	if !h.tt.HasText("Hello first") || h.tt.HasText(readerPoppedPlaceholder) {
		t.Errorf("the docked message is not shown; texts=%q", h.tt.Texts())
	}
	if h.view.dockRestore != nil {
		t.Error("the dock restore was left pending")
	}
	if cmd, ok := viewCommand(h.view, "Archive"); !ok || cmd.Disabled {
		t.Error("the docked message's commands are not enabled in its own folder")
	}
}

func TestAFolderSwitchOrSyncGateRedrawsTheReaderWindow(t *testing.T) {
	h := newPopoutHarness(t)
	w := poppedReader(t, h)
	wt := w.tester()
	archiveEnabled := func() bool {
		t.Helper()
		wt.Frame()
		info, ok := wt.AccessByRole(ui.RoleButton, "Archive")
		return ok && !info.Disabled
	}
	if !archiveEnabled() {
		t.Fatalf("Archive is not enabled in the reader window; buttons=%v", buttonNames(wt))
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = true })
	if archiveEnabled() {
		t.Error("a change of the folder sync gate does not reach the reader window")
	}
	h.view.commit(func() { h.view.folderWriteSyncReq = false })
	other := h.sentRef
	h.view.commit(func() { h.view.selectedFolder = &other })
	if archiveEnabled() {
		t.Error("a change of the selected folder does not reach the reader window")
	}
	h.view.commit(func() { h.view.selectedFolder = &h.inboxRef })
	if !archiveEnabled() {
		t.Error("the reader window stayed disabled in the message's own folder")
	}
	h.view.commit(func() { h.view.selectedFolder = nil })
	if archiveEnabled() {
		t.Error("clearing the selected folder does not reach the reader window")
	}
}

func TestPoppedReaderLoadsHTMLFromItsOwnFolderAfterTheMainWindowSwitches(t *testing.T) {
	h := newPopoutHarness(t)
	msg := makeTestMessage(h.inboxRef, "r3", "Carol", "carol@example.test", "Html Topic", "Preview", h.now,
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlViewTestBody)))
	h.refreshAndWait(t, h.tt)
	h.read(t, "Carol <carol@example.test>. Html Topic", "r3")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(textOnlyBlockedNotice) }, "the text-first HTML body")
	click(t, h.tt, "Pop out")
	w := h.host.only()

	click(t, h.tt, "Sent Items")
	waitMailUntil(t, h.tt, func() bool {
		return h.view.selectedFolder != nil && *h.view.selectedFolder == h.sentRef && h.view.listState == listReady
	}, "Sent Items to load")
	if *h.view.selectedFolder == msg.Folder() {
		t.Fatal("the main window did not leave the message's folder")
	}

	wt := w.tester()
	click(t, wt, "Load HTML")
	waitMailUntil(t, h.tt, func() bool {
		docs, _ := w.renderer.loads()
		return len(docs) == 1
	}, "the window's renderer to load")
	wt.Frame()
	if !roleOf(wt, ui.RoleButton, "Show text") {
		t.Errorf("the window did not switch to the HTML view; buttons=%v", buttonNames(wt))
	}
}

func TestPoppingOutAnHTMLMessageClearsTheMainRenderer(t *testing.T) {
	h := newPopoutHarness(t)
	msg := makeTestMessage(h.inboxRef, "r3", "Carol", "carol@example.test", "Html Topic", "Preview", h.now,
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlViewTestBody)))
	h.refreshAndWait(t, h.tt)
	h.read(t, "Carol <carol@example.test>. Html Topic", "r3")
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(textOnlyBlockedNotice) }, "the text-first HTML body")
	click(t, h.tt, "Load HTML")
	waitMailUntil(t, h.tt, func() bool { docs, _ := h.renderer.loads(); return len(docs) == 1 }, "the main renderer to load")
	before := h.renderer.clearCount()

	click(t, h.tt, "Pop out")
	if h.renderer.clearCount() <= before {
		t.Error("the main web view kept the document of the message that moved to its window")
	}
	if h.view.mainReader.detail.htmlState != htmlViewText {
		t.Errorf("the reading pane stayed on the HTML view: %d", h.view.mainReader.detail.htmlState)
	}
}
