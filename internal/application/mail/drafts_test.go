package mail_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var draftTime = time.Date(2030, 4, 2, 9, 0, 0, 0, time.UTC)

// draftFixture is a synced account with a Drafts folder and one alias.
type draftFixture struct {
	*mailFixture
	drafts domainmail.FolderReference
}

func newDraftFixture(t *testing.T) *draftFixture {
	t.Helper()
	f := newMailFixture(t)
	drafts := applicationtest.FolderRef(f.account, "drafts")
	f.provider.Folders = append(f.provider.Folders, applicationtest.Folder(drafts, domainshared.Some(domainmail.FolderKindDrafts)))
	f.provider.WellKnown[domainmail.FolderKindDrafts] = drafts
	f.provider.Senders = []domainmail.Recipient{recipientOf("ada@example.test"), recipientOf("billing@example.test")}
	f.synced(t)
	return &draftFixture{mailFixture: f, drafts: drafts}
}

func (f *draftFixture) content(t *testing.T, to, subject, body string) domainmail.DraftContent {
	t.Helper()
	var recipients []domainmail.Recipient
	if to != "" {
		recipients = append(recipients, recipientOf(to))
	}
	content, err := domainmail.NewDraftContent(recipients, nil, nil, subject, domainmail.NewPlainTextBody(body), domainshared.None[domainmail.Recipient]())
	if err != nil {
		t.Fatalf("NewDraftContent() error = %v", err)
	}
	return content
}

func (f *draftFixture) withFrom(t *testing.T, content domainmail.DraftContent, from string) domainmail.DraftContent {
	t.Helper()
	updated, err := domainmail.NewDraftContent(content.To(), content.Cc(), content.Bcc(), content.Subject(), content.Body(), domainshared.Some(recipientOf(from)))
	if err != nil {
		t.Fatal(err)
	}
	return updated
}

// saved is a draft the server holds at version v1.
func (f *draftFixture) saved(t *testing.T, content domainmail.DraftContent) domainmail.VersionedServerDraft {
	t.Helper()
	return applicationtest.ServerDraft(f.account, applicationtest.MessageID("draft-1"), "v1", content)
}

func (f *draftFixture) cacheDraftRow(id domainshared.MessageID, isDraft domainshared.Option[bool], folder domainmail.FolderReference) {
	message := applicationtest.Message(folder, id, domainmail.ReadStateRead)
	f.cache.SeedMessage(domainmail.NewMessage(folder, id, message.Metadata().WithIsDraft(isDraft)), domainshared.None[domainmail.MessageBody]())
}

func (f *draftFixture) count(call string) int {
	return len(slices.DeleteFunc(f.provider.Calls(), func(c string) bool { return c != call }))
}

func TestSaveNewDraftStagesTheMarkerBeforeTheSingleRequestThenClearsIt(t *testing.T) {
	t.Parallel()
	f := newDraftFixture(t)
	content := f.content(t, "ada@example.test", "Synthetic subject", "Synthetic body")
	var markerAtDispatch domainmail.PendingDraftCreation
	var markerFound bool
	f.provider.OnWrite = func(method string) {
		if method == "CreateServerDraft" {
			markerAtDispatch, markerFound = f.cache.PendingDraft()
		}
	}

	outcome, err := f.workflow.SaveNewDraft(context.Background(), content, draftTime)
	if err != nil || outcome.MarkerErr != nil {
		t.Fatalf("SaveNewDraft() = %+v, %v", outcome, err)
	}
	if !markerFound {
		t.Fatal("no creation marker was committed before the provider request")
	}
	if got := f.provider.DraftOperations(); len(got) != 1 || got[0] != markerAtDispatch.OperationID() {
		t.Fatalf("operation IDs sent = %v, want the staged marker's one", got)
	}
	if subject, ok := markerAtDispatch.Subject().Get(); !ok || subject != "Synthetic subject" || markerAtDispatch.AccountID() != f.account {
		t.Errorf("marker = %v, want this account and the subject", markerAtDispatch)
	}
	if _, found := f.cache.PendingDraft(); found {
		t.Error("a confirmed draft left its marker behind")
	}
	if outcome.Draft.MessageID() != applicationtest.MessageID("server-draft") || !outcome.Draft.Content().Equal(content) {
		t.Errorf("outcome draft = %v, want the server's draft", outcome.Draft)
	}
	if got := f.provider.CreatedDrafts(); len(got) != 1 || !got[0].Equal(content) {
		t.Errorf("provider received %d drafts, want exactly the composed one", len(got))
	}
	if f.count("CreateServerDraft") != 1 {
		t.Errorf("create requests = %d, want 1", f.count("CreateServerDraft"))
	}
}

func TestSaveNewDraftKeepsNoSubjectInTheMarkerWhenTheDraftHasNone(t *testing.T) {
	t.Parallel()
	f := newDraftFixture(t)
	var marker domainmail.PendingDraftCreation
	f.provider.OnWrite = func(string) { marker, _ = f.cache.PendingDraft() }
	if _, err := f.workflow.SaveNewDraft(context.Background(), f.content(t, "", "", ""), draftTime); err != nil {
		t.Fatalf("SaveNewDraft() error = %v: an empty draft must be saveable", err)
	}
	if marker.Subject().IsSome() {
		t.Errorf("marker subject = %v, want none for an empty subject", marker.Subject())
	}
}

func TestSaveNewDraftRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *draftFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend, domainaccount.MailActionMove)
			_, err := f.workflow.SaveNewDraft(ctx, f.content(t, "ada@example.test", "s", "b"), draftTime)
			return err
		}},
		"alias capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSaveDraft, domainaccount.MailActionSend)
			_, err := f.workflow.SaveNewDraft(ctx, f.withFrom(t, f.content(t, "", "s", "b"), "billing@example.test"), draftTime)
			return err
		}},
		"sender not verified": {appmail.ErrSenderNotAllowed, func(f *draftFixture) error {
			_, err := f.workflow.SaveNewDraft(ctx, f.withFrom(t, f.content(t, "", "s", "b"), "stranger@example.test"), draftTime)
			return err
		}},
		"an unresolved creation": {appmail.ErrDraftCreationAlreadyPending, func(f *draftFixture) error {
			f.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime))
			_, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime)
			return err
		}},
		"the account is busy": {appshared.ErrOperationInProgress, func(f *draftFixture) error {
			reservation, err := f.reservations.ReserveAccount(f.account)
			if err != nil {
				t.Fatal(err)
			}
			defer reservation.Release()
			_, err = f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if f.count("CreateServerDraft") != 0 {
				t.Error("the provider was asked to create a draft")
			}
			if marker, found := f.cache.PendingDraft(); found && name != "an unresolved creation" {
				t.Errorf("a refused save left a marker: %v", marker)
			}
		})
	}
}

func TestSaveNewDraftTellsWhichCreationIsPending(t *testing.T) {
	t.Parallel()
	f := newDraftFixture(t)
	pending := domainmail.NewPendingDraftCreation(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime)
	f.cache.SeedPendingDraftCreation(pending)
	_, err := f.workflow.SaveNewDraft(context.Background(), f.content(t, "", "s", "b"), draftTime)
	var required *appmail.PendingDraftResolutionRequiredError
	if !errors.As(err, &required) || required.Pending.OperationID() != pending.OperationID() {
		t.Fatalf("error = %v, want a *PendingDraftResolutionRequiredError for the stored marker", err)
	}
}

func TestSaveNewDraftOutcomes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		providerErr error
		keepsMarker bool
		wantErr     error
	}{
		"definite rejection":   {appmail.ErrDraftSaveRejected, false, appmail.ErrDraftSaveRejected},
		"access denied":        {appshared.ErrAccessDenied, false, appshared.ErrAccessDenied},
		"unknown outcome":      {appmail.ErrDraftSaveOutcomeUnknown, true, appmail.ErrDraftSaveOutcomeUnknown},
		"cancelled after send": {context.Canceled, true, appmail.ErrDraftSaveOutcomeUnknown},
		"deadline after send":  {context.DeadlineExceeded, true, appmail.ErrDraftSaveOutcomeUnknown},
		"wrapped unknown":      {errors.Join(errors.New("transport"), appmail.ErrDraftSaveOutcomeUnknown), true, appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
				return domainmail.VersionedServerDraft{}, tc.providerErr
			}
			_, err := f.workflow.SaveNewDraft(ctx, f.content(t, "ada@example.test", "s", "b"), draftTime)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if _, found := f.cache.PendingDraft(); found != tc.keepsMarker {
				t.Errorf("marker kept = %v, want %v", found, tc.keepsMarker)
			}
			if f.count("CreateServerDraft") != 1 {
				t.Errorf("create requests = %d, want 1: an uncertain create is never retried", f.count("CreateServerDraft"))
			}
			if tc.keepsMarker {
				// Another save is blocked until the marker is resolved.
				_, again := f.workflow.SaveNewDraft(ctx, f.content(t, "ada@example.test", "s", "b"), draftTime)
				if !errors.Is(again, appmail.ErrDraftCreationAlreadyPending) || f.count("CreateServerDraft") != 1 {
					t.Errorf("second save = %v after %d creates, want it refused without a request", again, f.count("CreateServerDraft"))
				}
			}
		})
	}
}

func TestSaveNewDraftTreatsAForeignOrEmptyConfirmationAsUnknown(t *testing.T) {
	t.Parallel()
	for name, draft := range map[string]func(f *draftFixture) domainmail.VersionedServerDraft{
		"another account": func(f *draftFixture) domainmail.VersionedServerDraft {
			return applicationtest.ServerDraft(applicationtest.AccountID("other"), applicationtest.MessageID("x"), "v1", f.content(t, "", "", ""))
		},
		"no draft": func(*draftFixture) domainmail.VersionedServerDraft { return domainmail.VersionedServerDraft{} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
				return draft(f), nil
			}
			_, err := f.workflow.SaveNewDraft(context.Background(), f.content(t, "", "s", "b"), draftTime)
			if !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) {
				t.Fatalf("error = %v, want ErrDraftSaveOutcomeUnknown", err)
			}
			if _, found := f.cache.PendingDraft(); !found {
				t.Error("an unusable confirmation cleared the marker")
			}
		})
	}
}

func TestSaveNewDraftReportsMarkersItCannotClear(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("confirmed", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("ClearPendingDraftCreation", errors.New("cache failed"))
		outcome, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime)
		if err != nil || outcome.MarkerErr == nil || outcome.Draft.MessageID().Value() == "" {
			t.Fatalf("SaveNewDraft() = %+v, %v, want the draft with a marker error", outcome, err)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("ClearPendingDraftCreation", errors.New("cache failed"))
		f.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveRejected
		}
		_, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime)
		var stuck *appmail.RejectedDraftNeedsResolutionError
		if !errors.As(err, &stuck) || !errors.Is(err, appmail.ErrDraftSaveRejected) {
			t.Fatalf("error = %v, want a *RejectedDraftNeedsResolutionError wrapping the rejection", err)
		}
	})
	t.Run("the marker cannot be staged", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("StagePendingDraftCreation", errors.New("cache failed"))
		if _, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime); err == nil {
			t.Fatal("SaveNewDraft() succeeded without a durable marker")
		}
		if f.count("CreateServerDraft") != 0 {
			t.Error("the provider request was sent without a durable marker")
		}
	})
}

func TestRecoverPendingDraftCreation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stage := func(f *draftFixture) domainmail.PendingDraftCreation {
		pending := domainmail.NewPendingDraftCreation(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime)
		f.cache.SeedPendingDraftCreation(pending)
		return pending
	}
	t.Run("one match clears the marker and binds the draft", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		pending := stage(f)
		found := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
		var asked domainmail.DraftOperationID
		f.provider.RecoverDraftFn = func(op domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
			asked = op
			return found, nil
		}
		recovery, err := f.workflow.RecoverPendingDraftCreation(ctx, pending.OperationID())
		if err != nil || recovery.Kind != appmail.DraftRecoveryFound || recovery.MarkerErr != nil || recovery.Draft.MessageID() != found.MessageID() {
			t.Fatalf("RecoverPendingDraftCreation() = %+v, %v", recovery, err)
		}
		if asked != pending.OperationID() {
			t.Error("the lookup did not use the marker's operation ID")
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a found draft left its marker behind")
		}
		// The next save updates the recovered draft in place: no second create.
		updated := f.content(t, "ada@example.test", "s", "b changed")
		update, err := domainmail.NewDraftUpdate(recovery.Draft, updated)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.workflow.UpdateServerDraft(ctx, update); err != nil {
			t.Fatalf("UpdateServerDraft() error = %v", err)
		}
		if f.count("CreateServerDraft") != 0 {
			t.Error("recovery was followed by a create, which duplicates the draft")
		}
	})
	t.Run("no match clears the marker so saving again is safe", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		pending := stage(f)
		recovery, err := f.workflow.RecoverPendingDraftCreation(ctx, pending.OperationID())
		if err != nil || recovery.Kind != appmail.DraftRecoveryNotCreated || recovery.MarkerErr != nil {
			t.Fatalf("RecoverPendingDraftCreation() = %+v, %v", recovery, err)
		}
		if _, still := f.cache.PendingDraft(); still {
			t.Error("a complete empty lookup left the marker behind")
		}
		if _, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "s", "b"), draftTime); err != nil {
			t.Fatalf("saving after a not-created recovery failed: %v", err)
		}
	})
	t.Run("an error or an ambiguous result keeps the marker", func(t *testing.T) {
		t.Parallel()
		for name, providerErr := range map[string]error{
			"several matches": appmail.ErrDraftSaveOutcomeUnknown,
			"lookup failed":   appshared.ErrServiceUnavailable,
			"cancelled":       context.Canceled,
		} {
			f := newDraftFixture(t)
			pending := stage(f)
			f.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
				return domainmail.VersionedServerDraft{}, providerErr
			}
			_, err := f.workflow.RecoverPendingDraftCreation(ctx, pending.OperationID())
			if !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) {
				t.Errorf("%s: error = %v, want ErrDraftSaveOutcomeUnknown", name, err)
			}
			if _, still := f.cache.PendingDraft(); !still {
				t.Errorf("%s: the marker was cleared without a conclusive lookup", name)
			}
		}
	})
	t.Run("refusals", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		if _, err := f.workflow.RecoverPendingDraftCreation(ctx, domainmail.NewDraftOperationID()); !errors.Is(err, appmail.ErrPendingDraftCreationNotFound) {
			t.Errorf("no marker: error = %v, want ErrPendingDraftCreationNotFound", err)
		}
		stage(f)
		var required *appmail.PendingDraftResolutionRequiredError
		if _, err := f.workflow.RecoverPendingDraftCreation(ctx, domainmail.NewDraftOperationID()); !errors.As(err, &required) {
			t.Errorf("another operation: error = %v, want a *PendingDraftResolutionRequiredError", err)
		}
		f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)
		if _, err := f.workflow.RecoverPendingDraftCreation(ctx, domainmail.NewDraftOperationID()); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("capability missing: error = %v", err)
		}
		if f.count("RecoverServerDraftCreation") != 0 {
			t.Error("a refused recovery reached the provider")
		}
	})
	t.Run("a marker that cannot be cleared is reported", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		pending := stage(f)
		f.cache.Fail("ClearPendingDraftCreation", errors.New("cache failed"))
		recovery, err := f.workflow.RecoverPendingDraftCreation(ctx, pending.OperationID())
		if err != nil || recovery.MarkerErr == nil || recovery.Kind != appmail.DraftRecoveryNotCreated {
			t.Fatalf("RecoverPendingDraftCreation() = %+v, %v, want a marker error", recovery, err)
		}
	})
}

func TestDismissPendingDraftCreation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	if err := f.workflow.DismissPendingDraftCreation(ctx, domainmail.NewDraftOperationID()); err != nil {
		t.Fatalf("dismissing an absent marker = %v, want nil", err)
	}
	pending := domainmail.NewPendingDraftCreation(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime)
	f.cache.SeedPendingDraftCreation(pending)
	var required *appmail.PendingDraftResolutionRequiredError
	if err := f.workflow.DismissPendingDraftCreation(ctx, domainmail.NewDraftOperationID()); !errors.As(err, &required) {
		t.Fatalf("dismissing another marker = %v, want a *PendingDraftResolutionRequiredError", err)
	}
	if _, still := f.cache.PendingDraft(); !still {
		t.Fatal("a mismatched dismiss removed the marker")
	}
	if err := f.workflow.DismissPendingDraftCreation(ctx, pending.OperationID()); err != nil {
		t.Fatalf("DismissPendingDraftCreation() error = %v", err)
	}
	if _, still := f.cache.PendingDraft(); still {
		t.Error("the marker survived a dismiss")
	}
	if f.writes()+f.count("CreateServerDraft")+f.count("RecoverServerDraftCreation") != 0 {
		t.Error("dismissing sent a request")
	}
}

func TestUpdateServerDraftCommitsTheFolderMarkerBeforeDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	source := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
	update, err := domainmail.NewDraftUpdate(source, f.content(t, "ada@example.test", "s2", "b"))
	if err != nil {
		t.Fatal(err)
	}
	var markerAtDispatch bool
	f.provider.OnWrite = func(method string) {
		if method == "UpdateServerDraft" {
			markerAtDispatch = f.cache.WriteMarker(f.drafts)
		}
	}
	outcome, err := f.workflow.UpdateServerDraft(ctx, update)
	if err != nil || outcome.CacheErr != nil {
		t.Fatalf("UpdateServerDraft() = %+v, %v", outcome, err)
	}
	if !markerAtDispatch {
		t.Error("the Drafts write marker was not committed before the request")
	}
	if f.cache.WriteMarker(f.drafts) {
		t.Error("a confirmed update left the folder blocked")
	}
	if got := f.provider.DraftUpdates(); len(got) != 1 || got[0].Source().Version() != source.Version() {
		t.Errorf("provider updates = %d, want one that names the source version", len(got))
	}
	if outcome.Draft.MessageID() != source.MessageID() || outcome.Draft.Version().Value() != "v2" {
		t.Errorf("outcome draft = %v, want the same message at the new version", outcome.Draft)
	}
}

func TestUpdateServerDraftOutcomes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		providerErr error
		keepsMarker bool
		wantErr     error
	}{
		"draft changed":   {appmail.ErrDraftChanged, false, appmail.ErrDraftChanged},
		"rejected":        {appmail.ErrDraftSaveRejected, false, appmail.ErrDraftSaveRejected},
		"not editable":    {appmail.ErrDraftNotEditable, false, appmail.ErrDraftNotEditable},
		"unknown outcome": {appmail.ErrDraftSaveOutcomeUnknown, true, appmail.ErrDraftSaveOutcomeUnknown},
		"cancelled":       {context.Canceled, true, appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
				return domainmail.VersionedServerDraft{}, tc.providerErr
			}
			update, err := domainmail.NewDraftUpdate(f.saved(t, f.content(t, "ada@example.test", "s", "b")), f.content(t, "ada@example.test", "s2", "b"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.workflow.UpdateServerDraft(ctx, update); !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if got := f.cache.WriteMarker(f.drafts); got != tc.keepsMarker {
				t.Errorf("folder marker = %v, want %v", got, tc.keepsMarker)
			}
			if tc.keepsMarker {
				if _, again := f.workflow.UpdateServerDraft(ctx, update); !errors.Is(again, appmail.ErrFolderSyncRequired) {
					t.Errorf("update after an uncertain one = %v, want ErrFolderSyncRequired", again)
				}
			}
			if f.count("UpdateServerDraft") != 1 {
				t.Errorf("update requests = %d, want 1: a draft write is never retried", f.count("UpdateServerDraft"))
			}
		})
	}
}

func TestUpdateServerDraftRefusals(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *draftFixture, update domainmail.DraftUpdate) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture, u domainmail.DraftUpdate) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)
			_, err := f.workflow.UpdateServerDraft(ctx, u)
			return err
		}},
		"folder blocked": {appmail.ErrFolderSyncRequired, func(f *draftFixture, u domainmail.DraftUpdate) error {
			if err := f.cache.RequireFolderWriteSync(ctx, f.drafts); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.UpdateServerDraft(ctx, u)
			return err
		}},
		"account must sync": {appmail.ErrAccountSyncRequired, func(f *draftFixture, u domainmail.DraftUpdate) error {
			f.recovery.MarkMailSyncRequired()
			_, err := f.workflow.UpdateServerDraft(ctx, u)
			return err
		}},
		"no Drafts folder is cached": {appmail.ErrFolderNotFound, func(f *draftFixture, u domainmail.DraftUpdate) error {
			f.cache.SeedFolders(applicationtest.Folder(f.inbox, domainshared.Some(domainmail.FolderKindInbox)))
			_, err := f.workflow.UpdateServerDraft(ctx, u)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *draftFixture, _ domainmail.DraftUpdate) error {
			other := applicationtest.ServerDraft(applicationtest.AccountID("other"), applicationtest.MessageID("d"), "v1", f.content(t, "", "", ""))
			update, err := domainmail.NewDraftUpdate(other, f.content(t, "", "changed", ""))
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.workflow.UpdateServerDraft(ctx, update)
			return err
		}},
		"sender not verified": {appmail.ErrSenderNotAllowed, func(f *draftFixture, u domainmail.DraftUpdate) error {
			update, err := domainmail.NewDraftUpdate(u.Source(), f.withFrom(t, u.Updated(), "stranger@example.test"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.workflow.UpdateServerDraft(ctx, update)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			update, err := domainmail.NewDraftUpdate(f.saved(t, f.content(t, "ada@example.test", "s", "b")), f.content(t, "ada@example.test", "s2", "b"))
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.do(f, update); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if f.count("UpdateServerDraft") != 0 {
				t.Error("the provider received a refused update")
			}
			if name != "folder blocked" && f.cache.WriteMarker(f.drafts) {
				t.Error("a refused update left a marker")
			}
		})
	}
}

func TestDiscardServerDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	version, err := domainmail.NewDraftVersion("v1")
	if err != nil {
		t.Fatal(err)
	}
	id := applicationtest.MessageID("draft-1")

	t.Run("confirmed removes the cached row and the marker together", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
		var markerAtDispatch, rowAtDispatch bool
		f.provider.OnWrite = func(method string) {
			if method == "DiscardServerDraft" {
				markerAtDispatch = f.cache.WriteMarker(f.drafts)
				_, _, rowAtDispatch = f.cache.Entry(f.drafts, id)
			}
		}
		outcome, err := f.workflow.DiscardServerDraft(ctx, id, version)
		if err != nil || outcome.CacheErr != nil {
			t.Fatalf("DiscardServerDraft() = %+v, %v", outcome, err)
		}
		if !markerAtDispatch || !rowAtDispatch {
			t.Errorf("at dispatch marker = %v, row cached = %v, want both true", markerAtDispatch, rowAtDispatch)
		}
		if _, _, found := f.cache.Entry(f.drafts, id); found || f.cache.WriteMarker(f.drafts) {
			t.Error("the confirmed discard left a row or a marker")
		}
	})
	t.Run("confirmed with no cached row clears the marker", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		outcome, err := f.workflow.DiscardServerDraft(ctx, id, version)
		if err != nil || outcome.CacheErr != nil {
			t.Fatalf("DiscardServerDraft() = %+v, %v", outcome, err)
		}
		if f.cache.WriteMarker(f.drafts) {
			t.Error("an uncached discard left the folder blocked")
		}
	})
	t.Run("the server's version is what the provider sees", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.provider.DiscardServerDraftFn = func(got domainshared.MessageID, v domainmail.DraftVersion) error {
			if got != id || !v.Equal(version) {
				t.Errorf("provider got (%v, %v), want the composer's draft and version", got, v)
			}
			return nil
		}
		if _, err := f.workflow.DiscardServerDraft(ctx, id, version); err != nil {
			t.Fatal(err)
		}
	})
	for name, tc := range map[string]struct {
		providerErr error
		keepsMarker bool
		keepsRow    bool
		wantErr     error
	}{
		"draft changed":   {appmail.ErrDraftChanged, false, true, appmail.ErrDraftChanged},
		"rejected":        {appmail.ErrDraftDiscardRejected, false, true, appmail.ErrDraftDiscardRejected},
		"unknown outcome": {appmail.ErrDraftDiscardOutcomeUnknown, true, true, appmail.ErrDraftDiscardOutcomeUnknown},
		"cancelled":       {context.Canceled, true, true, appmail.ErrDraftDiscardOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
			f.provider.DiscardServerDraftFn = func(domainshared.MessageID, domainmail.DraftVersion) error { return tc.providerErr }
			if _, err := f.workflow.DiscardServerDraft(ctx, id, version); !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if got := f.cache.WriteMarker(f.drafts); got != tc.keepsMarker {
				t.Errorf("folder marker = %v, want %v", got, tc.keepsMarker)
			}
			if _, _, found := f.cache.Entry(f.drafts, id); found != tc.keepsRow {
				t.Errorf("cached row present = %v, want %v until a sync decides", found, tc.keepsRow)
			}
			if f.count("DiscardServerDraft") != 1 {
				t.Errorf("discard requests = %d, want 1", f.count("DiscardServerDraft"))
			}
		})
	}
	t.Run("refused without the capability", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionDelete)
		if _, err := f.workflow.DiscardServerDraft(ctx, id, version); !errors.Is(err, appshared.ErrUnsupportedOperation) || f.count("DiscardServerDraft") != 0 {
			t.Errorf("error = %v with %d requests, want a refusal before any request", err, f.count("DiscardServerDraft"))
		}
	})
}

func TestSendSavedDraftStagesTheMarkerBeforeTheSingleRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDraftFixture(t)
	content, err := domainmail.NewDraftContent(
		[]domainmail.Recipient{recipientOf("ada@example.test")},
		[]domainmail.Recipient{recipientOf("cc@example.test")},
		[]domainmail.Recipient{recipientOf("bcc@example.test")},
		"Synthetic subject", domainmail.NewPlainTextBody("b"), domainshared.None[domainmail.Recipient]())
	if err != nil {
		t.Fatal(err)
	}
	draft := f.saved(t, content)
	f.cacheDraftRow(draft.MessageID(), domainshared.Some(true), f.drafts)
	var staged domainmail.PendingSend
	var stagedFound bool
	f.provider.OnWrite = func(method string) {
		if method == "SendSavedDraft" {
			staged, stagedFound = f.cache.Pending()
		}
	}
	outcome, err := f.workflow.SendSavedDraft(ctx, draft, draftTime)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("SendSavedDraft() = %+v, %v", outcome, err)
	}
	if !stagedFound || staged.Target().Kind() != domainmail.SendTargetSavedDraft {
		t.Fatalf("staged marker = %v (found %v), want a saved-draft marker before the request", staged, stagedFound)
	}
	if id, ok := staged.Phase().DraftID().Get(); !ok || id != draft.MessageID() || staged.Phase().Kind() != domainmail.PhaseSendMayHaveDispatched {
		t.Errorf("staged phase = %v, want send-may-have-dispatched with the draft ID", staged.Phase())
	}
	if got := staged.Target().Recipients(); len(got) != 3 {
		t.Errorf("staged recipients = %d, want To, Cc and Bcc", len(got))
	}
	if subject, ok := staged.Target().Subject().Get(); !ok || subject != "Synthetic subject" {
		t.Errorf("staged subject = %v", staged.Target().Subject())
	}
	if _, found := f.cache.Pending(); found {
		t.Error("an accepted send left its marker behind")
	}
	if _, _, found := f.cache.Entry(f.drafts, draft.MessageID()); found {
		t.Error("the sent draft is still cached in Drafts")
	}
	if f.count("SendSavedDraft") != 1 {
		t.Errorf("send requests = %d, want 1", f.count("SendSavedDraft"))
	}
}

func TestSendSavedDraftRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *draftFixture) error
	}{
		"no recipient": {domainmail.ErrEmptyRecipients, func(f *draftFixture) error {
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "", "s", "b")), draftTime)
			return err
		}},
		"no subject": {domainmail.ErrEmptySubject, func(f *draftFixture) error {
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "", "b")), draftTime)
			return err
		}},
		"save-draft capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
			return err
		}},
		"send capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSaveDraft)
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
			return err
		}},
		"alias capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSaveDraft, domainaccount.MailActionSend)
			content := f.withFrom(t, f.content(t, "ada@example.test", "s", "b"), "billing@example.test")
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, content), draftTime)
			return err
		}},
		"sender not verified": {appmail.ErrSenderNotAllowed, func(f *draftFixture) error {
			content := f.withFrom(t, f.content(t, "ada@example.test", "s", "b"), "stranger@example.test")
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, content), draftTime)
			return err
		}},
		"an unresolved send": {appmail.ErrSendAlreadyPending, func(f *draftFixture) error {
			pending, err := domainmail.NewPendingSavedDraft(f.account, applicationtest.MessageID("earlier"),
				domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: draftTime},
				[]domainmail.Recipient{recipientOf("ada@example.test")}, domainshared.None[string]())
			if err != nil {
				t.Fatal(err)
			}
			f.cache.SeedPendingSend(pending)
			_, err = f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
			return err
		}},
		"an unresolved draft creation": {appmail.ErrDraftCreationAlreadyPending, func(f *draftFixture) error {
			f.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime))
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *draftFixture) error {
			other := applicationtest.ServerDraft(applicationtest.AccountID("other"), applicationtest.MessageID("d"), "v1", f.content(t, "ada@example.test", "s", "b"))
			_, err := f.workflow.SendSavedDraft(ctx, other, draftTime)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if f.count("SendSavedDraft") != 0 {
				t.Error("the provider was asked to send a refused draft")
			}
			if pending, found := f.cache.Pending(); found && name != "an unresolved send" {
				t.Errorf("a refused send left a marker: %v", pending)
			}
		})
	}
}

func TestSendSavedDraftOutcomes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("a definite rejection clears the marker", func(t *testing.T) {
		t.Parallel()
		for name, providerErr := range map[string]error{
			"draft changed": appmail.ErrDraftChanged,
			"rejected":      appmail.ErrSendRejected,
			"no permission": appmail.ErrSendPermissionRequired,
			"sender":        appmail.ErrSenderRejected,
		} {
			f := newDraftFixture(t)
			f.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return providerErr }
			_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
			if !errors.Is(err, providerErr) {
				t.Errorf("%s: error = %v, want it to wrap %v", name, err, providerErr)
			}
			if _, found := f.cache.Pending(); found {
				t.Errorf("%s: the marker survived a definite rejection", name)
			}
			if f.cache.WriteMarker(f.drafts) {
				t.Errorf("%s: a rejection blocked the Drafts folder", name)
			}
			if f.count("SendSavedDraft") != 1 {
				t.Errorf("%s: send requests = %d, want 1", name, f.count("SendSavedDraft"))
			}
		}
	})
	t.Run("an uncertain outcome keeps the marker and blocks Drafts", func(t *testing.T) {
		t.Parallel()
		for name, providerErr := range map[string]error{
			"unknown":   appmail.ErrSendOutcomeUnknown,
			"cancelled": context.Canceled,
			"deadline":  context.DeadlineExceeded,
		} {
			f := newDraftFixture(t)
			f.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return providerErr }
			draft := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
			outcome, err := f.workflow.SendSavedDraft(ctx, draft, draftTime)
			if err != nil || outcome.Kind != appmail.SendOutcomeUnknown || outcome.Pending.Target().Kind() != domainmail.SendTargetSavedDraft {
				t.Fatalf("%s: SendSavedDraft() = %+v, %v, want an unknown outcome with the marker", name, outcome, err)
			}
			if _, found := f.cache.Pending(); !found {
				t.Errorf("%s: the marker was cleared after an uncertain send", name)
			}
			if !f.cache.WriteMarker(f.drafts) {
				t.Errorf("%s: the Drafts folder was not blocked until a sync", name)
			}
			again, err := f.workflow.SendSavedDraft(ctx, draft, draftTime)
			if !errors.Is(err, appmail.ErrSendAlreadyPending) || again.Kind != 0 || f.count("SendSavedDraft") != 1 {
				t.Errorf("%s: second send = %+v, %v after %d requests, want it refused", name, again, err, f.count("SendSavedDraft"))
			}
		}
	})
	t.Run("an uncertain outcome still blocks writes when the folder marker cannot be stored", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("RequireFolderWriteSync", errors.New("cache failed"))
		f.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return appmail.ErrSendOutcomeUnknown }
		if _, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime); err != nil {
			t.Fatal(err)
		}
		update, err := domainmail.NewDraftUpdate(f.saved(t, f.content(t, "ada@example.test", "s", "b")), f.content(t, "ada@example.test", "s2", "b"))
		if err != nil {
			t.Fatal(err)
		}
		f.cache.Fail("RequireFolderWriteSync", nil)
		if _, err := f.workflow.UpdateServerDraft(ctx, update); !errors.Is(err, appmail.ErrAccountSyncRequired) {
			t.Errorf("UpdateServerDraft() = %v, want ErrAccountSyncRequired until a sync", err)
		}
	})
	t.Run("a rejection whose marker cannot be cleared is reported", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("ClearPendingSend", errors.New("cache failed"))
		f.provider.SendSavedDraftFn = func(domainmail.VersionedServerDraft) error { return appmail.ErrDraftChanged }
		_, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
		var stuck *appmail.RejectedNeedsResolutionError
		if !errors.As(err, &stuck) || !errors.Is(err, appmail.ErrDraftChanged) {
			t.Fatalf("error = %v, want a *RejectedNeedsResolutionError wrapping ErrDraftChanged", err)
		}
	})
	t.Run("an accepted send whose marker cannot be cleared needs resolution", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cache.Fail("ClearPendingSend", errors.New("cache failed"))
		outcome, err := f.workflow.SendSavedDraft(ctx, f.saved(t, f.content(t, "ada@example.test", "s", "b")), draftTime)
		if err != nil || outcome.Kind != appmail.SendAcceptedNeedsResolution {
			t.Fatalf("SendSavedDraft() = %+v, %v", outcome, err)
		}
	})
	t.Run("an accepted send preserves an existing Drafts write-sync marker", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		draft := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
		f.cacheDraftRow(draft.MessageID(), domainshared.Some(true), f.drafts)
		if err := f.cache.RequireFolderWriteSync(ctx, f.drafts); err != nil {
			t.Fatal(err)
		}
		outcome, err := f.workflow.SendSavedDraft(ctx, draft, draftTime)
		if err != nil || outcome.Kind != appmail.SendAccepted {
			t.Fatalf("SendSavedDraft() = %+v, %v", outcome, err)
		}
		required, reqErr := f.cache.FolderWriteSyncRequired(ctx, f.drafts)
		if reqErr != nil || !required || !f.cache.WriteMarker(f.drafts) {
			t.Fatalf("FolderWriteSyncRequired() = %v, %v (WriteMarker=%v), want true preserved", required, reqErr, f.cache.WriteMarker(f.drafts))
		}
		if _, _, found := f.cache.Entry(f.drafts, draft.MessageID()); !found {
			t.Error("post-send cleanup removed the cached row while Drafts still required a reconciling sync")
		}
	})
	t.Run("an accepted send skips row cleanup when checking the Drafts marker fails", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		draft := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
		f.cacheDraftRow(draft.MessageID(), domainshared.Some(true), f.drafts)
		f.cache.Fail("FolderWriteSyncRequired", errors.New("cache failed"))
		outcome, err := f.workflow.SendSavedDraft(ctx, draft, draftTime)
		if err != nil || outcome.Kind != appmail.SendAccepted {
			t.Fatalf("SendSavedDraft() = %+v, %v", outcome, err)
		}
		if _, _, found := f.cache.Entry(f.drafts, draft.MessageID()); !found {
			t.Error("post-send cleanup removed the cached row without confirming the Drafts marker state")
		}
	})
}

func TestLoadServerDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	id := applicationtest.MessageID("draft-1")
	t.Run("a cached draft is read from the server", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
		want := f.saved(t, f.content(t, "ada@example.test", "s", "b"))
		f.provider.LoadDraftFn = func(got domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			if got != id {
				t.Errorf("provider asked for %v, want the cached draft", got)
			}
			return want, nil
		}
		draft, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
		if err != nil || !draft.Content().Equal(want.Content()) {
			t.Fatalf("LoadServerDraft() = %v, %v", draft, err)
		}
	})
	for name, tc := range map[string]struct {
		want error
		do   func(f *draftFixture) error
	}{
		"not cached": {appmail.ErrMessageNotCached, func(f *draftFixture) error {
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
		"flag unknown": {appmail.ErrDraftNotEditable, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.None[bool](), f.drafts)
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
		"flag false": {appmail.ErrDraftNotEditable, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.Some(false), f.drafts)
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
		"not in Drafts": {appmail.ErrDraftNotEditable, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.Some(true), f.inbox)
			_, err := f.workflow.LoadServerDraft(ctx, f.inbox, id)
			return err
		}},
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *draftFixture) error {
			_, err := f.workflow.LoadServerDraft(ctx, applicationtest.FolderRef(applicationtest.AccountID("other"), "drafts"), id)
			return err
		}},
		"the server refuses an HTML draft": {appmail.ErrDraftNotEditable, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return domainmail.VersionedServerDraft{}, appmail.ErrDraftNotEditable
			}
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
		"the server answers for another draft": {appmail.ErrDraftSaveOutcomeUnknown, func(f *draftFixture) error {
			f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, applicationtest.MessageID("other"), "v1", f.content(t, "", "", "")), nil
			}
			_, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			if err := tc.do(f); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if name != "the server refuses an HTML draft" && name != "the server answers for another draft" && f.count("LoadServerDraft") != 0 {
				t.Error("a refused load reached the provider")
			}
		})
	}
}

func TestReloadServerDraft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	id := applicationtest.MessageID("session-draft-1")

	t.Run("reloads an uncached draft directly from the server", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		want := applicationtest.ServerDraft(f.account, id, "v3", f.content(t, "ada@example.test", "Updated", "From server"))
		f.provider.LoadDraftFn = func(got domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			if got != id {
				t.Errorf("provider asked for %v, want %v", got, id)
			}
			return want, nil
		}
		draft, err := f.workflow.ReloadServerDraft(ctx, id)
		if err != nil || !draft.Content().Equal(want.Content()) || draft.Version().Value() != "v3" {
			t.Fatalf("ReloadServerDraft() = %v, %v, want %v", draft, err, want)
		}
		if f.count("LoadServerDraft") != 1 {
			t.Fatalf("LoadServerDraft calls = %d, want 1", f.count("LoadServerDraft"))
		}
	})

	for name, tc := range map[string]struct {
		want      error
		wantCalls int
		do        func(f *draftFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, 0, func(f *draftFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)
			_, err := f.workflow.ReloadServerDraft(ctx, id)
			return err
		}},
		"provider returns another message": {appshared.ErrInvalidResponse, 1, func(f *draftFixture) error {
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, applicationtest.MessageID("other"), "v1", f.content(t, "", "", "")), nil
			}
			_, err := f.workflow.ReloadServerDraft(ctx, id)
			return err
		}},
		"provider returns another account": {appshared.ErrInvalidResponse, 1, func(f *draftFixture) error {
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(applicationtest.AccountID("other"), id, "v1", f.content(t, "", "", "")), nil
			}
			_, err := f.workflow.ReloadServerDraft(ctx, id)
			return err
		}},
		"draft deleted on server": {appmail.ErrDraftChanged, 1, func(f *draftFixture) error {
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return domainmail.VersionedServerDraft{}, appmail.ErrDraftChanged
			}
			_, err := f.workflow.ReloadServerDraft(ctx, id)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			if err := tc.do(f); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := f.count("LoadServerDraft"); got != tc.wantCalls {
				t.Fatalf("LoadServerDraft calls = %d, want %d", got, tc.wantCalls)
			}
		})
	}
}
