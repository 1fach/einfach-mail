package mail

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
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

func TestFailedComposeWindowOpenStaysInTheReaderThatAsked(t *testing.T) {
	for _, withDraft := range []bool{false, true} {
		name := "new reply"
		if withDraft {
			name = "existing inline message"
		}
		t.Run(name, func(t *testing.T) {
			h := newHideHarness(t, 0)
			_, reader := h.readerWindow(t)
			if withDraft {
				openComposer(t, h.mailTestHarness, h.tt, "New mail", composerNewMessage)
				h.view.composer.subject.Set("Synthetic plan")
			}
			h.hide()
			h.host.err = errSyntheticWindow
			click(t, reader, "Reply")
			if !roleOf(reader, ui.RoleAlert, openWindowFailed) || len(h.host.open()) != 1 {
				t.Fatal("the reader did not report the failed compose window")
			}
			h.show()
			if h.tt.HasText(openWindowFailed) || h.view.HasUnsavedComposer() != withDraft || h.tt.HasText("Send") != withDraft {
				t.Fatal("the failure was repeated in Mail or changed the existing message")
			}
		})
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

// classifiedHarness is a hidden-Mail harness whose Inbox has Focused and Other
// mail, with the Focused message open in the main reader and in a window.
func classifiedHarness(t *testing.T) (*hideHarness, *ui.Tester) {
	t.Helper()
	h := newHideHarnessWith(t, 0, popoutCapabilitiesWith(domainaccount.MailActionSetInferenceClassification))
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	body := domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for f1"))
	h.cache.SeedMessage(classified(makeTestMessage(h.inboxRef, "f1", "Alice", "alice@example.test", "Budget review", "Preview",
		h.now.Add(-time.Hour), domainmail.ReadStateRead, none), domainmail.InferenceClassificationFocused), body)
	h.cache.SeedMessage(classified(makeTestMessage(h.inboxRef, "o1", "Carol", "carol@example.test", "Weekly digest", "Preview",
		h.now.Add(-3*time.Hour), domainmail.ReadStateRead, none), domainmail.InferenceClassificationOther), body)
	h.view.commit(h.view.Refresh)
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(focusedRow) && !h.view.syncTaskActive }, "the classified mail")
	h.read(t, focusedRow, "f1")
	click(t, h.tt, "Pop out")
	return h, h.host.only().tester()
}

func (h *hideHarness) rejectTheRule(err error) {
	h.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
		return 0, err
	}
}

func TestARuleFailureFromAReaderWindowStaysInThatWindowWhetherOrNotMailIsHidden(t *testing.T) {
	const failed = "Moved to Other, but the rule for future messages was not saved."
	for name, hidden := range map[string]bool{"mail shown": false, "mail hidden": true} {
		t.Run(name, func(t *testing.T) {
			h, wt := classifiedHarness(t)
			h.rejectTheRule(errors.New("rule rejected"))
			if hidden {
				h.hide()
			}

			click(t, wt, "More")
			if err := chooseMenuItem(wt, "Always move to Other"); err != nil {
				t.Fatalf("choose Always move to Other: %v", err)
			}
			waitMailUntil(t, h.tt, func() bool { wt.Frame(); return wt.HasText(failed) }, "the failure in the window")

			if h.view.mainReader.detail.kind == detailClassificationCompleted {
				t.Fatal("the failure went into the completion card of the main reader")
			}
			if hidden {
				// The return itself keeps the notice. The sync it starts clears it, as
				// a sync does with Mail on screen.
				h.view.Show("")
				if h.view.classificationFeedback.message != failed {
					t.Errorf("the failure is gone after the return: %+v", h.view.classificationFeedback)
				}
			}
		})
	}
}

func TestAMoveThatStartedInTheMainReaderStillShowsItsCardWhileMailIsShown(t *testing.T) {
	h, _ := classifiedHarness(t)
	h.rejectTheRule(errors.New("rule rejected"))
	h.view.commit(func() { h.view.mainReader.reset(messageDetailState{kind: detailLoading}) })
	h.read(t, focusedRow, "f1")

	h.view.commit(func() {
		h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, true)
	})
	waitMailUntil(t, h.tt, func() bool { return h.view.mainReader.detail.kind == detailClassificationCompleted }, "the card")
	if !h.tt.HasText("Moved to Other, but the rule for future messages was not saved.") {
		t.Errorf("the card does not say it: %q", h.tt.Texts())
	}
}

func TestAMoveStartedInTheMainReaderThatEndsWhileMailIsHiddenLeavesNoCard(t *testing.T) {
	h, _ := classifiedHarness(t)
	gate := make(chan struct{})
	h.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
		<-gate
		return 0, errors.New("rule rejected")
	}
	h.view.commit(func() {
		h.view.updateSelectedInferenceClassification(h.view.mainReader, domainmail.InferenceClassificationOther, true)
	})
	h.hide()
	close(gate)
	const failed = "Moved to Other, but the rule for future messages was not saved."
	waitMailUntil(t, h.tt, func() bool { return h.view.classificationFeedback.message == failed }, "the failure kept as a notice")
	if h.view.mainReader.detail.kind == detailClassificationCompleted {
		t.Fatal("the failure went into a card nobody sees")
	}
}
