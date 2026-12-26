package mail

import (
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// draftAttachmentHarness is a synced account whose composer can attach files and
// save drafts, with the composer open.
func draftAttachmentHarness(t *testing.T) (*mailTestHarness, *ui.Tester, *fakeUIAttachmentFiles) {
	t.Helper()
	h := newMailTestHarness(t, mailCapsWithAttachmentsAndDrafts())
	files := newFakeUIAttachmentFiles()
	h.view.opts.AttachmentFiles = files
	tt := startDraftTester(t, h)
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	return h, tt, files
}

// pickLocalFile makes the next pick return one synthetic file and runs it.
func pickLocalFile(t *testing.T, h *mailTestHarness, tt *ui.Tester, files *fakeUIAttachmentFiles, name, data string) {
	t.Helper()
	path := "/tmp/" + name
	files.mu.Lock()
	files.picked = []SelectedLocalFile{{Path: path, Name: name, ContentType: "text/plain", Size: int64(len(data))}}
	files.readFiles[path] = applicationtest.Must(domainmail.NewOutgoingAttachment(name, "text/plain", []byte(data)))
	files.mu.Unlock()
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool { return !h.view.composer.attachPicking }, "picker settled")
	tt.Frame()
}

func fillDraftForm(cs *composerState) {
	cs.to.Set("bob@example.test")
	cs.subject.Set("Plan")
	cs.setBodyText("Synthetic body")
}

func serverFile(t *testing.T, id, name string, size int64) domainmail.Attachment {
	t.Helper()
	return applicationtest.Must(domainmail.NewAttachment(
		applicationtest.Must(domainmail.NewAttachmentID(id)), name, "text/plain", domainshared.Some(size), domainmail.AttachmentKindFile, false))
}

func fileNames(files []domainmail.Attachment) []string {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name())
	}
	return names
}

func TestSaveDraftKeepsFilesAndEditsThemInPlace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files := draftAttachmentHarness(t)
	cs := h.view.composer
	fillDraftForm(cs)
	pickLocalFile(t, h, tt, files, "a.txt", "first file")

	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return cs.bound && !cs.inFlight }, "draft created with its file")
	created := h.provider.CreatedDraftFiles()
	if len(created) != 1 || len(created[0]) != 1 || created[0][0].Name() != "a.txt" {
		t.Fatalf("created files = %d lists, want one list with a.txt", len(created))
	}
	if len(cs.attachments) != 0 || len(cs.keptFiles()) != 1 || cs.keptFiles()[0].Name() != "a.txt" {
		t.Fatalf("after the save the file must be the draft's own: picked=%d kept=%v", len(cs.attachments), fileNames(cs.keptFiles()))
	}
	tt.Frame()
	if !tt.HasText("a.txt") {
		t.Fatalf("the saved file is not shown; texts=%q", tt.Texts())
	}
	if _, pending := h.cache.PendingDraft(); pending {
		t.Fatal("the marker must clear once the save is confirmed")
	}

	// Taking the file off and adding another is one update, and nothing is created again.
	h.view.commit(func() { cs.removeDraftFile(cs.keptFiles()[0].ID()) })
	pickLocalFile(t, h, tt, files, "b.txt", "second file")
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !cs.inFlight }, "files updated")
	update := h.provider.DraftUpdates()[0]
	if len(update.Removals()) != 1 || len(update.Additions()) != 1 || update.Additions()[0].Name() != "b.txt" {
		t.Fatalf("update = %d removals, %d additions, want one of each ending in b.txt", len(update.Removals()), len(update.Additions()))
	}
	if got := fileNames(cs.keptFiles()); len(got) != 1 || got[0] != "b.txt" || len(cs.removed) != 0 || len(cs.attachments) != 0 {
		t.Fatalf("after the update the draft holds %v with %d removals pending", got, len(cs.removed))
	}
	if len(h.provider.CreatedDrafts()) != 1 {
		t.Fatal("a second create was sent")
	}
}

func TestSavedDraftWithFilesReopensWithThemVisible(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := draftAttachmentHarness(t)
	draft := applicationtest.Must(applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("server-draft"), "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Body")).
		WithAttachments([]domainmail.Attachment{serverFile(t, "f1", "report.txt", 10), serverFile(t, "f2", "notes.txt", 20)}))
	h.view.commit(h.view.closeComposer)
	h.view.commit(func() { h.view.openBoundComposer(loadedDraft{draft: draft}) })
	tt.Frame()
	if !tt.HasText("report.txt") || !tt.HasText("notes.txt") {
		t.Fatalf("the draft's files are not shown; texts=%q", tt.Texts())
	}
	cs := h.view.composer
	if len(cs.attachments) != 0 || len(cs.keptFiles()) != 2 {
		t.Fatalf("kept = %v", fileNames(cs.keptFiles()))
	}
	h.view.commit(func() { cs.removeDraftFile(cs.keptFiles()[0].ID()) })
	tt.Frame()
	if tt.HasText("report.txt") || !tt.HasText("notes.txt") {
		t.Fatalf("a removed file still shows or the kept one went; texts=%q", tt.Texts())
	}
	if !h.view.HasUnsavedComposer() {
		t.Fatal("a pending removal is an unsaved change")
	}
}

func TestStoppedFileSaveIsReadBackAndNeverReplayed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files := draftAttachmentHarness(t)
	id := applicationtest.MessageID("server-draft")
	server := []domainmail.Attachment{serverFile(t, "k1", "kept.txt", 10)}
	content := draftContent(t, []string{"bob@example.test"}, "Plan", "Synthetic body")
	load := func() domainmail.VersionedServerDraft {
		return applicationtest.Must(applicationtest.ServerDraft(h.accountID, id, "v1", content).WithAttachments(server))
	}
	h.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return load(), nil }
	h.view.commit(h.view.closeComposer)
	h.view.commit(func() { h.view.openBoundComposer(loadedDraft{draft: load()}) })
	tt.Frame()
	cs := h.view.composer
	fillDraftForm(cs)
	pickLocalFile(t, h, tt, files, "a.txt", "first file")
	pickLocalFile(t, h, tt, files, "b.txt", "second file")

	// The first upload lands, then the provider reports that the second step is uncertain.
	calls := 0
	h.provider.UpdateServerDraftFn = func(update domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		calls++
		if calls > 1 {
			return applicationtest.Must(applicationtest.ServerDraft(h.accountID, id, "v3", update.Updated()).
				WithAttachments(append(append([]domainmail.Attachment{}, server...), serverFile(t, "u2", "b.txt", 11)))), nil
		}
		server = append(server, serverFile(t, "u1", "a.txt", 10))
		content = update.Updated()
		return domainmail.VersionedServerDraft{}, &appmail.PartialDraftSaveError{DraftID: id, Uncertain: true, Cause: errors.New("synthetic stop")}
	}
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return cs.status == composerDraftIncomplete }, "stopped save read back")
	if got := fileNames(cs.keptFiles()); len(got) != 2 || got[1] != "a.txt" {
		t.Fatalf("the draft shows %v, want kept.txt and the landed a.txt", got)
	}
	if len(cs.attachments) != 1 || cs.attachments[0].Name != "b.txt" {
		t.Fatalf("picked files = %d, want only b.txt left to upload", len(cs.attachments))
	}
	pending, found := h.cache.PendingDraft()
	if !found || pending.Phase() != domainmail.DraftSaveIncomplete {
		t.Fatalf("marker = (%v, found %v), want incomplete", pending.Phase(), found)
	}
	if calls != 1 {
		t.Fatalf("provider updates = %d, want 1: a stopped step is never repeated", calls)
	}
	tt.Frame()
	if !tt.HasText("The draft is saved without all your changes. Sync mail, then save again to finish.") {
		t.Fatalf("the stopped save is not named; texts=%q", tt.Texts())
	}

	// A stopped save changed the server, so the folder syncs before the next write.
	if err := tt.Click("Sync"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	h.waitSynced(t, tt)

	// Saving again sends only what is left, then the marker is released.
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return !cs.inFlight && cs.status != composerDraftIncomplete }, "second save settled")
	if cs.status != composerDraftSaved {
		t.Fatalf("status = %v, error = %v", cs.status, cs.statusErr)
	}
	if calls != 2 {
		t.Fatalf("provider updates = %d, want 2", calls)
	}
	if _, found := h.cache.PendingDraft(); found {
		t.Fatal("the marker stayed after a complete save")
	}
	last := h.provider.DraftUpdates()[1]
	if len(last.Additions()) != 1 || last.Additions()[0].Name() != "b.txt" {
		t.Fatal("the second save must upload only b.txt")
	}
}

func TestStoppedSaveMarkerBlocksSendUntilTheDraftIsAccepted(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := draftAttachmentHarness(t)
	id := applicationtest.MessageID("server-draft")
	draft := applicationtest.Must(applicationtest.ServerDraft(h.accountID, id, "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Synthetic body")).
		WithAttachments([]domainmail.Attachment{serverFile(t, "k1", "kept.txt", 10)}))
	h.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return draft, nil }
	marker := domainmail.NewPendingDraftEdit(h.accountID, domainmail.NewDraftOperationID(), id, domainshared.None[string](), h.now).WithFiles()
	incomplete := marker.ForDraft(id, false)
	h.cache.SeedPendingDraftSave(incomplete)
	h.view.commit(h.view.closeComposer)
	h.view.commit(func() { h.view.openBoundComposer(loadedDraft{draft: draft}) })
	h.view.commit(func() { h.view.pendingDraft = &incomplete })
	tt.Frame()
	cs := h.view.composer

	// The form holds what the server holds, so sending accepts it first and sends once.
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return countCalls(h, "SendSavedDraft") == 1 }, "draft sent after the marker was released")
	if _, found := h.cache.PendingDraft(); found {
		t.Fatal("the marker stayed after the draft was accepted and sent")
	}
	if cs.status == composerDraftOutcomeUnknown {
		t.Fatal("the composer is stuck on an unknown outcome")
	}
}

func TestRebindDraftKeepsPickedFilesThatDidNotLandWithTheReportedSize(t *testing.T) {
	t.Parallel()
	const overhead = applicationtest.AttachSizeOverhead
	small := applicationtest.Must(domainmail.NewOutgoingAttachment("a.txt", "text/plain", make([]byte, 5)))
	large := applicationtest.Must(domainmail.NewOutgoingAttachment("a.txt", "text/plain", make([]byte, 500)))
	picks := []SelectedLocalFile{
		{Path: "/tmp/one/a.txt", Name: "a.txt", Size: 5},
		{Path: "/tmp/two/a.txt", Name: "a.txt", Size: 500},
	}
	id := applicationtest.MessageID("server-draft")
	server := func(files ...domainmail.Attachment) domainmail.VersionedServerDraft {
		return applicationtest.Must(applicationtest.ServerDraft(applicationtest.AccountID("mail-ui"), id, "v2",
			draftContent(t, []string{"bob@example.test"}, "Plan", "Body")).WithAttachments(files))
	}
	for name, tc := range map[string]struct {
		landed []domainmail.Attachment
		left   []string
	}{
		"only the larger landed":  {[]domainmail.Attachment{serverFile(t, "u2", "a.txt", 500+overhead)}, []string{"/tmp/one/a.txt"}},
		"only the smaller landed": {[]domainmail.Attachment{serverFile(t, "u1", "a.txt", 5+overhead)}, []string{"/tmp/two/a.txt"}},
		"both landed":             {[]domainmail.Attachment{serverFile(t, "u1", "a.txt", 5+overhead), serverFile(t, "u2", "a.txt", 500+overhead)}, nil},
		"neither landed":          {nil, []string{"/tmp/one/a.txt", "/tmp/two/a.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cs := newComposerState(composerNewMessage, 1)
			cs.attachments = slices.Clone(picks)
			cs.fileAttempt = &draftFileAttempt{
				before:    nil,
				additions: []domainmail.OutgoingAttachment{small, large},
				paths:     []string{picks[0].Path, picks[1].Path},
			}
			cs.rebindDraft(server(tc.landed...))
			var left []string
			for _, f := range cs.attachments {
				left = append(left, f.Path)
			}
			if !slices.Equal(left, tc.left) {
				t.Fatalf("picked files left = %v, want %v", left, tc.left)
			}
		})
	}
}

// savedDraftWithFile reopens a saved draft that holds one file in the composer.
func savedDraftWithFile(t *testing.T, h *mailTestHarness, tt *ui.Tester) (*composerState, domainmail.VersionedServerDraft) {
	t.Helper()
	draft := applicationtest.Must(applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("server-draft"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "Synthetic body")).
		WithAttachments([]domainmail.Attachment{serverFile(t, "old", "report.txt", 10+applicationtest.AttachSizeOverhead)}))
	h.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return draft, nil }
	h.view.commit(h.view.closeComposer)
	h.view.commit(func() { h.view.openBoundComposer(loadedDraft{draft: draft}) })
	tt.Frame()
	return h.view.composer, draft
}

func TestSendingAReopenedDraftTakesTheRemovedFileOffFirst(t *testing.T) {
	for name, edit := range map[string]func(cs *composerState){
		"only the removal":            func(*composerState) {},
		"the removal and a body edit": func(cs *composerState) { cs.setBodyText("Synthetic body, edited") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			h, tt, _ := draftAttachmentHarness(t)
			var sent domainmail.VersionedServerDraft
			h.provider.SendSavedDraftFn = func(draft domainmail.VersionedServerDraft) error {
				sent = draft
				return nil
			}
			cs, _ := savedDraftWithFile(t, h, tt)
			h.view.commit(func() {
				cs.removeDraftFile(cs.keptFiles()[0].ID())
				edit(cs)
			})
			tt.Frame()

			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool { return countCalls(h, "SendSavedDraft") == 1 }, "draft sent")
			updates := h.provider.DraftUpdates()
			if len(updates) != 1 || len(updates[0].Removals()) != 1 || updates[0].Removals()[0].Value() != "old" {
				t.Fatalf("updates = %d, want one that removes the file", len(updates))
			}
			if files := sent.Attachments(); len(files) != 0 {
				t.Fatalf("the sent draft still holds %v, want the removed file gone", fileNames(files))
			}
		})
	}
}

func TestStoppedSaveAfterARemovalKeepsOnlyTheUnlandedFileToUpload(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, files := draftAttachmentHarness(t)
	id := applicationtest.MessageID("server-draft")
	content := draftContent(t, []string{"bob@example.test"}, "Plan", "Synthetic body")
	server := []domainmail.Attachment{serverFile(t, "old", "old.txt", 500+applicationtest.AttachSizeOverhead)}
	load := func() domainmail.VersionedServerDraft {
		return applicationtest.Must(applicationtest.ServerDraft(h.accountID, id, "v1", content).WithAttachments(server))
	}
	h.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return load(), nil }
	h.view.commit(h.view.closeComposer)
	h.view.commit(func() { h.view.openBoundComposer(loadedDraft{draft: load()}) })
	tt.Frame()
	cs := h.view.composer
	h.view.commit(func() { cs.setBodyText("Synthetic body, edited") })
	pickLocalFile(t, h, tt, files, "new.txt", string(make([]byte, 1000)))
	pickLocalFile(t, h, tt, files, "z.txt", string(make([]byte, 50)))
	h.view.commit(func() { cs.removeDraftFile(cs.keptFiles()[0].ID()) })

	// The delete and the upload of new.txt reach the server, then z.txt fails.
	calls := 0
	h.provider.UpdateServerDraftFn = func(update domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		calls++
		if calls == 1 {
			server = []domainmail.Attachment{serverFile(t, "new1", "new.txt", 1000+applicationtest.AttachSizeOverhead)}
			content = update.Updated()
			return domainmail.VersionedServerDraft{}, &appmail.PartialDraftSaveError{DraftID: id, Uncertain: true, Cause: errors.New("synthetic stop")}
		}
		return applicationtest.Must(applicationtest.ServerDraft(h.accountID, id, "v3", update.Updated()).
			WithAttachments(append(slices.Clone(server), serverFile(t, "z1", "z.txt", 50+applicationtest.AttachSizeOverhead)))), nil
	}
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return cs.status == composerDraftIncomplete }, "stopped save read back")

	if got := fileNames(cs.keptFiles()); len(got) != 1 || got[0] != "new.txt" {
		t.Fatalf("the draft shows %v, want only the landed new.txt", got)
	}
	if len(cs.attachments) != 1 || cs.attachments[0].Name != "z.txt" {
		t.Fatalf("picked files = %v, want only z.txt left to upload", cs.attachments)
	}
	if len(cs.removed) != 0 {
		t.Fatalf("removals still pending = %d, the removed file is already gone", len(cs.removed))
	}

	if err := tt.Click("Sync"); err != nil {
		t.Fatalf("sync: %v", err)
	}
	h.waitSynced(t, tt)
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return !cs.inFlight && cs.status != composerDraftIncomplete }, "second save settled")
	if cs.status != composerDraftSaved {
		t.Fatalf("status = %v, error = %v", cs.status, cs.statusErr)
	}
	last := h.provider.DraftUpdates()[1]
	if len(last.Additions()) != 1 || last.Additions()[0].Name() != "z.txt" {
		t.Fatalf("the second save uploads %d files, want only z.txt", len(last.Additions()))
	}
	if got := fileNames(cs.keptFiles()); len(got) != 2 {
		t.Fatalf("the finished draft holds %v, want new.txt once and z.txt", got)
	}
}
