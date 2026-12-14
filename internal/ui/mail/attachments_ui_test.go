package mail

import (
	"bytes"
	"context"
	"errors"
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
	defer f.mu.Unlock()
	return f.savePath, f.saveChosen, f.saveErr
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

	h.view.folders = h.provider.Folders
	h.view.setSelectedFolder(&h.inboxRef)
	h.view.messages = []domainmail.Message{msgNoAtt, msgUnknownAtt, msgWithAtt}
	h.view.syncStatus = syncUpToDate

	tt := ui.NewTester(h.renderShell, 1280, 900)
	defer h.view.Close()
	tt.Frame()

	// Opening msgNoAtt and msgUnknownAtt must NOT call ListMessageAttachments.
	h.view.openMessage(msgNoAtt.ID())
	waitMailUntil(t, tt, func() bool { return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID() == msgNoAtt.ID() }, "msgNoAtt opened")
	h.view.openMessage(msgUnknownAtt.ID())
	waitMailUntil(t, tt, func() bool { return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID() == msgUnknownAtt.ID() }, "msgUnknownAtt opened")
	if countCalls(h, "ListMessageAttachments") != 0 {
		t.Fatalf("ListMessageAttachments called %d times for non-true HasAttachments, want 0", countCalls(h, "ListMessageAttachments"))
	}

	// Opening msgWithAtt auto-loads attachments even on a read-only account.
	h.view.openMessage(msgWithAtt.ID())
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.attachState == attachLoaded && len(h.view.detail.attachments) == 3
	}, "attachments loaded")
	tt.Frame()

	if !tt.HasText("report.pdf") || !tt.HasText("script.sh") || !tt.HasText("Not downloadable") {
		t.Fatal("expected sanitized attachment names and non-downloadable label")
	}

	// Save safe attachment -> NEVER auto-opens!
	h.view.startSaveAttachment(safeAtt)
	waitMailUntil(t, tt, func() bool {
		_, ok := h.view.detail.savedAttachments["att-safe"]
		return ok && !h.view.detail.attachSaveActive
	}, "safe attachment saved")
	tt.Frame()
	if files.openedCount() != 0 {
		t.Fatalf("OpenSavedFile called %d times on Save completion, want 0 (never auto-open)", files.openedCount())
	}

	// Show in folder works.
	h.view.showSavedAttachmentInFolder(h.view.detail.savedAttachments["att-safe"].path)
	waitMailUntil(t, tt, func() bool { return files.revealedCount() == 1 }, "revealed in folder")

	// Open… requires explicit confirmation modal titled "Open saved attachment?" (no filename in title).
	h.view.askOpenSavedAttachment(h.view.detail.savedAttachments["att-safe"])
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
	h.view.askOpenSavedAttachment(h.view.detail.savedAttachments["att-safe"])
	tt.Frame()
	if err := tt.Click("Open"); err != nil {
		t.Fatalf("Click Open: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return files.openedCount() == 1 }, "opened after confirmation")

	// Save blocked attachment -> OpenPolicyBlocked refuses direct open.
	files.savePath = "/tmp/saved-script.sh"
	h.view.startSaveAttachment(blockedAtt)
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
	h.view.askOpenSavedAttachment(savedBlocked)
	if h.view.confirmOpenAttach {
		t.Fatal("confirmation modal opened for blocked attachment")
	}
	if files.openedCount() != 1 {
		t.Fatalf("OpenSavedFile called for blocked attachment: count=%d", files.openedCount())
	}
}

func TestComposerAttachRemoveSaveDraftDisabledAndLocalReadBeforePendingSend(t *testing.T) {
	t.Parallel()
	h := newMailTestHarness(t, mailCapsWithAttachmentsAndDrafts())
	files := newFakeUIAttachmentFiles()
	files.picked = []SelectedLocalFile{
		{Path: "/tmp/doc.txt", Name: "doc.txt", ContentType: "text/plain", Size: 12},
	}
	att := applicationtest.Must(domainmail.NewOutgoingAttachment("doc.txt", "text/plain", []byte("hello world!")))
	files.readFiles["/tmp/doc.txt"] = att
	h.view.opts.AttachmentFiles = files

	h.view.folders = h.provider.Folders
	h.view.setSelectedFolder(&h.inboxRef)
	h.view.syncStatus = syncUpToDate
	h.view.pendingSendLoaded = true

	tt := ui.NewTester(h.renderShell, 1280, 900)
	defer h.view.Close()

	h.view.openNewComposer()
	tt.Frame()

	if !h.view.canSaveDraft() {
		t.Fatal("Save draft should be enabled before attaching files")
	}

	// Pick attachment.
	h.view.pickComposerAttachments()
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && len(h.view.composer.attachments) == 1 && !h.view.composer.attachPicking }, "file attached")
	tt.Frame()

	if h.view.canSaveDraft() {
		t.Fatal("Save draft must be disabled while files are attached")
	}
	if !tt.HasText("doc.txt") || !tt.HasText("Save draft is unavailable while files are attached.") {
		t.Fatal("expected attached file and Save draft disabled notice")
	}

	// Local read failure before SendMessage must NOT stage PendingSend or call SendMail.
	h.view.composer.to = "bob@example.test"
	h.view.composer.subject = "With File"
	h.view.composer.body = "See attached"
	files.readErr = errors.New("permission denied")

	h.view.submitComposer()
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerInvalidDraft }, "local read failure settled")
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
	h.view.submitComposer()
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && !h.view.composer.inFlight && h.view.composer.status == composerAccepted }, "send with attachment accepted")
	sent := h.provider.SentAttachments()
	if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0].Name() != "doc.txt" {
		t.Fatalf("unexpected sent attachments: %+v", sent)
	}

	// Remove attachment re-enables Save draft on a fresh composer.
	h.view.openNewComposer()
	h.view.pickComposerAttachments()
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil && len(h.view.composer.attachments) == 1 }, "file attached again")
	if h.view.canSaveDraft() {
		t.Fatal("Save draft should be disabled with attachment")
	}
	h.view.composer.removeAttachmentAt(0)
	if !h.view.canSaveDraft() {
		t.Fatal("Save draft should re-enable after removing attachments")
	}
}
