package mail

import (
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/ui/components"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
)

const composeToAddress = "claire@example.test"

// viewComposingTo starts a view for the harness's account that was asked to
// open a message to composeToAddress.
func (h *mailTestHarness) viewComposingTo(skipInitialLoad bool) *View {
	h.view.Close()
	clock := components.ClockAt(time.UTC, h.now)
	h.view = NewView(Options{
		Account:          h.account,
		Workflow:         h.workflow,
		Clock:            &clock,
		SkipInitialLoad:  skipInitialLoad,
		InitialComposeTo: composeToAddress,
	})
	return h.view
}

func sendlessCapabilities() domainaccount.Capabilities {
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState),
		domainaccount.ViewOnlyCalendarCapabilities(),
	)
}

func TestInitialComposeToOpensAtOnceWithoutALoad(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	view := h.viewComposingTo(true)
	t.Cleanup(view.Close)

	if view.composer == nil || !view.composer.open {
		t.Fatal("no composer opened for InitialComposeTo")
	}
	if got := view.composer.to.Peek(); got != composeToAddress {
		t.Errorf("To = %q, want %q", got, composeToAddress)
	}
	if view.composer.mode != composerNewMessage {
		t.Errorf("composer mode = %v, want a new message", view.composer.mode)
	}
	if view.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after it opened", view.pendingComposeTo)
	}
}

func TestInitialComposeToWaitsForTheFirstSyncToSettle(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	view := h.viewComposingTo(false)
	t.Cleanup(view.Close)

	if view.composer != nil {
		t.Fatal("the composer opened while the first load was still running")
	}
	if view.pendingComposeTo != composeToAddress {
		t.Fatalf("pendingComposeTo = %q while loading, want the address", view.pendingComposeTo)
	}

	tt := newTester(t, h.renderShell, 1280, 800)
	waitMailUntil(t, tt, func() bool { return view.syncStatus == syncUpToDate && !view.syncTaskActive }, "first sync")
	waitMailUntil(t, tt, func() bool { return view.composer != nil }, "composer for InitialComposeTo")
	if got := view.composer.to.Peek(); got != composeToAddress {
		t.Errorf("To = %q, want %q", got, composeToAddress)
	}
	if view.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after it opened", view.pendingComposeTo)
	}
	if !tt.HasText("New message") {
		t.Errorf("the inline composer is not shown; texts=%q", tt.Texts())
	}
}

func TestInitialComposeToOpensOnceAFailedSyncSettles(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.Hierarchy = func() (appmail.FolderHierarchySnapshot, error) {
		return appmail.FolderHierarchySnapshot{}, errors.New("provider unreachable")
	}
	view := h.viewComposingTo(false)
	t.Cleanup(view.Close)

	tt := newTester(t, h.renderShell, 1280, 800)
	waitMailUntil(t, tt, func() bool { return !view.syncStatus.isActive() && !view.syncTaskActive }, "settled sync")
	if view.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after the sync settled", view.pendingComposeTo)
	}
}

func TestInitialComposeToOpensWhenTheCacheReadFails(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.cache.Fail("ListFolders", errors.New("cache unreadable"))
	view := h.viewComposingTo(false)
	t.Cleanup(view.Close)

	tt := newTester(t, h.renderShell, 1280, 800)
	waitMailUntil(t, tt, func() bool { return view.listState == listFailed && !view.syncTaskActive }, "failed cache read")
	if view.composer == nil || !view.composer.open {
		t.Fatal("no composer opened once the cache read failed")
	}
	if got := view.composer.to.Peek(); got != composeToAddress {
		t.Errorf("To = %q, want %q", got, composeToAddress)
	}
	if view.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after it opened", view.pendingComposeTo)
	}
}

func TestInitialComposeToDoesNothingWithoutSendAccess(t *testing.T) {
	for name, skipLoad := range map[string]bool{"at once": true, "after the sync": false} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, sendlessCapabilities())
			view := h.viewComposingTo(skipLoad)
			t.Cleanup(view.Close)
			tt := newTester(t, h.renderShell, 1280, 800)
			if !skipLoad {
				waitMailUntil(t, tt, func() bool { return view.syncStatus == syncUpToDate && !view.syncTaskActive }, "first sync")
			}
			if view.composer != nil {
				t.Error("a composer opened for an account that cannot send")
			}
			if view.pendingComposeTo != "" {
				t.Errorf("pendingComposeTo = %q, want it dropped once settled", view.pendingComposeTo)
			}
		})
	}
}

func TestCloseDropsAPendingComposeTo(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	view := h.viewComposingTo(false)
	view.Close()
	if view.pendingComposeTo != "" {
		t.Errorf("pendingComposeTo = %q after Close", view.pendingComposeTo)
	}
}

// clearPendingSend stands in for the first load finding no send in doubt, which
// enables the composer's fields.
func clearPendingSend(v *View) {
	v.commit(func() { v.pendingSendLoaded, v.pendingSend, v.pendingSendErr = true, nil, nil })
}

func TestInitialComposeToFocusesSubjectBecauseToIsFilled(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	view := h.viewComposingTo(true)
	t.Cleanup(view.Close)

	clearPendingSend(view)
	tt := newTester(t, h.renderShell, 1280, 800)
	tt.Frame()
	if !tt.Focused("Subject") {
		t.Error("Subject is not focused for a message opened with a recipient")
	}
	if tt.Focused("To") {
		t.Error("To is focused though it was filled")
	}
}

func TestBlankNewMessageStillFocusesTo(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	h.view.commit(h.view.openNewComposer)
	clearPendingSend(h.view)
	tt.Frame()
	if !tt.Focused("To") {
		t.Error("To is not focused for a blank new message")
	}
	if tt.Focused("Subject") {
		t.Error("Subject is focused for a blank new message")
	}
}

func TestInitialComposeToTakesNoFocusFromACoveringModal(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	view := h.viewComposingTo(true)
	t.Cleanup(view.Close)
	view.opts.Covered = func() bool { return true }

	clearPendingSend(view)
	tt := newTester(t, h.renderShell, 1280, 800)
	tt.Frame()
	for _, field := range []string{"To", "Subject"} {
		if tt.Focused(field) {
			t.Errorf("%s took the focus from the modal that covers the composer", field)
		}
	}
}

func TestWhitespaceOnlyRecipientStillFocusesTo(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	h.view.commit(func() { h.view.openNewComposerTo("   ") })
	clearPendingSend(h.view)
	tt.Frame()
	if !tt.Focused("To") {
		t.Error("To is not focused though it holds only spaces")
	}
	if tt.Focused("Subject") {
		t.Error("Subject is focused though To holds only spaces")
	}
}

func TestPopOutFocusFollowsWhetherToIsFilled(t *testing.T) {
	for _, tc := range []struct {
		name         string
		clearTo      bool
		wantFocus    string
		wantNotFocus string
	}{
		{name: "To still filled", wantFocus: "Subject", wantNotFocus: "To"},
		{name: "To cleared first", clearTo: true, wantFocus: "To", wantNotFocus: "Subject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newPopoutHarness(t)
			h.view.commit(func() { h.view.openNewComposerTo(composeToAddress) })
			clearPendingSend(h.view)
			h.tt.Frame()
			if tc.clearTo {
				h.view.composer.to.Set("")
			}
			h.view.commit(h.view.popOutComposer)
			popout := h.host.only().tester()
			popout.Frame()
			if !popout.Focused(tc.wantFocus) {
				t.Errorf("%s is not focused in the pop-out", tc.wantFocus)
			}
			if popout.Focused(tc.wantNotFocus) {
				t.Errorf("%s is focused in the pop-out", tc.wantNotFocus)
			}

			click(t, popout, "Dock back")
			h.tt.Frame()
			if !h.tt.Focused(tc.wantFocus) {
				t.Errorf("%s is not focused after docking back", tc.wantFocus)
			}
			if h.tt.Focused(tc.wantNotFocus) {
				t.Errorf("%s is focused after docking back", tc.wantNotFocus)
			}
		})
	}
}

func TestSavedDraftWithToFilledStillFocusesTo(t *testing.T) {
	h := newPopoutHarness(t)
	draft := newOpenedDraft(t, h)
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
	clearPendingSend(h.view)
	h.tt.Frame()
	if got := h.view.composer.to.Peek(); got == "" {
		t.Fatal("the saved draft has no recipient, so the test proves nothing")
	}
	if !h.tt.Focused("To") {
		t.Error("To is not focused for a saved draft")
	}
	if h.tt.Focused("Subject") {
		t.Error("Subject is focused for a saved draft")
	}
}
