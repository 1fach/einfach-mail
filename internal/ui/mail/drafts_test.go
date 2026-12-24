package mail

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func draftCapabilities() domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionSaveDraft)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func countCalls(h *mailTestHarness, method string) int {
	n := 0
	for _, call := range h.provider.Calls() {
		if call == method {
			n++
		}
	}
	return n
}

func mustRecipients(t *testing.T, addresses ...string) []domainmail.Recipient {
	t.Helper()
	out := make([]domainmail.Recipient, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, applicationtest.Must(domainmail.ParseRecipient(address)))
	}
	return out
}

func draftContent(t *testing.T, to []string, subject, body string) domainmail.DraftContent {
	t.Helper()
	return applicationtest.Must(domainmail.NewDraftContent(
		mustRecipients(t, to...), nil, nil, subject, domainmail.NewPlainTextBody(body), domainshared.None[domainmail.Recipient]()))
}

func seedDraftMessage(h *mailTestHarness, idName, subject string, isDraft domainshared.Option[bool]) domainmail.Message {
	msg := makeTestMessage(h.draftsRef, idName, "Ada Example", "ada@example.test", subject, "Preview",
		h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg = domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithIsDraft(isDraft))
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	return msg
}

func startDraftTester(t *testing.T, h *mailTestHarness) *ui.Tester {
	t.Helper()
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	return tt
}

func openNewComposerWith(t *testing.T, tt *ui.Tester, to, subject, body string) {
	t.Helper()
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if err := tt.Click("To"); err != nil {
		t.Fatalf("focus To: %v", err)
	}
	tt.Type(to)
	if err := tt.Click("Subject"); err != nil {
		t.Fatalf("focus Subject: %v", err)
	}
	tt.Type(subject)
	if err := tt.Click("Plain-text message"); err != nil {
		t.Fatalf("focus body: %v", err)
	}
	tt.Type(body)
}

func openDraftFromDrafts(t *testing.T, h *mailTestHarness, tt *ui.Tester, subject string) {
	t.Helper()
	if err := tt.Click("Drafts"); err != nil {
		t.Fatalf("open Drafts: %v", err)
	}
	label := "Ada Example <ada@example.test>. " + subject
	waitMailUntil(t, tt, func() bool { return tt.HasText(label) }, "draft row")
	if err := tt.Click(label); err != nil {
		t.Fatalf("select draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return readerHeadingShown(tt, subject) }, "draft reader")
}

func TestSaveDraftCreatesThenUpdatesTheSameDraft(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "First body")

	// Save draft keeps Cc and several recipients that a plain send refuses.
	h.view.composer.to.Set("bob@example.test, cy@example.test")
	h.view.composer.cc.Set("dee@example.test")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound && !h.view.composer.inFlight }, "draft created")
	if !tt.HasText("Draft saved on the server.") {
		t.Fatalf("missing saved status; texts=%q", tt.Texts())
	}
	created := h.provider.CreatedDrafts()
	if len(created) != 1 || len(created[0].To()) != 2 || len(created[0].Cc()) != 1 || created[0].Subject() != "Plan" {
		t.Fatalf("created drafts = %d, want one with two To and one Cc", len(created))
	}
	if _, pending := h.cache.PendingDraft(); pending {
		t.Fatal("creation marker must be cleared after a confirmed create")
	}
	if !tt.HasText("Edit draft") {
		t.Fatalf("bound composer must be titled Edit draft; texts=%q", tt.Texts())
	}

	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save unchanged: %v", err)
	}
	if !tt.HasText("The draft already matches the server. There is nothing to save.") || len(h.provider.DraftUpdates()) != 0 {
		t.Fatalf("unchanged save must not write; texts=%q", tt.Texts())
	}

	h.view.composer.subject.Set("Plan v2")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save edit: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !h.view.composer.inFlight }, "draft updated")
	update := h.provider.DraftUpdates()[0]
	if update.Source().MessageID() != applicationtest.MessageID("server-draft") || update.Updated().Subject() != "Plan v2" {
		t.Fatal("update must target the created draft with the edited subject")
	}
	if got := len(h.provider.CreatedDrafts()); got != 1 {
		t.Fatalf("creates = %d, want 1", got)
	}

	syncs := countCalls(h, "ListFolders")
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return countCalls(h, "ListFolders") > syncs }, "sync after closing")
}

func TestSaveDraftAllowsAnEmptyDraftButSendNeedsRecipientAndSubject(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "empty draft created")

	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send empty: %v", err)
	}
	if !tt.HasText("Enter at least one recipient.") || countCalls(h, "SendSavedDraft") != 0 {
		t.Fatalf("send of a recipient-less draft must be refused; texts=%q", tt.Texts())
	}

	h.view.composer.to.Set("bob@example.test")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send without subject: %v", err)
	}
	if !tt.HasText("Enter a subject.") || countCalls(h, "SendSavedDraft") != 0 {
		t.Fatalf("send without a subject must be refused; texts=%q", tt.Texts())
	}
}

func TestUncertainDraftCreateIsRecoveredWithoutDuplicates(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil && !h.view.composer.inFlight }, "creation marker shown")
	if _, pending := h.cache.PendingDraft(); !pending {
		t.Fatal("an uncertain create must keep its marker")
	}
	if !tt.HasText("Check Drafts") || !tt.HasText("Dismiss notice") {
		t.Fatalf("missing recovery actions; texts=%q", tt.Texts())
	}
	if h.view.canSaveDraft() {
		t.Fatal("Save draft must stay disabled while a creation is unresolved")
	}

	h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("found"), "v1",
			draftContent(t, []string{"bob@example.test"}, "Plan", "Body")), nil
	}
	if err := tt.Click("Check Drafts"); err != nil {
		t.Fatalf("check drafts: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil && h.view.composer.bound }, "draft recovered")
	if _, pending := h.cache.PendingDraft(); pending {
		t.Fatal("a found draft must clear the marker")
	}

	h.view.composer.subject.Set("Plan v2")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save after recovery: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 }, "update of the found draft")
	if got := h.provider.DraftUpdates()[0].Source().MessageID(); got != applicationtest.MessageID("found") {
		t.Fatalf("update targeted %q, want the recovered draft", got)
	}
	if got := len(h.provider.CreatedDrafts()); got != 1 {
		t.Fatalf("creates = %d, want exactly the one uncertain create", got)
	}
}

func TestUncertainDraftCreateNotFoundAllowsSavingAgain(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker shown")

	if err := tt.Click("Check Drafts"); err != nil {
		t.Fatalf("check drafts: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil && h.view.canSaveDraft() }, "marker cleared")
	if !tt.HasText("No draft was created on the server. You can save it again.") {
		t.Fatalf("missing not-created status; texts=%q", tt.Texts())
	}
}

func TestDismissingAnUncertainDraftCreateDropsTheMarkerOnly(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker shown")
	if err := tt.Click("Dismiss notice"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil }, "marker dismissed")
	if _, pending := h.cache.PendingDraft(); pending {
		t.Fatal("dismiss must drop the marker")
	}
	if countCalls(h, "RecoverServerDraftCreation") != 0 || len(h.provider.CreatedDrafts()) != 1 {
		t.Fatal("dismiss must send nothing to the server")
	}
}

func TestPendingDraftCreationBannerShowsAfterLoad(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
		h.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Plan"), h.now))
	tt := startDraftTester(t, h)
	waitMailUntil(t, tt, func() bool { return tt.HasText("Check Drafts") }, "banner after load")
	for _, text := range tt.Texts() {
		if strings.Contains(text, "Plan") && strings.Contains(text, "draft save") {
			t.Fatalf("banner must not name the subject: %q", text)
		}
	}
}

func TestDraftRowsAndReaderMarkDraftsAndOfferEditNotReply(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	seedDraftMessage(h, "n1", "Unknown", domainshared.None[bool]())
	tt := startDraftTester(t, h)
	openDraftFromDrafts(t, h, tt, "Plan")

	if !tt.HasText("Draft") {
		t.Fatalf("draft badge missing; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit draft"); !ok {
		t.Fatalf("Edit draft missing; texts=%q", tt.Texts())
	}
	for _, label := range []string{"Reply", "Reply all", "Forward"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, label); ok {
			t.Fatalf("%s must not be offered for a draft", label)
		}
	}

	if err := tt.Click("Ada Example <ada@example.test>. Unknown"); err != nil {
		t.Fatalf("select unknown: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return readerHeadingShown(tt, "Unknown") }, "reader")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit draft"); ok {
		t.Fatal("a message without a known draft flag must not offer Edit draft")
	}
}

func TestEditDraftLoadsFromServerAndRefusesNonEditable(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Server body")), nil
	}
	tt := startDraftTester(t, h)
	openDraftFromDrafts(t, h, tt, "Plan")

	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer opened")
	cs := h.view.composer
	if !cs.bound || cs.to.Peek() != "bob@example.test" || cs.subject.Peek() != "Plan" || cs.body.Peek() != "Server body" {
		t.Fatal("composer must hold the server draft's content")
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The provider refuses a draft with parts the app would lose: no composer opens.
	h.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftNotEditable
	}
	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit non-editable: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.draftNotice.visible() }, "refusal shown")
	if h.view.composer != nil {
		t.Fatal("no composer may open for a non-editable draft")
	}
	if !tt.HasText("This draft can't be edited here because it has attachments, rich formatting or other parts the app would lose. Open it in another mail app.") {
		t.Fatalf("missing refusal copy; texts=%q", tt.Texts())
	}
	if len(h.provider.DraftUpdates()) != 0 {
		t.Fatal("a refused load must write nothing")
	}
}

func TestDraftConflictOffersReload(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	loads := 0
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		loads++
		if loads == 1 {
			return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Mine")), nil
		}
		return applicationtest.ServerDraft(h.accountID, id, "v3", draftContent(t, []string{"bob@example.test"}, "Plan", "Theirs")), nil
	}
	h.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftChanged
	}
	tt := startDraftTester(t, h)
	openDraftFromDrafts(t, h, tt, "Plan")
	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer opened")

	h.view.composer.body.Set("Mine edited")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reload draft") }, "conflict banner")
	if h.view.canSaveDraft() {
		t.Fatal("saving must wait for a reload after a conflict")
	}

	h.provider.UpdateServerDraftFn = nil
	if err := tt.Click("Reload draft"); err != nil {
		t.Fatalf("reload: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftReloaded }, "reloaded")
	if h.view.composer.body.Peek() != "Theirs" || h.view.composer.draft.Version().Value() != "v3" {
		t.Fatal("reload must take the server's content and version")
	}
	h.view.composer.body.Set("Merged")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save after reload: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 2 }, "save after reload")
	if got := h.provider.DraftUpdates()[1].Source().Version().Value(); got != "v3" {
		t.Fatalf("second update used version %q, want v3", got)
	}
}

func TestDiscardDraftAsksFirstAndDiscardsOnce(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created")

	if err := tt.Click("Discard draft"); err != nil {
		t.Fatalf("ask discard: %v", err)
	}
	if !tt.HasText("Discard this draft?") {
		t.Fatalf("missing confirmation; texts=%q", tt.Texts())
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, "Plan") && strings.Contains(text, "Discard this draft") {
			t.Fatalf("dialog title must not name the subject: %q", text)
		}
	}
	if err := tt.Click("Keep editing"); err != nil {
		t.Fatalf("keep editing: %v", err)
	}
	if countCalls(h, "DiscardServerDraft") != 0 {
		t.Fatal("Keep editing must not discard")
	}

	if err := tt.Click("Discard draft"); err != nil {
		t.Fatalf("ask discard again: %v", err)
	}
	if err := tt.Click("Discard draft"); err != nil {
		t.Fatalf("confirm discard: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftDiscarded }, "discarded")
	if got := countCalls(h, "DiscardServerDraft"); got != 1 {
		t.Fatalf("discards = %d, want 1", got)
	}
	if h.view.canSaveDraft() || h.view.canComposerSend() {
		t.Fatal("a discarded draft must not be saved or sent")
	}
}

func TestDiscardDraftUnknownOutcomeIsNotRetried(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.DiscardServerDraftFn = func(domainshared.MessageID, domainmail.DraftVersion) error {
		return appmail.ErrDraftDiscardOutcomeUnknown
	}
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created")
	if err := tt.Click("Discard draft"); err != nil {
		t.Fatalf("ask discard: %v", err)
	}
	if err := tt.Click("Discard draft"); err != nil {
		t.Fatalf("confirm discard: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftOutcomeUnknown }, "unknown outcome")
	if h.view.canDiscardDraft() || h.view.canSaveDraft() {
		t.Fatal("no further draft write is offered after an uncertain discard")
	}
	if got := countCalls(h, "DiscardServerDraft"); got != 1 {
		t.Fatalf("discards = %d, want 1", got)
	}
}

func TestSendSavedDraftSavesEditsFirstAndStopsOnFailure(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created")

	h.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveRejected
	}
	h.view.composer.body.Set("Edited")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftFailed }, "save failure")
	if countCalls(h, "SendSavedDraft") != 0 {
		t.Fatal("a failed save must stop the send")
	}

	h.provider.UpdateServerDraftFn = nil
	var sentVersion string
	h.provider.SendSavedDraftFn = func(draft domainmail.VersionedServerDraft) error {
		sentVersion = draft.Version().Value()
		return nil
	}
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send again: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerAccepted }, "accepted")
	if got := countCalls(h, "SendSavedDraft"); got != 1 || sentVersion != "v2" {
		t.Fatalf("sends = %d at version %q, want 1 at v2", got, sentVersion)
	}
	if !tt.HasText("Message sent.") {
		t.Fatalf("missing accepted status; texts=%q", tt.Texts())
	}
}

func TestSendSavedDraftUncertainOutcomeNeedsResolution(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return appmail.ErrSendOutcomeUnknown }
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.pendingSend != nil && tt.HasText("I checked Drafts and Sent Items")
	}, "recovery banner")
	if kind := h.view.pendingSend.Target().Kind(); kind != domainmail.SendTargetSavedDraft {
		t.Fatalf("pending kind = %v, want saved draft", kind)
	}
	if h.view.canSaveDraft() || h.view.canComposerSend() {
		t.Fatal("no draft write or send may follow an uncertain send")
	}
	if got := countCalls(h, "SendSavedDraft"); got != 1 {
		t.Fatalf("sends = %d, want 1", got)
	}
	if err := tt.Click("I checked Drafts and Sent Items"); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingSend == nil }, "resolved")
}

func TestSendSavedDraftChangedOnServerOffersReload(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return appmail.ErrDraftChanged }
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reload draft") }, "conflict")
	if h.view.pendingSend != nil {
		t.Fatal("a definite refusal must leave no send marker")
	}
}

func TestPlainSendKeepsSingleRecipientRulesWhenDraftsAreSupported(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	h.view.composer.cc.Set("dee@example.test")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if !tt.HasText("Cc recipients are not supported for single-recipient send yet.") {
		t.Fatalf("plain send must keep refusing Cc; texts=%q", tt.Texts())
	}
	if countCalls(h, "SendMail") != 0 || len(h.provider.CreatedDrafts()) != 0 {
		t.Fatal("a refused send must write nothing")
	}
}

func TestDraftControlsAbsentWithoutSaveDraftCapability(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	tt := startDraftTester(t, h)
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Save draft"); ok {
		t.Fatal("Save draft must not appear without the capability")
	}
	if err := tt.Click("Discard"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	openDraftFromDrafts(t, h, tt, "Plan")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit draft"); ok {
		t.Fatal("Edit draft must not appear without the capability")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Reply"); ok {
		t.Fatal("a draft is never replied to")
	}
}

func TestDraftErrorMessagesNameNoPrivateValues(t *testing.T) {
	for _, err := range []error{
		appmail.ErrDraftNotEditable, appmail.ErrDraftSaveRejected, appmail.ErrDraftDiscardRejected,
		appmail.ErrDraftCreationAlreadyPending, errors.New("boom bob@example.test"),
		&appmail.PendingDraftResolutionRequiredError{},
		&appmail.RejectedDraftNeedsResolutionError{},
	} {
		if msg := draftErrorMessage(err, "generic"); msg == "" || strings.Contains(msg, "example.test") || strings.Contains(msg, "boom") {
			t.Fatalf("draftErrorMessage(%v) = %q", err, msg)
		}
	}
}

func TestDraftComposerActionsStayReachableAtLargeText(t *testing.T) {
	for _, scale := range []float32{1.5, 2} {
		h := newMailTestHarness(t, draftCapabilities())
		tt := newTester(t, h.renderShell, 800, 700, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
		h.waitSynced(t, tt)
		h.view.commit(h.view.openNewComposer)
		tt.Frame()
		h.view.composer.to.Set("bob@example.test")
		h.view.composer.subject.Set("Plan")
		h.view.composer.body.Set("Body")
		tt.Frame()
		if err := tt.Click("Save draft"); err != nil {
			t.Fatalf("scale %v: save draft: %v", scale, err)
		}
		waitMailUntil(t, tt, func() bool { return h.view.composer.bound }, "created at large text")
		for _, label := range []string{"Discard draft", "Close", "Save draft", "Send"} {
			if _, ok := tt.AccessByRole(ui.RoleButton, label); !ok {
				t.Fatalf("scale %v: button %q missing; texts=%q", scale, label, tt.Texts())
			}
		}
		h.view.Close()
	}
}

func TestDraftListRowSummaryMarksDrafts(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	draft := seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	other := seedDraftMessage(h, "n1", "Unknown", domainshared.None[bool]())
	clock := h.view.clock
	if s := summarizeMessageRow(draft, clock); !s.isDraft || !slices.Contains(strings.Split(s.accessibleDetails, ". "), draftBadgeLabel) {
		t.Fatalf("draft row summary = %+v", s)
	}
	if s := summarizeMessageRow(other, clock); s.isDraft || strings.Contains(s.accessibleDetails, draftBadgeLabel) {
		t.Fatalf("unknown flag must not mark a draft: %+v", s)
	}
}

func TestUnresolvedCreationHoldsNewSavesButNotEditsOfASavedDraft(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Body")), nil
	}
	h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
		h.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), h.now))
	tt := startDraftTester(t, h)
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "marker loaded")

	h.view.commit(h.view.openNewComposer)
	tt.Frame()
	if h.view.canSaveDraft() {
		t.Fatal("a new draft must not be created while an earlier creation is unresolved")
	}
	h.view.commit(h.view.closeComposer)
	tt.Frame()

	openDraftFromDrafts(t, h, tt, "Plan")
	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer opened")
	if !h.view.canSaveDraft() {
		t.Fatal("a saved draft can still be updated while another creation is unresolved")
	}

	// Check Drafts must not swap the draft the composer already edits.
	h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("other"), "v9",
			draftContent(t, []string{"cy@example.test"}, "Other", "Other body")), nil
	}
	if err := tt.Click("Check Drafts"); err != nil {
		t.Fatalf("check drafts: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil }, "marker resolved")
	if got := h.view.composer.draft.MessageID(); got != applicationtest.MessageID("d1") {
		t.Fatalf("composer draft = %q, want it to keep editing d1", got)
	}
	if !h.view.draftNotice.visible() {
		t.Fatal("the found draft must be reported")
	}
}

func TestEditDraftIsOfferedOnlyInTheDraftsFolder(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	msg := makeTestMessage(h.archiveRef, "a1", "Ada Example", "ada@example.test", "Archived", "Preview",
		h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	msg = domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithIsDraft(domainshared.Some(true)))
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body")))
	tt := startDraftTester(t, h)
	if err := tt.Click("Archive"); err != nil {
		t.Fatalf("open Archive: %v", err)
	}
	label := "Ada Example <ada@example.test>. Archived"
	waitMailUntil(t, tt, func() bool { return tt.HasText(label) }, "row")
	if err := tt.Click(label); err != nil {
		t.Fatalf("select: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return readerHeadingShown(tt, "Archived") }, "reader")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit draft"); ok {
		t.Fatal("Edit draft must only appear in the Drafts folder")
	}
}

func TestLoadedDraftKeepsItsEmptyBodyWhenASignatureExists(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(syntheticSignatureText)))
	h.restartView(h.workflow)
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "")), nil
	}
	tt := startDraftTester(t, h)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	openDraftFromDrafts(t, h, tt, "Plan")
	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer opened")
	if h.view.composer.body.Peek() != "" {
		t.Fatal("a signature must not be added to a draft loaded from the server")
	}
}

func TestSessionCreatedDraftCanReloadOnConflictWithoutPriorSync(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Mine")

	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.bound && !h.view.composer.inFlight }, "draft created")
	draftID := h.view.composer.draft.MessageID()
	if _, _, cached := h.cache.Entry(h.draftsRef, draftID); cached {
		t.Fatal("test setup expects newly created draft not to be synced into SQLite yet")
	}

	h.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftChanged
	}
	h.view.composer.body.Set("Mine edited")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save conflict: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reload draft") }, "conflict banner")

	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		if id != draftID {
			t.Errorf("LoadServerDraft id = %v, want %v", id, draftID)
		}
		return applicationtest.ServerDraft(h.accountID, id, "v3", draftContent(t, []string{"bob@example.test"}, "Plan", "Server updated")), nil
	}
	h.provider.UpdateServerDraftFn = nil
	if err := tt.Click("Reload draft"); err != nil {
		t.Fatalf("reload draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftReloaded }, "draft reloaded")
	if h.view.composer.body.Peek() != "Server updated" || h.view.composer.draft.Version().Value() != "v3" {
		t.Fatalf("composer = (%q, %q), want reloaded content and version v3", h.view.composer.body.Peek(), h.view.composer.draft.Version().Value())
	}
}

func TestCanNavigateAwayIsFalseWhileDraftReadOrRecoveryInFlight(t *testing.T) {
	t.Run("openEditDraft", func(t *testing.T) {
		h := newMailTestHarness(t, draftCapabilities())
		seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
		started := make(chan struct{})
		release := make(chan struct{})
		h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			close(started)
			<-release
			return applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Body")), nil
		}
		tt := startDraftTester(t, h)
		openDraftFromDrafts(t, h, tt, "Plan")
		if !h.view.CanNavigateAway() {
			t.Fatal("CanNavigateAway() = false before opening draft")
		}
		if err := tt.Click("Edit draft"); err != nil {
			t.Fatalf("edit draft: %v", err)
		}
		<-started
		if h.view.CanNavigateAway() {
			close(release)
			t.Fatal("CanNavigateAway() = true while openEditDraft is in flight")
		}
		close(release)
		waitMailUntil(t, tt, func() bool { return h.view.composer != nil && !h.view.draftBusy }, "composer opened")
		if !h.view.CanNavigateAway() {
			t.Fatal("CanNavigateAway() = false after openEditDraft finished")
		}
	})

	t.Run("recoverPendingDraft", func(t *testing.T) {
		h := newMailTestHarness(t, draftCapabilities())
		h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
			h.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), h.now))
		started := make(chan struct{})
		release := make(chan struct{})
		h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
			close(started)
			<-release
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftCreationNotFound
		}
		tt := startDraftTester(t, h)
		waitMailUntil(t, tt, func() bool { return tt.HasText("Check Drafts") }, "recovery banner")
		if !h.view.CanNavigateAway() {
			t.Fatal("CanNavigateAway() = false before recovery")
		}
		if err := tt.Click("Check Drafts"); err != nil {
			t.Fatalf("check drafts: %v", err)
		}
		<-started
		if h.view.CanNavigateAway() {
			close(release)
			t.Fatal("CanNavigateAway() = true while recoverPendingDraft is in flight")
		}
		close(release)
		waitMailUntil(t, tt, func() bool { return !h.view.draftBusy && h.view.pendingDraft == nil }, "recovery finished")
		if !h.view.CanNavigateAway() {
			t.Fatal("CanNavigateAway() = false after recoverPendingDraft finished")
		}
	})
}

func TestComposerShowsThePendingDraftBannerWhileACreationIsUncertain(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
	}
	tt := startDraftTester(t, h)
	openNewComposerWith(t, tt, "bob@example.test", "Plan", "Body")
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil && !h.view.composer.inFlight }, "creation marker shown")
	// One banner sits above the panes and one in the composer, which is
	// where the user is looking while the message is open.
	alerts := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleAlert && info.Name == "This draft may already be saved. Check Drafts before saving it again." {
			alerts++
		}
	}
	if alerts != 2 {
		t.Fatalf("%d banners say the draft may be saved, want one above the panes and one in the composer", alerts)
	}
}
