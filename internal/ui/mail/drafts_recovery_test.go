package mail

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// unknownPlanCreate leaves the create of the "Plan" draft unknown, saves any
// other draft as "second", and finds "Plan" as "found" on Check Drafts.
func unknownPlanCreate(t *testing.T, h *mailTestHarness) {
	t.Helper()
	h.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, content domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		if content.Subject() == "Plan" {
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
		}
		return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("second"), "v1", content), nil
	}
	h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("found"), "v1",
			draftContent(t, []string{"bob@example.test"}, "Plan", "Body")), nil
	}
}

func saveUnknownPlan(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil && !h.view.composer.inFlight }, "creation marker shown")
}

func checkDrafts(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("Check Drafts"); err != nil {
		t.Fatalf("check drafts: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil && !h.view.draftBusy }, "marker resolved")
}

// Check Drafts binds a found draft only to the message whose save was unknown.
// Bound to another message, the next save would overwrite the old draft.
func TestCheckDraftsLeavesAnotherMessageUnbound(t *testing.T) {
	for name, before := range map[string]func(t *testing.T, h *mailTestHarness, tt *ui.Tester){
		"the unknown save's message was closed": func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
			saveUnknownPlan(t, h, tt)
			h.view.commit(h.view.closeComposer)
			tt.Frame()
		},
		"the app restarted": func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
			waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker loaded")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newMailTestHarness(t, draftCapabilities())
			unknownPlanCreate(t, h)
			if name == "the app restarted" {
				h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
					h.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Plan"), h.now))
			}
			tt := startDraftTester(t, h)
			before(t, h, tt)

			openNewComposerWith(t, tt, "cy@example.test", "Lunch", "Other text")
			cs := h.view.composer
			checkDrafts(t, h, tt)
			if cs.bound || h.view.composer != cs || cs.status != composerEditing {
				t.Fatalf("the open message changed: bound=%v status=%v", cs.bound, cs.status)
			}
			if h.view.draftNotice.msg != "The draft was found in Drafts. Sync mail to list it." {
				t.Fatalf("notice = %q, want the found notice", h.view.draftNotice.msg)
			}

			creates := len(h.provider.CreatedDrafts())
			if err := tt.Click("Save draft"); err != nil {
				t.Fatalf("save draft: %v", err)
			}
			waitMailUntil(t, tt, func() bool { return cs.bound && !cs.inFlight }, "new draft saved")
			if got := len(h.provider.DraftUpdates()); got != 0 {
				t.Fatalf("updates = %d, want none: the found draft must not be overwritten", got)
			}
			created := h.provider.CreatedDrafts()
			if len(created) != creates+1 || created[len(created)-1].Subject() != "Lunch" {
				t.Fatal("the other message must be saved as a new draft")
			}
		})
	}
}

func TestCheckDraftsNotCreatedLeavesAnotherMessageAlone(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	unknownPlanCreate(t, h)
	h.provider.RecoverDraftFn = nil
	tt := startDraftTester(t, h)
	saveUnknownPlan(t, h, tt)
	h.view.commit(h.view.closeComposer)
	tt.Frame()
	openNewComposerWith(t, tt, "cy@example.test", "Lunch", "Other text")

	checkDrafts(t, h, tt)
	if got := h.view.composer.status; got != composerEditing {
		t.Fatalf("status = %v, want the other message left editing", got)
	}
	if h.view.draftNotice.msg != "No draft was created. You can save it again." {
		t.Fatalf("notice = %q, want the not-created notice", h.view.draftNotice.msg)
	}
}

func TestCheckDraftsWithNoMessageOpenOpensTheFoundDraft(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	unknownPlanCreate(t, h)
	h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
		h.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Plan"), h.now))
	tt := startDraftTester(t, h)
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker loaded")

	checkDrafts(t, h, tt)
	cs := h.view.composer
	if cs == nil || !cs.bound || cs.draft.MessageID() != applicationtest.MessageID("found") || cs.subject.Get() != "Plan" {
		t.Fatal("the found draft must open bound to its message")
	}
}

// The message that made the save stays the same through a pop-out, docking
// back and edits, so Check Drafts still binds it and the next save updates
// the found draft with the edits.
func TestCheckDraftsBindsTheMessageThatMadeTheSaveAfterItMoved(t *testing.T) {
	h := newPopoutHarness(t)
	unknownPlanCreate(t, h.mailTestHarness)
	saveUnknownPlan(t, h.mailTestHarness, h.tt)
	cs := h.view.composer

	h.view.commit(h.view.popOutComposer)
	waitMailUntil(t, h.tt, func() bool { return h.view.composerWindow != nil }, "composer popped out")
	cs.setBodyText("Body edited")
	h.view.commit(h.view.recoverPendingDraft)
	waitMailUntil(t, h.tt, func() bool { return h.view.pendingDraft == nil && !h.view.draftBusy }, "marker resolved")
	if !cs.bound || cs.draft.MessageID() != applicationtest.MessageID("found") {
		t.Fatal("the popped-out message that made the save must be bound to the found draft")
	}

	h.view.commit(h.view.dockComposer)
	h.tt.Frame()
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, h.tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !cs.inFlight }, "found draft updated")
	update := h.provider.DraftUpdates()[0]
	if update.Source().MessageID() != applicationtest.MessageID("found") || update.Updated().Body().PlainText() != "Body edited" {
		t.Fatal("the update must carry the edits to the found draft")
	}
}

// Only an unknown create of a new message records its marker. A marker from
// elsewhere is not this message's, even when a later save of it fails.
func TestOnlyAnUnknownCreateRecordsItsMarker(t *testing.T) {
	foundOther := func(t *testing.T, h *mailTestHarness) {
		h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
			return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("other"), "v9",
				draftContent(t, []string{"cy@example.test"}, "Other", "Other body")), nil
		}
	}
	t.Run("an unknown update of a saved draft", func(t *testing.T) {
		h := newMailTestHarness(t, draftCapabilities())
		seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
		h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Body")), nil
		}
		h.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
		}
		foundOther(t, h)
		h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
			h.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), h.now))
		tt := startDraftTester(t, h)
		waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker loaded")
		openDraftFromDrafts(t, h, tt, "Plan")
		if err := tt.Click("Edit draft"); err != nil {
			t.Fatalf("edit draft: %v", err)
		}
		waitMailUntil(t, tt, func() bool { return h.view.composer != nil && h.view.composer.bound }, "draft opened")
		cs := h.view.composer
		cs.subject.Set("Plan v2")
		h.view.commit(h.view.saveDraft)
		waitMailUntil(t, tt, func() bool { return !cs.inFlight && cs.status == composerDraftOutcomeUnknown }, "unknown update")

		checkDrafts(t, h, tt)
		if got := cs.draft.MessageID(); got != applicationtest.MessageID("d1") {
			t.Fatalf("composer draft = %q, want it to keep editing d1", got)
		}
	})
	t.Run("a create refused by a marker the page had not loaded", func(t *testing.T) {
		h := newMailTestHarness(t, draftCapabilities())
		foundOther(t, h)
		h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
			h.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), h.now))
		h.cache.Fail("LoadPendingDraftCreation", errors.New("synthetic cache failure"))
		tt := startDraftTester(t, h)
		openNewComposerWith(t, tt, "bob@example.test", "Lunch", "Body")
		h.cache.Fail("LoadPendingDraftCreation", nil)
		cs := h.view.composer
		h.view.commit(h.view.saveDraft)
		waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil && !cs.inFlight }, "marker found by the save")
		if len(h.provider.CreatedDrafts()) != 0 {
			t.Fatal("the save must be refused while a marker exists")
		}

		checkDrafts(t, h, tt)
		if cs.bound {
			t.Fatal("a marker this message did not leave must not bind it")
		}
	})
}

// Check Drafts matches the marker's operation, not just any recorded attempt.
func TestCheckDraftsMatchesTheAttemptsOperation(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	cs := h.view.composer
	cs.createAttempt = domainshared.Some(domainmail.NewDraftOperationID())
	found := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("found"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "Body"))
	h.view.commit(func() {
		h.view.finishRecovery(domainmail.NewDraftOperationID(),
			appmail.DraftRecovery{Kind: appmail.DraftRecoveryFound, Draft: appmail.EditableDraft{VersionedServerDraft: found}},
			newLoadedDraft(appmail.EditableDraft{VersionedServerDraft: found}), nil)
	})
	if cs.bound {
		t.Fatal("another operation's draft must not bind the message")
	}
}
