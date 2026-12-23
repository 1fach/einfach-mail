package mail

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

type fakeUIAttachmentFiles struct {
	mu           sync.Mutex
	picked       []SelectedLocalFile
	pickErr      error
	readFiles    map[string]domainmail.OutgoingAttachment
	readErr      error
	savePath     string
	saveChosen   bool
	saveErr      error
	writeErr     error
	savedData    map[string][]byte
	shownFolders []string
	openedPaths  []string
	openErr      error
	chooseGate   chan struct{}
}

func newFakeUIAttachmentFiles() *fakeUIAttachmentFiles {
	return &fakeUIAttachmentFiles{
		readFiles: make(map[string]domainmail.OutgoingAttachment),
		savedData: make(map[string][]byte),
	}
}

func (f *fakeUIAttachmentFiles) PickAttachments(context.Context) ([]SelectedLocalFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.picked, f.pickErr
}

func (f *fakeUIAttachmentFiles) ReadAttachment(_ context.Context, path string, _ int64) (domainmail.OutgoingAttachment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return domainmail.OutgoingAttachment{}, f.readErr
	}
	if att, ok := f.readFiles[path]; ok {
		return att, nil
	}
	return domainmail.OutgoingAttachment{}, errors.New("missing test file")
}

func (f *fakeUIAttachmentFiles) ChooseSavePath(_ context.Context, _ string) (string, bool, error) {
	f.mu.Lock()
	gate := f.chooseGate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.savePath, f.saveChosen, f.saveErr
}

func (f *fakeUIAttachmentFiles) setSavePath(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.savePath = path
}

func (f *fakeUIAttachmentFiles) WriteAttachmentFile(_ context.Context, destPath string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	f.savedData[destPath] = bytes.Clone(data)
	return nil
}

func (f *fakeUIAttachmentFiles) ShowInFolder(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.shownFolders = append(f.shownFolders, path)
}

func (f *fakeUIAttachmentFiles) OpenSavedFile(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedPaths = append(f.openedPaths, path)
	return f.openErr
}

func (f *fakeUIAttachmentFiles) openedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.openedPaths)
}

func (f *fakeUIAttachmentFiles) revealedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.shownFolders)
}

func mailCapsWithAttachmentsAndDrafts() domainaccount.Capabilities {
	actions := []domainaccount.MailAction{
		domainaccount.MailActionSetReadState,
		domainaccount.MailActionSend,
		domainaccount.MailActionSaveDraft,
		domainaccount.MailActionSendAttachments,
	}
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func makeMessageWithHasAttachments(
	folder domainmail.FolderReference,
	idName string,
	subject string,
	hasAttachments domainshared.Option[bool],
	now time.Time,
) domainmail.Message {
	msg := makeTestMessage(folder, idName, "Bob", "bob@example.test", subject, "preview", now, domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	meta := msg.Metadata().WithHasAttachments(hasAttachments)
	return domainmail.NewMessage(folder, msg.ID(), meta)
}

func TestReaderAttachmentsAutoLoadOnlyWhenKnownTrueAndSafeOpenPolicy(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, domainaccount.ReadOnlyMailCapabilities())
	files := newFakeUIAttachmentFiles()
	files.savePath = "/tmp/saved-report.pdf"
	files.saveChosen = true
	h.view.opts.AttachmentFiles = files

	msgNoAtt := makeMessageWithHasAttachments(h.inboxRef, "msg-no-att", "Plain Note", domainshared.Some(false), h.now)
	msgUnknownAtt := makeMessageWithHasAttachments(h.inboxRef, "msg-unk-att", "Unknown Att", domainshared.None[bool](), h.now)
	msgWithAtt := makeMessageWithHasAttachments(h.inboxRef, "msg-with-att", "With Files", domainshared.Some(true), h.now)

	h.cache.SeedMessage(msgNoAtt, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "plain")))
	h.cache.SeedMessage(msgUnknownAtt, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "unknown")))
	h.cache.SeedMessage(msgWithAtt, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "has files")))

	safeID := applicationtest.Must(domainmail.NewAttachmentID("att-safe"))
	blockedID := applicationtest.Must(domainmail.NewAttachmentID("att-blocked"))
	itemID := applicationtest.Must(domainmail.NewAttachmentID("att-item"))
	safeAtt := applicationtest.Must(domainmail.NewAttachment(safeID, "../report.pdf", "application/pdf", domainshared.Some(int64(2048)), domainmail.AttachmentKindFile, false))
	blockedAtt := applicationtest.Must(domainmail.NewAttachment(blockedID, "script.sh", "text/x-shellscript", domainshared.Some(int64(20)), domainmail.AttachmentKindFile, false))
	itemAtt := applicationtest.Must(domainmail.NewAttachment(itemID, "embedded.eml", "message/rfc822", domainshared.Some(int64(100)), domainmail.AttachmentKindItem, false))

	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{
		msgWithAtt.ID(): {safeAtt, blockedAtt, itemAtt},
	}
	h.provider.AttachmentBytesByID = map[string][]byte{
		"att-safe":    []byte("%PDF-1.7\n"),
		"att-blocked": []byte("#!/bin/sh\necho hi"),
	}

	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.messages = []domainmail.Message{msgNoAtt, msgUnknownAtt, msgWithAtt} })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })

	tt := newTester(t, h.renderShell, 1280, 900)
	defer h.view.Close()
	tt.Frame()

	// Opening msgNoAtt and msgUnknownAtt must NOT call ListMessageAttachments.
	h.view.commit(func() { h.view.openMessage(msgNoAtt.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID() == msgNoAtt.ID()
	}, "msgNoAtt opened")
	h.view.commit(func() { h.view.openMessage(msgUnknownAtt.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID() == msgUnknownAtt.ID()
	}, "msgUnknownAtt opened")
	if countCalls(h, "ListMessageAttachments") != 0 {
		t.Fatalf("ListMessageAttachments called %d times for non-true HasAttachments, want 0", countCalls(h, "ListMessageAttachments"))
	}

	// Opening msgWithAtt auto-loads attachments even on a read-only account.
	h.view.commit(func() { h.view.openMessage(msgWithAtt.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.attachState == attachLoaded && len(h.view.detail.attachments) == 3
	}, "attachments loaded")
	tt.Frame()

	if !tt.HasText("report.pdf") || !tt.HasText("script.sh") || !tt.HasText("Not downloadable") {
		t.Fatal("expected sanitized attachment names and non-downloadable label")
	}

	// Save safe attachment -> NEVER auto-opens!
	h.view.commit(func() { h.view.startSaveAttachment(safeAtt) })
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.detail.savedAttachments["att-safe"]
		return ok && !h.view.detail.attachSaveActive
	}, "safe attachment saved")
	tt.Frame()
	if files.openedCount() != 0 {
		t.Fatalf("OpenSavedFile called %d times on Save completion, want 0 (never auto-open)", files.openedCount())
	}

	// Show in folder works.
	h.view.commit(func() { h.view.showSavedAttachmentInFolder(h.view.detail.savedAttachments["att-safe"].path) })
	waitMailUntil(t, tt, func() bool { return files.revealedCount() == 1 }, "revealed in folder")

	// Open… requires explicit confirmation modal titled "Open saved attachment?" (no filename in title).
	h.view.commit(func() { h.view.askOpenSavedAttachment(h.view.detail.savedAttachments["att-safe"]) })
	tt.Frame()
	if !tt.HasText("Open saved attachment?") {
		t.Fatal("expected confirmation modal title 'Open saved attachment?'")
	}
	if files.openedCount() != 0 {
		t.Fatal("OpenSavedFile called before confirmation")
	}
	// Cancel does NOT open.
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click Cancel: %v", err)
	}
	tt.Frame()
	if files.openedCount() != 0 {
		t.Fatal("OpenSavedFile called after Cancel")
	}
	// Confirming "Open" invokes OpenSavedFile once.
	h.view.commit(func() { h.view.askOpenSavedAttachment(h.view.detail.savedAttachments["att-safe"]) })
	tt.Frame()
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("Click Open: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return files.openedCount() == 1 }, "opened after confirmation")

	// Save blocked attachment -> OpenPolicyBlocked refuses direct open.
	files.savePath = "/tmp/saved-script.sh"
	h.view.commit(func() { h.view.startSaveAttachment(blockedAtt) })
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.detail.savedAttachments["att-blocked"]
		return ok && !h.view.detail.attachSaveActive
	}, "blocked attachment saved")
	tt.Frame()

	savedBlocked := h.view.detail.savedAttachments["att-blocked"]
	if savedBlocked.policy != domainmail.OpenPolicyBlocked {
		t.Fatalf("blocked attachment policy = %v, want OpenPolicyBlocked", savedBlocked.policy)
	}
	if !tt.HasText("Direct open blocked for safety — use Show in folder.") {
		t.Fatal("expected blocked open explanation")
	}
	// Even direct call to askOpenSavedAttachment refuses blocked policy.
	h.view.commit(func() { h.view.askOpenSavedAttachment(savedBlocked) })
	if h.view.confirmOpenAttach {
		t.Fatal("confirmation modal opened for blocked attachment")
	}
	if files.openedCount() != 1 {
		t.Fatalf("OpenSavedFile called for blocked attachment: count=%d", files.openedCount())
	}
}

func TestComposerAttachRemoveSaveDraftDisabledAndLocalReadBeforePendingSend(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, mailCapsWithAttachmentsAndDrafts())
	files := newFakeUIAttachmentFiles()
	files.picked = []SelectedLocalFile{
		{Path: "/tmp/doc.txt", Name: "doc.txt", ContentType: "text/plain", Size: 12},
	}
	att := applicationtest.Must(domainmail.NewOutgoingAttachment("doc.txt", "text/plain", []byte("hello world!")))
	files.readFiles["/tmp/doc.txt"] = att
	h.view.opts.AttachmentFiles = files

	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })
	h.view.commit(func() { h.view.pendingSendLoaded = true })

	tt := newTester(t, h.renderShell, 1280, 900)
	defer h.view.Close()

	h.view.commit(h.view.openNewComposer)
	tt.Frame()

	if !h.view.canSaveDraft() {
		t.Fatal("Save draft should be enabled before attaching files")
	}

	// Pick attachment.
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool {
		return h.view.composer != nil && len(h.view.composer.attachments) == 1 && !h.view.composer.attachPicking
	}, "file attached")
	tt.Frame()

	if h.view.canSaveDraft() {
		t.Fatal("Save draft must be disabled while files are attached")
	}
	if !tt.HasText("doc.txt") || !tt.HasText("Save draft is unavailable while files are attached.") {
		t.Fatal("expected attached file and Save draft disabled notice")
	}

	// Local read failure before SendMessage must NOT stage PendingSend or call SendMail.
	h.view.composer.to.Set("bob@example.test")
	h.view.composer.subject.Set("With File")
	h.view.composer.body.Set("See attached")
	files.readErr = errors.New("permission denied")

	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool {
		return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerInvalidDraft
	}, "local read failure settled")
	if h.view.composer.validationErr != "An attached file could not be read. Nothing was sent. Remove or re-attach the file and try again." {
		t.Fatalf("validationErr = %q, want local read failure message", h.view.composer.validationErr)
	}
	if countCalls(h, "SendMail") != 0 {
		t.Fatalf("SendMail called %d times after local read error, want 0", countCalls(h, "SendMail"))
	}
	if _, found := h.cache.Pending(); found {
		t.Fatal("PendingSend marker was staged despite local read failure")
	}

	// Fix local read and send -> succeeds with attachment.
	files.readErr = nil
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool {
		return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerAccepted
	}, "send with attachment accepted")
	sent := h.provider.SentAttachments()
	if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0].Name() != "doc.txt" {
		t.Fatalf("unexpected sent attachments: %+v", sent)
	}

	// Remove attachment re-enables Save draft on a fresh composer.
	h.view.commit(h.view.closeComposer)
	h.view.commit(h.view.openNewComposer)
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && len(h.view.composer.attachments) == 1 }, "file attached again")
	if h.view.canSaveDraft() {
		t.Fatal("Save draft should be disabled with attachment")
	}
	h.view.commit(func() { h.view.composer.removeAttachment(h.view.composer.attachments[0].Path) })
	if !h.view.canSaveDraft() {
		t.Fatal("Save draft should re-enable after removing attachments")
	}
}

// attachmentReaderHarness opens a message that has one attachment on a harness
// whose provider serves name/contentType/data for it.
func attachmentReaderHarness(
	t *testing.T,
	name, contentType string,
	data []byte,
) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles, domainmail.Attachment, domainmail.Message) {
	t.Helper()
	h := newMailTestHarness(t, domainaccount.ReadOnlyMailCapabilities())
	files := newFakeUIAttachmentFiles()
	files.saveChosen = true
	h.view.opts.AttachmentFiles = files

	msg := makeMessageWithHasAttachments(h.inboxRef, "msg-att", "With File", domainshared.Some(true), h.now)
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "body")))
	id := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	att := applicationtest.Must(domainmail.NewAttachment(id, name, contentType, domainshared.Some(int64(len(data))), domainmail.AttachmentKindFile, false))
	h.provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{msg.ID(): {att}}
	h.provider.AttachmentBytesByID = map[string][]byte{"att-1": data}

	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.messages = []domainmail.Message{msg} })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })

	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	tt.Frame()
	h.view.commit(func() { h.view.openMessage(msg.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.attachState == attachLoaded && len(h.view.detail.attachments) == 1
	}, "attachment loaded")
	tt.Frame()
	return h, tt, files, att, msg
}

func saveAttachmentAndWait(t *testing.T, h *mailTestHarness, tt *ui.Tester, att domainmail.Attachment) {
	t.Helper()
	delete(h.view.detail.savedAttachments, att.ID().Value())
	h.view.commit(func() { h.view.startSaveAttachment(att) })
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.detail.savedAttachments[att.ID().Value()]
		return ok && !h.view.detail.attachSaveActive
	}, "attachment saved")
	tt.Frame()
}

func TestSavedAttachmentRenamedToUnsafeExtensionIsNeverOpenable(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.txt", "text/plain", []byte("harmless notes"))

	for _, dest := range []string{"/tmp/report.sh", "/tmp/report.html", "/tmp/report.desktop"} {
		files.setSavePath(dest)
		saveAttachmentAndWait(t, h, tt, att)

		saved := h.view.detail.savedAttachments["att-1"]
		if saved.path != dest || saved.policy != domainmail.OpenPolicyBlocked {
			t.Fatalf("saved as %s = %+v, want OpenPolicyBlocked", dest, saved)
		}
		if tt.HasText("Open…") {
			t.Fatalf("Open… offered after renaming to %s", dest)
		}
		if !tt.HasText("Show in folder") || !tt.HasText("Direct open blocked for safety — use Show in folder.") {
			t.Fatalf("expected only Show in folder with blocked notice for %s", dest)
		}
		h.view.commit(func() { h.view.askOpenSavedAttachment(saved) })
		if h.view.confirmOpenAttach {
			t.Fatalf("open confirmation shown for %s", dest)
		}
	}
	if files.openedCount() != 0 {
		t.Fatalf("OpenSavedFile called %d times, want 0", files.openedCount())
	}

	// Control: keeping a safe name still offers Open….
	files.setSavePath("/tmp/report.txt")
	saveAttachmentAndWait(t, h, tt, att)
	if got := h.view.detail.savedAttachments["att-1"].policy; got != domainmail.OpenPolicyConfirm {
		t.Fatalf("safe destination policy = %v, want OpenPolicyConfirm", got)
	}
	if !tt.HasText("Open…") {
		t.Fatal("Open… should be offered for a safe destination")
	}
}

func TestSavedAttachmentWithUnsafeServerNameIsNeverOpenableEvenWhenSavedAsText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files, att, _ := attachmentReaderHarness(t, "run.sh", "text/plain", []byte("harmless notes"))
	files.setSavePath("/tmp/notes.txt")
	saveAttachmentAndWait(t, h, tt, att)

	if got := h.view.detail.savedAttachments["att-1"].policy; got != domainmail.OpenPolicyBlocked {
		t.Fatalf("policy = %v, want OpenPolicyBlocked for a server-named .sh saved as .txt", got)
	}
	if tt.HasText("Open…") {
		t.Fatal("Open… offered although the server attachment name is not on the safe list")
	}
}

func TestSwitchingMessagesDropsOpenConfirmation(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.pdf", "application/pdf", []byte("%PDF-1.7\n"))
	other := makeMessageWithHasAttachments(h.inboxRef, "msg-other", "Other", domainshared.Some(false), h.now)
	h.cache.SeedMessage(other, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "other")))
	h.view.commit(func() { h.view.messages = append(h.view.messages, other) })

	files.setSavePath("/tmp/report.pdf")
	saveAttachmentAndWait(t, h, tt, att)
	h.view.commit(func() { h.view.askOpenSavedAttachment(h.view.detail.savedAttachments["att-1"]) })
	tt.Frame()
	if !h.view.confirmOpenAttach || h.view.confirmOpenAttachPath != "/tmp/report.pdf" || !tt.HasText("Open saved attachment?") {
		t.Fatal("expected open confirmation to be showing")
	}

	genBefore := h.view.openAttachGen
	h.view.commit(func() { h.view.openMessage(other.ID()) })
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID() == other.ID()
	}, "other message opened")
	tt.Frame()

	if h.view.confirmOpenAttach || h.view.confirmOpenAttachPath != "" {
		t.Fatalf("confirmation survived message switch: open=%v path=%q", h.view.confirmOpenAttach, h.view.confirmOpenAttachPath)
	}
	if h.view.openAttachGen <= genBefore {
		t.Fatalf("openAttachGen = %d, want > %d", h.view.openAttachGen, genBefore)
	}
	if tt.HasText("Open saved attachment?") {
		t.Fatal("confirmation dialog still rendered for another message")
	}
	if files.openedCount() != 0 {
		t.Fatal("OpenSavedFile fired for a previous message")
	}

	// Direct reset must also clear state and bump the generation on its own.
	h.view.commit(func() { h.view.confirmOpenAttach = true })
	h.view.commit(func() { h.view.confirmOpenAttachPath = "/tmp/stale.pdf" })
	genBefore = h.view.openAttachGen
	h.view.commit(func() { h.view.resetDetail(messageDetailState{kind: detailEmpty}) })
	if h.view.confirmOpenAttach || h.view.confirmOpenAttachPath != "" || h.view.openAttachGen != genBefore+1 {
		t.Fatalf("resetDetail left confirm=%v path=%q gen=%d (was %d)",
			h.view.confirmOpenAttach, h.view.confirmOpenAttachPath, h.view.openAttachGen, genBefore)
	}
}

func TestCanNavigateAwayIsBlockedWhileAnAttachmentSaveIsInFlight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files, att, _ := attachmentReaderHarness(t, "report.pdf", "application/pdf", []byte("%PDF-1.7\n"))
	gate := make(chan struct{})
	files.mu.Lock()
	files.chooseGate = gate
	files.mu.Unlock()
	files.setSavePath("/tmp/report.pdf")

	if !h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway = false before any save")
	}
	h.view.commit(func() { h.view.startSaveAttachment(att) })
	if !h.view.detail.attachSaveActive || h.view.CanNavigateAway() {
		t.Fatalf("CanNavigateAway = true while save in flight (active=%v)", h.view.detail.attachSaveActive)
	}
	close(gate)
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.detail.savedAttachments["att-1"]
		return ok && !h.view.detail.attachSaveActive
	}, "save completed")
	if !h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway = false after save completed")
	}
}

func composerAttachmentHarness(t *testing.T) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles) {
	t.Helper()
	h := newMailTestHarness(t, mailCapsWithAttachmentsAndDrafts())
	files := newFakeUIAttachmentFiles()
	h.view.opts.AttachmentFiles = files
	h.view.commit(func() { h.view.folders = h.provider.Folders })
	h.view.commit(func() { h.view.setSelectedFolder(&h.inboxRef) })
	h.view.commit(func() { h.view.syncStatus = syncUpToDate })
	h.view.commit(func() { h.view.pendingSendLoaded = true })
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.view.commit(h.view.openNewComposer)
	tt.Frame()
	return h, tt, files
}

func TestComposerSendIsDisabledWhileAFilePickerIsOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := composerAttachmentHarness(t)

	if !h.view.canComposerSend() {
		t.Fatal("Send should be enabled on a fresh composer")
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "Send"); !ok || info.Disabled {
		t.Fatalf("Send button before picking: %+v found=%v", info, ok)
	}

	h.view.commit(func() { h.view.composer.attachPicking = true })
	tt.Frame()
	if h.view.canComposerSend() {
		t.Fatal("canComposerSend = true while attachPicking")
	}
	if info, ok := tt.AccessByRole(ui.RoleButton, "Send"); !ok || !info.Disabled {
		t.Fatalf("Send button while picking: %+v found=%v, want disabled", info, ok)
	}
	// submitComposer must refuse as well, not only the button.
	h.view.commit(h.view.submitComposer)
	if h.view.composer.inFlight || countCalls(h, "SendMail") != 0 {
		t.Fatal("submitComposer proceeded while attachPicking")
	}
}

func TestAttachFileIsHiddenWhenEditingABoundServerDraft(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := composerAttachmentHarness(t)
	if !tt.HasText("Attach file…") {
		t.Fatal("Attach file… should be shown for a new unbound composer")
	}
	h.view.commit(func() { h.view.composer.bound = true })
	tt.Frame()
	if tt.HasText("Attach file…") {
		t.Fatal("Attach file… must be hidden while editing a bound server draft")
	}
	h.view.commit(h.view.pickComposerAttachments)
	if h.view.composer.attachPicking {
		t.Fatal("pickComposerAttachments ran for a bound draft")
	}
}

func TestComposerEnforcesCumulativeAttachmentLimitAcrossPicks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	const mib = int64(1024 * 1024)
	h, tt, files := composerAttachmentHarness(t)

	pick := func(f ...SelectedLocalFile) {
		files.mu.Lock()
		files.picked = f
		files.mu.Unlock()
		h.view.commit(h.view.pickComposerAttachments)
		waitMailUntil(t, tt, func() bool { return !h.view.composer.attachPicking }, "picker settled")
		tt.Frame()
	}
	file := func(name string, size int64) SelectedLocalFile {
		return SelectedLocalFile{Path: "/tmp/" + name, Name: name, ContentType: "text/plain", Size: size}
	}

	pick(file("a.txt", 13*mib))
	if len(h.view.composer.attachments) != 1 {
		t.Fatalf("first 13 MiB file not attached: %d", len(h.view.composer.attachments))
	}
	pick(file("b.txt", 13*mib))
	if len(h.view.composer.attachments) != 1 {
		t.Fatalf("second 13 MiB file exceeded the 25 MiB cumulative cap: %d attached", len(h.view.composer.attachments))
	}
	if !tt.HasText("Total attachment size cannot exceed 25 MiB.") {
		t.Fatal("expected cumulative size notice")
	}

	// Exactly reaching 25 MiB is allowed; one more byte is not.
	pick(file("c.txt", 12*mib))
	if len(h.view.composer.attachments) != 2 || h.view.composer.totalAttachedBytes() != 25*mib {
		t.Fatalf("exact 25 MiB total rejected: %d files, %d bytes", len(h.view.composer.attachments), h.view.composer.totalAttachedBytes())
	}
	pick(file("d.txt", 1))
	if len(h.view.composer.attachments) != 2 {
		t.Fatal("file beyond the 25 MiB total was attached")
	}

	// A single pick of several files is bounded cumulatively too.
	h.view.commit(h.view.closeComposer)
	h.view.commit(h.view.openNewComposer)
	tt.Frame()
	pick(file("e.txt", 13*mib), file("f.txt", 13*mib))
	if len(h.view.composer.attachments) != 1 {
		t.Fatalf("multi-file pick exceeded cap: %d attached", len(h.view.composer.attachments))
	}
}

func TestComposerAttachmentRowKeysFollowThePathNotThePosition(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	a := composerAttachmentRowKey(3, "/tmp/a.txt")
	b := composerAttachmentRowKey(3, "/tmp/b.txt")
	if a == b {
		t.Fatalf("distinct paths share key %q", a)
	}
	if a != composerAttachmentRowKey(3, "/tmp/a.txt") {
		t.Fatal("key is not deterministic for one path")
	}
	if a == composerAttachmentRowKey(4, "/tmp/a.txt") {
		t.Fatal("key ignores the composer session")
	}
	if strings.Contains(a, "a.txt") || strings.Contains(a, "/tmp") {
		t.Fatalf("key %q exposes the local path", a)
	}

	cs := &composerState{}
	cs.addPickedAttachments([]SelectedLocalFile{
		{Path: "/tmp/a.txt", Name: "a.txt", Size: 1},
		{Path: "/tmp/b.txt", Name: "b.txt", Size: 1},
	})
	before := composerAttachmentRowKey(3, cs.attachments[1].Path)
	cs.removeAttachment("/tmp/a.txt")
	if after := composerAttachmentRowKey(3, cs.attachments[0].Path); after != before {
		t.Fatalf("removing an earlier row changed the later row key: %q -> %q", before, after)
	}
}
