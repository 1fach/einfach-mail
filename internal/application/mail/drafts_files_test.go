package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func outgoingFile(t *testing.T, name, data string) domainmail.OutgoingAttachment {
	t.Helper()
	return applicationtest.Must(domainmail.NewOutgoingAttachment(name, "text/plain", []byte(data)))
}

func serverFileOf(t *testing.T, id, name string, size int64) domainmail.Attachment {
	t.Helper()
	return applicationtest.Must(domainmail.NewAttachment(
		applicationtest.Must(domainmail.NewAttachmentID(id)), name, "text/plain", domainshared.Some(size), domainmail.AttachmentKindFile, false))
}

// savedWith is the draft as the server holds it with files.
func (f *draftFixture) savedWith(t *testing.T, content domainmail.DraftContent, files ...domainmail.Attachment) domainmail.VersionedServerDraft {
	t.Helper()
	return applicationtest.Must(f.saved(t, content).WithAttachments(files))
}

func (f *draftFixture) restarted() *appmail.MailWorkflow {
	return appmail.NewMailWorkflow(f.account, f.provider, f.cache, f.reservations, f.recovery)
}

var errStopped = errors.New("synthetic stop")

func TestSaveNewDraftWithFilesStagesTheMarkerBeforeTheCreate(t *testing.T) {
	t.Parallel()
	f := newDraftFixture(t)
	content := f.content(t, "ada@example.test", "Synthetic subject", "Synthetic body")
	var atDispatch domainmail.PendingDraftSave
	var found bool
	f.provider.OnWrite = func(method string) {
		if method == "CreateServerDraft" {
			atDispatch, found = f.cache.PendingDraft()
		}
	}
	outcome, err := f.workflow.SaveNewDraft(context.Background(), content, []domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "first")}, draftTime)
	if err != nil || outcome.MarkerErr != nil {
		t.Fatalf("SaveNewDraft() = %+v, %v", outcome, err)
	}
	if !found || !atDispatch.HasFiles() || atDispatch.Phase() != domainmail.DraftSaveCreateUncertain {
		t.Fatalf("marker at dispatch = (%v, files %v, found %v), want an uncertain create that carries files", atDispatch.Phase(), atDispatch.HasFiles(), found)
	}
	if got := f.provider.CreatedDraftFiles(); len(got) != 1 || len(got[0]) != 1 || got[0][0].Name() != "a.txt" {
		t.Fatalf("provider additions = %d lists, want one with a.txt", len(got))
	}
	if files := outcome.Draft.Attachments(); len(files) != 1 || files[0].Name() != "a.txt" {
		t.Fatalf("outcome draft files = %d, want the uploaded a.txt", len(files))
	}
	if _, still := f.cache.PendingDraft(); still {
		t.Error("a complete save left its marker")
	}
}

func TestSaveNewDraftRefusesBadFilesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	content := func(f *draftFixture) domainmail.DraftContent { return f.content(t, "ada@example.test", "s", "b") }
	t.Run("too many files", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		var files []domainmail.OutgoingAttachment
		for i := 0; i <= domainmail.MaxOutgoingAttachments; i++ {
			files = append(files, outgoingFile(t, string(rune('a'+i))+".txt", "x"))
		}
		_, err := f.workflow.SaveNewDraft(ctx, content(f), files, draftTime)
		if !errors.Is(err, domainmail.ErrTooManyAttachments) {
			t.Fatalf("error = %v, want ErrTooManyAttachments", err)
		}
		if f.count("CreateServerDraft") != 0 {
			t.Error("a refused save reached the provider")
		}
		if _, found := f.cache.PendingDraft(); found {
			t.Error("a refused save staged a marker")
		}
	})
	t.Run("provider cannot send attachments", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSaveDraft)
		_, err := f.workflow.SaveNewDraft(ctx, content(f), []domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "x")}, draftTime)
		if err == nil || f.count("CreateServerDraft") != 0 {
			t.Fatalf("error = %v, creates = %d, want a refusal before any request", err, f.count("CreateServerDraft"))
		}
		if _, found := f.cache.PendingDraft(); found {
			t.Error("a refused save staged a marker")
		}
	})
}

func TestStoppedCreateNamesTheDraftAndBlocksAnotherCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	content := f.content(t, "ada@example.test", "s", "b")
	id := applicationtest.MessageID("server-draft")
	f.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, &appmail.PartialDraftSaveError{DraftID: id, Uncertain: true, Cause: errStopped}
	}
	files := []domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "first")}
	_, err := f.workflow.SaveNewDraft(ctx, content, files, draftTime)
	var partial *appmail.PartialDraftSaveError
	if !errors.As(err, &partial) || !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) || partial.DraftID != id {
		t.Fatalf("error = %v, want an uncertain partial save of the draft", err)
	}
	pending, found := f.cache.PendingDraft()
	if !found || pending.Phase() != domainmail.DraftSaveStepUncertain || pending.DraftID() != domainshared.Some(id) {
		t.Fatalf("marker = (%v, %v), want the step uncertain on the draft", pending.Phase(), found)
	}
	if _, err := f.workflow.SaveNewDraft(ctx, content, files, draftTime); !errors.Is(err, appmail.ErrDraftSaveAlreadyPending) {
		t.Fatalf("a second create error = %v, want ErrDraftSaveAlreadyPending", err)
	}
	if f.count("CreateServerDraft") != 1 {
		t.Fatalf("creates = %d, want 1: an uncertain step is never repeated", f.count("CreateServerDraft"))
	}
	restarted, found, err := f.restarted().LoadPendingDraftSave(ctx)
	if err != nil || !found || restarted.OperationID() != pending.OperationID() {
		t.Fatalf("the restarted workflow sees (%v, %v), want the same marker", found, err)
	}
}

func TestUpdateServerDraftWithFilesStagesAMarkerAndClearsItWhenConfirmed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	source := f.savedWith(t, f.content(t, "ada@example.test", "s", "b"), serverFileOf(t, "k1", "keep.txt", 5), serverFileOf(t, "k2", "drop.txt", 6))
	update := applicationtest.Must(domainmail.NewDraftFilesUpdate(source, f.content(t, "ada@example.test", "s", "b"),
		[]domainmail.OutgoingAttachment{outgoingFile(t, "new.txt", "123")}, []domainmail.AttachmentID{source.Attachments()[1].ID()}))
	var atDispatch domainmail.PendingDraftSave
	var found bool
	f.provider.OnWrite = func(method string) {
		if method == "UpdateServerDraft" {
			atDispatch, found = f.cache.PendingDraft()
		}
	}
	outcome, err := f.workflow.UpdateServerDraft(ctx, update)
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("UpdateServerDraft() = %+v, %v", outcome, err)
	}
	if !found || atDispatch.Phase() != domainmail.DraftSaveStepUncertain || !atDispatch.HasFiles() || atDispatch.DraftID() != domainshared.Some(source.MessageID()) {
		t.Fatalf("marker at dispatch = (%v, files %v, found %v)", atDispatch.Phase(), atDispatch.HasFiles(), found)
	}
	if names := fileNamesOf(outcome.Draft.Attachments()); len(names) != 2 || names[0] != "keep.txt" || names[1] != "new.txt" {
		t.Fatalf("draft files after the update = %v, want keep.txt and new.txt", names)
	}
	if _, still := f.cache.PendingDraft(); still {
		t.Error("a confirmed update left its marker")
	}
	if f.cache.WriteMarker(f.drafts) {
		t.Error("a confirmed update left the folder blocked")
	}
}

func fileNamesOf(files []domainmail.Attachment) []string {
	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Name())
	}
	return names
}

func TestUpdateServerDraftThatStopsIsReconciledByReadBeforeItContinues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	content := f.content(t, "ada@example.test", "s", "b")
	source := f.savedWith(t, content, serverFileOf(t, "k1", "keep.txt", 5))
	update := applicationtest.Must(domainmail.NewDraftFilesUpdate(source, content,
		[]domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "12345"), outgoingFile(t, "b.txt", "123456")}, nil))
	landed := f.savedWith(t, content, serverFileOf(t, "k1", "keep.txt", 5), serverFileOf(t, "u1", "a.txt", 5))
	f.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, &appmail.PartialDraftSaveError{DraftID: source.MessageID(), Uncertain: true, Cause: errStopped}
	}
	f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return landed, nil }

	_, err := f.workflow.UpdateServerDraft(ctx, update)
	if !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) || !errors.Is(err, appmail.ErrDraftSaveIncomplete) {
		t.Fatalf("error = %v, want an uncertain incomplete save", err)
	}
	pending, found := f.cache.PendingDraft()
	if !found || pending.Phase() != domainmail.DraftSaveStepUncertain {
		t.Fatalf("marker after the stop = (%v, %v), want the step uncertain", pending.Phase(), found)
	}

	// While the step is uncertain nothing else may write to this draft, or send it.
	retry := applicationtest.Must(domainmail.NewDraftFilesUpdate(source, content, update.Additions(), nil))
	if _, err := f.workflow.UpdateServerDraft(ctx, retry); !errors.Is(err, appmail.ErrFolderSyncRequired) {
		t.Fatalf("an update before the folder synced error = %v, want ErrFolderSyncRequired", err)
	}
	if err := f.cache.ClearFolderWriteSyncRequirement(ctx, f.drafts); err != nil {
		t.Fatal(err)
	}
	var needs *appmail.PendingDraftResolutionRequiredError
	if _, err := f.workflow.UpdateServerDraft(ctx, retry); !errors.As(err, &needs) {
		t.Fatalf("an update over an uncertain step error = %v, want PendingDraftResolutionRequiredError", err)
	}
	if _, err := f.workflow.SendSavedDraft(ctx, source, draftTime); err == nil || f.count("SendSavedDraft") != 0 {
		t.Fatalf("a send over an uncertain step error = %v, sends = %d, want a refusal", err, f.count("SendSavedDraft"))
	}
	if f.count("UpdateServerDraft") != 1 {
		t.Fatalf("provider updates = %d, want 1: nothing is replayed", f.count("UpdateServerDraft"))
	}

	// The marker survives a restart, and a read moves it to incomplete.
	restarted := f.restarted()
	reloaded, found, err := restarted.LoadPendingDraftSave(ctx)
	if err != nil || !found || reloaded.OperationID() != pending.OperationID() {
		t.Fatalf("the restarted workflow sees (%v, %v, %v), want the same marker", reloaded, found, err)
	}
	recovery, err := restarted.RecoverPendingDraftSave(ctx, pending.OperationID())
	if err != nil || recovery.Kind != appmail.DraftRecoveryFound || !recovery.StillPending {
		t.Fatalf("RecoverPendingDraftSave() = %+v, %v, want the draft found and still pending", recovery, err)
	}
	if got := fileNamesOf(recovery.Draft.Attachments()); len(got) != 2 || got[1] != "a.txt" {
		t.Fatalf("recovered files = %v, want keep.txt and the landed a.txt", got)
	}
	if after, _ := f.cache.PendingDraft(); after.Phase() != domainmail.DraftSaveIncomplete {
		t.Fatalf("marker after the read = %v, want incomplete", after.Phase())
	}
	// An incomplete draft is never sent.
	if _, err := restarted.SendSavedDraft(ctx, recovery.Draft.VersionedServerDraft, draftTime); err == nil || f.count("SendSavedDraft") != 0 {
		t.Fatalf("a send of an incomplete draft error = %v, sends = %d, want a refusal", err, f.count("SendSavedDraft"))
	}
}

func TestIncompleteDraftSaveIsFinishedByAnUpdateOrByAcceptingTheServerDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stoppedAt := func(t *testing.T) (*draftFixture, domainmail.VersionedServerDraft, domainmail.DraftContent) {
		f := newDraftFixture(t)
		content := f.content(t, "ada@example.test", "s", "b")
		server := f.savedWith(t, content, serverFileOf(t, "u1", "a.txt", 5))
		pending := domainmail.NewPendingDraftEdit(f.account, domainmail.NewDraftOperationID(), server.MessageID(),
			domainshared.None[string](), draftTime).WithFiles().ForDraft(server.MessageID(), false)
		f.cache.SeedPendingDraftSave(pending)
		f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return server, nil }
		return f, server, content
	}
	t.Run("the next save adopts the marker and a complete save clears it", func(t *testing.T) {
		t.Parallel()
		f, server, content := stoppedAt(t)
		update := applicationtest.Must(domainmail.NewDraftFilesUpdate(server, content, []domainmail.OutgoingAttachment{outgoingFile(t, "b.txt", "123456")}, nil))
		outcome, err := f.workflow.UpdateServerDraft(ctx, update)
		if err != nil {
			t.Fatalf("UpdateServerDraft() error = %v", err)
		}
		if got := fileNamesOf(outcome.Draft.Attachments()); len(got) != 2 {
			t.Fatalf("files = %v, want a.txt and b.txt", got)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a complete save left the marker")
		}
	})
	t.Run("finishing accepts a draft that equals the server", func(t *testing.T) {
		t.Parallel()
		f, server, _ := stoppedAt(t)
		if err := f.workflow.FinishDraftSave(ctx, server); err != nil {
			t.Fatalf("FinishDraftSave() error = %v", err)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("the accepted draft kept its marker")
		}
	})
	t.Run("finishing keeps the marker when the server differs", func(t *testing.T) {
		t.Parallel()
		f, server, content := stoppedAt(t)
		other := f.savedWith(t, content, serverFileOf(t, "u1", "a.txt", 5), serverFileOf(t, "u2", "c.txt", 7))
		f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) { return other, nil }
		if err := f.workflow.FinishDraftSave(ctx, server); !errors.Is(err, appmail.ErrDraftChanged) {
			t.Fatalf("FinishDraftSave() error = %v, want ErrDraftChanged", err)
		}
		if _, still := f.cache.PendingDraft(); !still {
			t.Error("a draft that differs lost its marker")
		}
	})
	t.Run("a discard clears the marker of the discarded draft", func(t *testing.T) {
		t.Parallel()
		f, server, _ := stoppedAt(t)
		if _, err := f.workflow.DiscardServerDraft(ctx, server.MessageID(), server.Version()); err != nil {
			t.Fatalf("DiscardServerDraft() error = %v", err)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a discarded draft kept its marker")
		}
	})
}

func TestSaveNewDraftConfirmsTheSizeTheServerReports(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	content := func(f *draftFixture) domainmail.DraftContent { return f.content(t, "ada@example.test", "s", "b") }
	files := []domainmail.OutgoingAttachment{outgoingFile(t, "a.txt", "12345"), outgoingFile(t, "b.txt", "123456789")}
	createdWith := func(f *draftFixture, served ...domainmail.Attachment) {
		f.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
			return f.savedWith(t, content(f), served...), nil
		}
	}
	t.Run("sizes with the Exchange overhead are the files that were uploaded", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		createdWith(f, serverFileOf(t, "1", "a.txt", 5+applicationtest.AttachSizeOverhead), serverFileOf(t, "2", "b.txt", 9+applicationtest.AttachSizeOverhead))
		outcome, err := f.workflow.SaveNewDraft(ctx, content(f), files, draftTime)
		if err != nil || outcome.MarkerErr != nil {
			t.Fatalf("SaveNewDraft() = %+v, %v", outcome, err)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a confirmed save left its marker")
		}
	})
	for name, served := range map[string][]domainmail.Attachment{
		"a file is missing":       {serverFileOf(t, "1", "a.txt", 5+applicationtest.AttachSizeOverhead)},
		"a file is truncated":     {serverFileOf(t, "1", "a.txt", 5+applicationtest.AttachSizeOverhead), serverFileOf(t, "2", "b.txt", 8)},
		"a file has another name": {serverFileOf(t, "1", "a.txt", 5+applicationtest.AttachSizeOverhead), serverFileOf(t, "2", "c.txt", 9+applicationtest.AttachSizeOverhead)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			createdWith(f, served...)
			_, err := f.workflow.SaveNewDraft(ctx, content(f), files, draftTime)
			var partial *appmail.PartialDraftSaveError
			if !errors.As(err, &partial) || !partial.Uncertain || partial.DraftID != f.saved(t, content(f)).MessageID() {
				t.Fatalf("error = %v, want an uncertain partial save of the created draft", err)
			}
			pending, found := f.cache.PendingDraft()
			if !found || pending.Phase() != domainmail.DraftSaveStepUncertain || pending.DraftID() != domainshared.Some(f.saved(t, content(f)).MessageID()) {
				t.Fatalf("marker = (%v, found %v), want the step uncertain on the created draft", pending.Phase(), found)
			}
			if _, err := f.workflow.SendSavedDraft(ctx, f.saved(t, content(f)), draftTime); err == nil || f.count("SendSavedDraft") != 0 {
				t.Fatalf("a send of the unconfirmed draft error = %v, sends = %d, want a refusal", err, f.count("SendSavedDraft"))
			}
		})
	}
}

func TestRecoveredCreateWithFilesStaysIncompleteAndIsNeverSent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	content := f.content(t, "ada@example.test", "s", "b")
	found := f.savedWith(t, content, serverFileOf(t, "u1", "a.txt", 5+applicationtest.AttachSizeOverhead))
	f.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) { return found, nil }
	pending := domainmail.NewPendingDraftSave(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime).WithFiles()
	f.cache.SeedPendingDraftSave(pending)

	recovery, err := f.restarted().RecoverPendingDraftSave(ctx, pending.OperationID())
	if err != nil || recovery.Kind != appmail.DraftRecoveryFound || !recovery.StillPending {
		t.Fatalf("RecoverPendingDraftSave() = %+v, %v, want the draft found and still pending", recovery, err)
	}
	after, still := f.cache.PendingDraft()
	if !still || after.Phase() != domainmail.DraftSaveIncomplete || after.DraftID() != domainshared.Some(found.MessageID()) || !after.HasFiles() {
		t.Fatalf("marker after recovery = (%v, draft %v, found %v), want incomplete on the recovered draft", after.Phase(), after.DraftID(), still)
	}
	if _, err := f.restarted().SendSavedDraft(ctx, found, draftTime); err == nil || f.count("SendSavedDraft") != 0 {
		t.Fatalf("a send of the recovered draft error = %v, sends = %d, want a refusal", err, f.count("SendSavedDraft"))
	}
}

func TestRecoveredCreateWithoutFilesClearsItsMarker(t *testing.T) {
	t.Parallel()
	f := newDraftFixture(t)
	found := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
	f.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) { return found, nil }
	pending := domainmail.NewPendingDraftSave(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime)
	f.cache.SeedPendingDraftSave(pending)
	recovery, err := f.restarted().RecoverPendingDraftSave(context.Background(), pending.OperationID())
	if err != nil || recovery.Kind != appmail.DraftRecoveryFound || recovery.StillPending {
		t.Fatalf("RecoverPendingDraftSave() = %+v, %v, want the draft found and the save settled", recovery, err)
	}
	if _, still := f.cache.PendingDraft(); still {
		t.Error("a save without files kept its marker although the draft was found")
	}
}

func TestUpdateServerDraftConfirmsFilesBySizeAndNeedsRemovalsGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	setup := func(t *testing.T) (*draftFixture, domainmail.DraftUpdate, domainmail.DraftContent, domainmail.VersionedServerDraft) {
		f := newDraftFixture(t)
		content := f.content(t, "ada@example.test", "s", "b")
		source := f.savedWith(t, content, serverFileOf(t, "old", "report.txt", 5+applicationtest.AttachSizeOverhead))
		update := applicationtest.Must(domainmail.NewDraftFilesUpdate(source, content,
			[]domainmail.OutgoingAttachment{outgoingFile(t, "report.txt", "1234567")}, []domainmail.AttachmentID{source.Attachments()[0].ID()}))
		return f, update, content, source
	}
	t.Run("a replaced file read back with the overhead is confirmed", func(t *testing.T) {
		t.Parallel()
		f, update, _, _ := setup(t)
		outcome, err := f.workflow.UpdateServerDraft(ctx, update)
		if err != nil || outcome.CacheErr != nil {
			t.Fatalf("UpdateServerDraft() = %+v, %v", outcome, err)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a confirmed update left its marker")
		}
	})
	for name, served := range map[string]func(source domainmail.VersionedServerDraft) []domainmail.Attachment{
		"the delete and the upload both failed": func(source domainmail.VersionedServerDraft) []domainmail.Attachment {
			return []domainmail.Attachment{serverFileOf(t, "old", "report.txt", 7+applicationtest.AttachSizeOverhead)}
		},
		"the upload is truncated": func(domainmail.VersionedServerDraft) []domainmail.Attachment {
			return []domainmail.Attachment{serverFileOf(t, "new", "report.txt", 3)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, update, content, source := setup(t)
			f.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
				return f.savedWith(t, content, served(source)...), nil
			}
			_, err := f.workflow.UpdateServerDraft(ctx, update)
			var partial *appmail.PartialDraftSaveError
			if !errors.As(err, &partial) {
				t.Fatalf("error = %v, want a partial save", err)
			}
			if pending, found := f.cache.PendingDraft(); !found || pending.Phase() != domainmail.DraftSaveStepUncertain {
				t.Fatalf("marker = (%v, %v), want the step uncertain", pending.Phase(), found)
			}
		})
	}
}
