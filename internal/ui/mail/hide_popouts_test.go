package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// readerWindowOf pops the open message out and gives the window's tester.
func (h *hideHarness) readerWindow(t *testing.T) (*fakePopoutWindow, *ui.Tester) {
	t.Helper()
	h.read(t, firstRow, "r1")
	click(t, h.tt, "Pop out")
	win := h.host.only()
	return win, win.tester()
}

func TestAComposeActionOfAReaderWindowWhileMailIsHiddenOpensAComposeWindow(t *testing.T) {
	for _, tc := range []struct {
		button string
		mode   composerMode
	}{
		{"Reply", composerReply},
		{"Reply all", composerReplyAll},
		{"Forward", composerForward},
	} {
		t.Run(tc.button, func(t *testing.T) {
			h := newHideHarness(t, 0)
			_, wt := h.readerWindow(t)
			h.hide()

			click(t, wt, tc.button)
			waitMailUntil(t, h.tt, func() bool { return h.view.composer != nil && h.view.composerWindow != nil }, "the composer in a window")

			if h.view.composer.mode != tc.mode || len(h.host.open()) != 2 {
				t.Errorf("composer mode %v in %d windows", h.view.composer.mode, len(h.host.open()))
			}
		})
	}
}

func TestAComposerOpenInlineMovesToAWindowWhenAReaderWindowAsksForAnotherWhileHidden(t *testing.T) {
	h := newHideHarness(t, 0)
	_, wt := h.readerWindow(t)
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.subject.Set("Synthetic plan")
	h.hide()

	click(t, wt, "Reply")

	if h.view.composer != cs || h.view.composerWindow == nil || len(h.host.open()) != 2 {
		t.Fatalf("the open message is not in a window: same %v, window %v, windows %d",
			h.view.composer == cs, h.view.composerWindow != nil, len(h.host.open()))
	}
	if cs.subject.Peek() != "Synthetic plan" {
		t.Error("the message lost its text")
	}
}

func TestAComposeWindowComesToTheFrontWhenAReaderWindowAsksForAnotherMessage(t *testing.T) {
	h := newHideHarness(t, 0)
	_, wt := h.readerWindow(t)
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	click(t, h.tt, "Pop out")
	var compose *fakePopoutWindow
	for _, w := range h.host.open() {
		if w.opts.Title == "New message" {
			compose = w
		}
	}
	if compose == nil {
		t.Fatal("no compose window")
	}
	h.hide()
	before := compose.focused

	click(t, wt, "Forward")

	if compose.focused != before+1 || len(h.host.open()) != 2 {
		t.Errorf("window raised %d times, %d windows", compose.focused-before, len(h.host.open()))
	}
}

func TestDockBackIsOffWhileMailIsHiddenAndWorksAgainOnReturn(t *testing.T) {
	h := newHideHarness(t, 0)
	_, rt := h.readerWindow(t)
	openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
	h.view.composer.subject.Set("Synthetic plan")
	h.view.commit(h.view.popOutComposer)
	var compose *fakePopoutWindow
	for _, w := range h.host.open() {
		if w.opts.Title == "New message" {
			compose = w
		}
	}
	ct := compose.tester()
	disabled := func(tt *ui.Tester) bool {
		tt.Frame()
		pill, ok := tt.AccessByRole(ui.RoleButton, dockBackLabel)
		return ok && pill.Disabled
	}

	h.hide()
	if !disabled(ct) || !disabled(rt) {
		t.Fatal("Dock back is on in a window while Mail is hidden")
	}
	_ = ct.Click(dockBackLabel)
	_ = rt.Click(dockBackLabel)
	// A call that bypasses the disabled button changes nothing either.
	h.view.commit(h.view.dockComposer)
	h.view.commit(h.view.dockReader)
	if len(h.host.open()) != 2 || h.view.composerWindow == nil || h.view.popped == nil {
		t.Errorf("a window docked into the hidden pane: %d windows", len(h.host.open()))
	}

	h.show()
	if disabled(ct) || disabled(rt) {
		t.Error("Dock back stays off after Mail came back")
	}
}

func TestNoWriteResultOfAWindowIsHiddenInAToastWhileMailIsHidden(t *testing.T) {
	h := newHideHarness(t, 0)
	_, wt := h.readerWindow(t)
	h.hide()

	click(t, wt, "Mark as unread")
	waitMailUntil(t, h.tt, func() bool {
		wt.Frame()
		return h.view.readStateFeedback.message != ""
	}, "the result of the write")
	if h.view.pendingToast != nil || h.view.readStateFeedback.announced {
		t.Fatal("a toast was queued for a window nobody sees")
	}
	message := h.view.readStateFeedback.message
	if !wt.HasText(message) {
		t.Errorf("the window does not show the result: %q", wt.Texts())
	}

	h.show()
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(message) }, "the toast of the return")
}

func TestADraftAskedForInTheMainPaneDoesNotOpenOnceMailIsHidden(t *testing.T) {
	h := newHideHarness(t, 0)
	seedDraftMessage(h.mailTestHarness, "d1", "Plan", domainshared.Some(true))
	gate := make(chan struct{})
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		<-gate
		content := draftContent(t, []string{"bob@example.test"}, "Plan", "")
		return applicationtest.ServerDraft(h.accountID, id, "v1", content), nil
	}
	h.view.commit(h.view.Refresh)
	waitMailUntil(t, h.tt, func() bool { return !h.view.syncTaskActive }, "the sync")
	openDraftFromDrafts(t, h.mailTestHarness, h.tt, "Plan")
	click(t, h.tt, "Edit draft")
	h.hide()
	close(gate)
	waitMailUntil(t, h.tt, func() bool { return !h.view.draftBusy }, "the draft to load")
	if h.view.composer != nil || len(h.host.open()) != 0 {
		t.Fatalf("a draft opened for nobody: composer %v, windows %d", h.view.composer != nil, len(h.host.open()))
	}
}
