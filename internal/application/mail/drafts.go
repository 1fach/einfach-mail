package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// DraftCreationOutcome's MarkerErr means the draft exists but its marker could
// not be cleared. The next RecoverPendingDraftCreation finds the tagged draft
// and clears the marker.
type DraftCreationOutcome struct {
	Draft     domainmail.VersionedServerDraft
	MarkerErr error
}

type DraftRecoveryKind int

const (
	DraftRecoveryFound DraftRecoveryKind = iota + 1
	// DraftRecoveryNotCreated means a complete lookup found no tagged draft, so
	// saving again cannot duplicate it.
	DraftRecoveryNotCreated
)

// DraftRecovery's MarkerErr means the lookup was conclusive but the marker could
// not be cleared, so the next attempt resolves it again.
type DraftRecovery struct {
	Kind      DraftRecoveryKind
	Draft     EditableDraft
	MarkerErr error
}

// EditableDraft is a server draft the composer can open in full, with its body
// in the form the composer writes. Rich holds the paragraphs of an HTML body,
// read once by the workflow, and is nil for a plain-text body.
type EditableDraft struct {
	domainmail.VersionedServerDraft
	Rich []RichParagraph
}

// DraftWriteOutcome's CacheErr leaves the folder blocked until the next sync
// reconciles it.
type DraftWriteOutcome struct {
	Draft    domainmail.VersionedServerDraft
	CacheErr error
}

// DraftDiscardOutcome's CacheErr leaves the folder blocked until the next sync
// reconciles it.
type DraftDiscardOutcome struct {
	CacheErr error
}

func (w *MailWorkflow) LoadPendingDraftCreation(ctx context.Context) (domainmail.PendingDraftCreation, bool, error) {
	pending, found, err := w.cache.LoadPendingDraftCreation(ctx, w.accountID)
	if err != nil {
		return domainmail.PendingDraftCreation{}, false, fmt.Errorf("load pending draft creation: %w", err)
	}
	return pending, found, nil
}

// LoadServerDraft needs a cached Drafts message that is known to be a draft. It
// refuses, with ErrDraftNotEditable, a draft the app could not save without
// losing content, such as HTML the editor cannot show in full. It performs no
// write.
func (w *MailWorkflow) LoadServerDraft(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (EditableDraft, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return EditableDraft{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return EditableDraft{}, err
	}
	if err := w.ensureFolderKind(ctx, folder, domainmail.FolderKindDrafts, ErrDraftNotEditable); err != nil {
		return EditableDraft{}, err
	}
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return EditableDraft{}, err
	}
	if isDraft, known := cached.Message.Metadata().IsDraft().Get(); !known || !isDraft {
		return EditableDraft{}, ErrDraftNotEditable
	}
	draft, err := w.provider.LoadServerDraft(ctx, w.accountID, messageID)
	if err != nil {
		return EditableDraft{}, fmt.Errorf("load server draft: %w", err)
	}
	if err := w.ensureDraftIdentity(draft, messageID); err != nil {
		return EditableDraft{}, err
	}
	return w.editableServerDraft(ctx, draft)
}

// ReloadServerDraft needs no cached row, so a draft created or recovered in this
// session can reload after a version conflict. It performs no write.
func (w *MailWorkflow) ReloadServerDraft(
	ctx context.Context,
	messageID domainshared.MessageID,
) (EditableDraft, error) {
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return EditableDraft{}, err
	}
	draft, err := w.provider.LoadServerDraft(ctx, w.accountID, messageID)
	if err != nil {
		return EditableDraft{}, fmt.Errorf("reload server draft: %w", err)
	}
	if err := w.ensureDraftIdentity(draft, messageID); err != nil {
		return EditableDraft{}, appshared.ErrInvalidResponse
	}
	return w.editableServerDraft(ctx, draft)
}

// SaveNewDraft commits a body-free marker tagged with a new operation ID before
// the single create request. A confirmed draft clears the marker, and so does a
// definite rejection, because nothing was created. An uncertain outcome keeps it
// and returns ErrDraftSaveOutcomeUnknown: the create is never retried, and
// RecoverPendingDraftCreation finds the draft by its tag.
func (w *MailWorkflow) SaveNewDraft(
	ctx context.Context,
	content domainmail.DraftContent,
	createdAt time.Time,
) (DraftCreationOutcome, error) {
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return DraftCreationOutcome{}, err
	}
	content, err := w.prepareDraftContent(ctx, content)
	if err != nil {
		return DraftCreationOutcome{}, err
	}
	if err := w.ensureVerifiedSender(ctx, content.From()); err != nil {
		return DraftCreationOutcome{}, err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return DraftCreationOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureNoPendingDraftCreation(ctx); err != nil {
		return DraftCreationOutcome{}, err
	}
	subject := domainshared.None[string]()
	if content.Subject() != "" {
		subject = domainshared.Some(content.Subject())
	}
	pending := domainmail.NewPendingDraftCreation(w.accountID, domainmail.NewDraftOperationID(), subject, createdAt)
	if err := w.stageDraftCreationMarker(ctx, pending); err != nil {
		return DraftCreationOutcome{}, err
	}

	draft, err := w.provider.CreateServerDraft(ctx, w.accountID, pending.OperationID(), content)
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, draft.MessageID()); identityErr != nil {
			return DraftCreationOutcome{}, unknownDraftOutcome("save draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		draft, confirmErr := w.confirmedServerDraft(ctx, draft, content)
		if confirmErr != nil {
			return DraftCreationOutcome{}, unknownDraftOutcome("save draft", confirmErr, ErrDraftSaveOutcomeUnknown)
		}
		return DraftCreationOutcome{Draft: draft, MarkerErr: w.clearDraftCreationMarker(ctx, pending)}, nil
	case appshared.OutcomeUnknown(err, ErrDraftSaveOutcomeUnknown):
		return DraftCreationOutcome{}, unknownDraftOutcome("save draft", err, ErrDraftSaveOutcomeUnknown)
	default:
		if clearErr := w.clearDraftCreationMarker(ctx, pending); clearErr != nil {
			return DraftCreationOutcome{}, &RejectedDraftNeedsResolutionError{Pending: pending, Provider: err, Cache: clearErr}
		}
		return DraftCreationOutcome{}, fmt.Errorf("save draft: %w", err)
	}
}

// RecoverPendingDraftCreation looks in Drafts for the draft tagged with the
// marker's operation ID. It sends no write.
//
// Exactly one match clears the marker and returns the draft, so the next save
// updates it in place. A complete lookup with no match clears the marker, and
// saving again cannot duplicate anything. More than one match or any failure
// keeps the marker and returns an error.
func (w *MailWorkflow) RecoverPendingDraftCreation(
	ctx context.Context,
	operationID domainmail.DraftOperationID,
) (DraftRecovery, error) {
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return DraftRecovery{}, err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return DraftRecovery{}, err
	}
	defer reservation.Release()
	pending, err := w.matchingDraftCreation(ctx, operationID)
	if err != nil {
		return DraftRecovery{}, err
	}

	draft, err := w.provider.RecoverServerDraftCreation(ctx, w.accountID, operationID)
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, draft.MessageID()); identityErr != nil {
			return DraftRecovery{}, unknownDraftOutcome("recover draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		editable, editErr := w.editableServerDraft(ctx, draft)
		if editErr != nil {
			return DraftRecovery{}, unknownDraftOutcome("recover draft", editErr, ErrDraftSaveOutcomeUnknown)
		}
		return DraftRecovery{Kind: DraftRecoveryFound, Draft: editable, MarkerErr: w.clearDraftCreationMarker(ctx, pending)}, nil
	case errors.Is(err, ErrDraftCreationNotFound):
		return DraftRecovery{Kind: DraftRecoveryNotCreated, MarkerErr: w.clearDraftCreationMarker(ctx, pending)}, nil
	default:
		return DraftRecovery{}, unknownDraftOutcome("recover draft", err, ErrDraftSaveOutcomeUnknown)
	}
}

// DismissPendingDraftCreation drops the marker after the user decided to check
// Drafts by hand. It sends nothing. An absent marker is already resolved. A
// different marker is a *PendingDraftResolutionRequiredError.
func (w *MailWorkflow) DismissPendingDraftCreation(ctx context.Context, operationID domainmail.DraftOperationID) error {
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	pending, found, err := w.LoadPendingDraftCreation(ctx)
	if err != nil || !found {
		return err
	}
	if pending.OperationID() != operationID {
		return &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return w.clearDraftCreationMarker(ctx, pending)
}

// UpdateServerDraft commits the Drafts folder's durable write marker before the
// single request, which the provider applies only while the server still holds
// the update's source version. A confirmed write and a definite refusal,
// ErrDraftChanged among them, clear the marker. An uncertain outcome keeps it,
// and the folder stays blocked until the next sync reconciles it.
func (w *MailWorkflow) UpdateServerDraft(ctx context.Context, update domainmail.DraftUpdate) (DraftWriteOutcome, error) {
	source := update.Source()
	if source.AccountID() != w.accountID {
		return DraftWriteOutcome{}, appshared.ErrAccountMismatch
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return DraftWriteOutcome{}, err
	}
	updated, err := w.prepareDraftContent(ctx, update.Updated())
	if err != nil {
		return DraftWriteOutcome{}, err
	}
	if update, err = domainmail.NewDraftUpdate(source, updated); err != nil {
		return DraftWriteOutcome{}, err
	}
	if err := w.ensureVerifiedSender(ctx, update.Updated().From()); err != nil {
		return DraftWriteOutcome{}, err
	}
	folder, reservation, err := w.prepareDraftWrite(ctx)
	if err != nil {
		return DraftWriteOutcome{}, err
	}
	defer reservation.Release()

	draft, err := w.provider.UpdateServerDraft(ctx, w.accountID, update)
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, source.MessageID()); identityErr != nil {
			return DraftWriteOutcome{}, unknownDraftOutcome("update draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		draft, confirmErr := w.confirmedServerDraft(ctx, draft, updated)
		if confirmErr != nil {
			return DraftWriteOutcome{}, unknownDraftOutcome("update draft", confirmErr, ErrDraftSaveOutcomeUnknown)
		}
		return DraftWriteOutcome{
			Draft:    draft,
			CacheErr: w.cache.ClearFolderWriteSyncRequirement(ctx, folder),
		}, nil
	case appshared.OutcomeUnknown(err, ErrDraftSaveOutcomeUnknown):
		return DraftWriteOutcome{}, unknownDraftOutcome("update draft", err, ErrDraftSaveOutcomeUnknown)
	default:
		return DraftWriteOutcome{}, w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("update draft: %w", err))
	}
}

// DiscardServerDraft writes the Drafts folder's durable marker before the single
// request. A confirmed discard removes the cached row and the marker in one
// transaction. A definite refusal clears the marker. An uncertain outcome keeps
// it.
func (w *MailWorkflow) DiscardServerDraft(
	ctx context.Context,
	messageID domainshared.MessageID,
	version domainmail.DraftVersion,
) (DraftDiscardOutcome, error) {
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return DraftDiscardOutcome{}, err
	}
	folder, reservation, err := w.prepareDraftWrite(ctx)
	if err != nil {
		return DraftDiscardOutcome{}, err
	}
	defer reservation.Release()

	err = w.provider.DiscardServerDraft(ctx, w.accountID, messageID, version)
	switch {
	case err == nil:
		cacheErr := w.cache.RemoveCachedMessage(ctx, folder, messageID)
		if errors.Is(cacheErr, ErrMessageNotCached) {
			cacheErr = w.cache.ClearFolderWriteSyncRequirement(ctx, folder)
		}
		return DraftDiscardOutcome{CacheErr: cacheErr}, nil
	case appshared.OutcomeUnknown(err, ErrDraftDiscardOutcomeUnknown):
		return DraftDiscardOutcome{}, unknownDraftOutcome("discard draft", err, ErrDraftDiscardOutcomeUnknown)
	default:
		return DraftDiscardOutcome{}, w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("discard draft: %w", err))
	}
}

// SendSavedDraft sends a draft that exists on the server, once.
//
// The draft needs a recipient and a valid subject, and the account must support
// both saving drafts and sending.
//
// A body-free marker with the draft ID is committed before the single request,
// and the provider only sends while the server still holds the draft's version.
// An accepted send clears the marker and, when Drafts has no unresolved
// write-sync requirement, drops the cached draft row. A definite refusal,
// ErrDraftChanged among them, clears the marker. An uncertain outcome keeps it,
// blocks further sends until the user resolves it, and blocks the Drafts folder
// until a sync.
func (w *MailWorkflow) SendSavedDraft(
	ctx context.Context,
	draft domainmail.VersionedServerDraft,
	createdAt time.Time,
) (SendOutcome, error) {
	if draft.AccountID() != w.accountID {
		return SendOutcome{}, appshared.ErrAccountMismatch
	}
	content := draft.Content()
	if !content.HasRecipients() {
		return SendOutcome{}, domainmail.ErrEmptyRecipients
	}
	subject, err := domainmail.ParseSubject(content.Subject())
	if err != nil {
		return SendOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return SendOutcome{}, err
	}
	reservation, err := w.reserveSend(ctx, domainaccount.MailActionSend, content.From())
	if err != nil {
		return SendOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureNoPendingDraftCreation(ctx); err != nil {
		return SendOutcome{}, err
	}
	folder, err := w.draftsFolder(ctx)
	if err != nil {
		return SendOutcome{}, err
	}
	pending, err := domainmail.NewPendingSavedDraft(
		w.accountID,
		draft.MessageID(),
		newSendAttempt(createdAt),
		content.AllRecipients(),
		domainshared.Some(subject.Value()),
	)
	if err != nil {
		return SendOutcome{}, fmt.Errorf("stage saved draft send: %w", err)
	}
	if err := w.stageSendMarker(ctx, pending); err != nil {
		return SendOutcome{}, err
	}

	sendErr := w.provider.SendSavedDraft(ctx, w.accountID, draft)
	switch {
	case sendErr == nil:
		outcome := w.finishAcceptedSend(ctx, pending)
		// The sent draft has left Drafts. Dropping its cached row is best effort and
		// must never clear an existing Drafts write-sync marker, which
		// RemoveCachedMessage does atomically.
		if required, reqErr := w.cache.FolderWriteSyncRequired(ctx, folder); reqErr == nil && !required {
			_ = w.cache.RemoveCachedMessage(ctx, folder, draft.MessageID())
		}
		return outcome, nil
	case appshared.OutcomeUnknown(sendErr, ErrSendOutcomeUnknown):
		if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
			w.recovery.MarkMailSyncRequired()
		}
		return SendOutcome{Kind: SendOutcomeUnknown, Pending: pending}, nil
	default:
		return SendOutcome{}, w.finishRejectedSend(ctx, pending, sendErr)
	}
}

// prepareDraftWrite commits the Drafts folder's durable write marker before
// dispatch. The message need not be cached: a draft created in this session is
// not synced yet.
func (w *MailWorkflow) prepareDraftWrite(ctx context.Context) (domainmail.FolderReference, *appshared.Reservation, error) {
	folder, err := w.draftsFolder(ctx)
	if err != nil {
		return domainmail.FolderReference{}, nil, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return domainmail.FolderReference{}, nil, err
	}
	if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		reservation.Release()
		return domainmail.FolderReference{}, nil, fmt.Errorf("commit folder write marker: %w", err)
	}
	return folder, reservation, nil
}

func (w *MailWorkflow) draftsFolder(ctx context.Context) (domainmail.FolderReference, error) {
	folders, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return domainmail.FolderReference{}, fmt.Errorf("list cached mail folders: %w", err)
	}
	for _, folder := range folders {
		if kind, resolved := folder.Kind().Get(); resolved && kind == domainmail.FolderKindDrafts {
			return folder.Reference(), nil
		}
	}
	return domainmail.FolderReference{}, ErrFolderNotFound
}

// ensureDraftIdentity checks a draft from the untrusted provider against this
// account and the requested identity.
func (w *MailWorkflow) ensureDraftIdentity(draft domainmail.VersionedServerDraft, want domainshared.MessageID) error {
	if draft.AccountID() != w.accountID || draft.MessageID() != want || draft.MessageID().Value() == "" {
		return ErrDraftSaveOutcomeUnknown
	}
	return nil
}

// prepareDraftContent puts an HTML body in the form the composer writes, and
// refuses, with ErrDraftNotEditable, one the composer could not open again. An
// HTML draft needs MailActionSendHTML. It runs before any reservation or
// marker, so a refusal leaves no trace.
func (w *MailWorkflow) prepareDraftContent(ctx context.Context, content domainmail.DraftContent) (domainmail.DraftContent, error) {
	if !content.Body().IsHTML() {
		return content, nil
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSendHTML); err != nil {
		return domainmail.DraftContent{}, err
	}
	body, _, err := canonicalDraftBody(content.Body())
	if err != nil {
		return domainmail.DraftContent{}, err
	}
	return content.WithBody(body), nil
}

// editableServerDraft returns a draft from the untrusted provider with its body
// in the form the composer writes, so a draft nobody changed compares equal to
// what the composer saves. HTML the editor cannot show in full is
// ErrDraftNotEditable, and so is any HTML on an account that cannot save it.
func (w *MailWorkflow) editableServerDraft(
	ctx context.Context,
	draft domainmail.VersionedServerDraft,
) (EditableDraft, error) {
	body, rich, err := canonicalDraftBody(draft.Content().Body())
	if err != nil {
		return EditableDraft{}, err
	}
	if body.IsHTML() {
		err := w.ensureMailAction(ctx, domainaccount.MailActionSendHTML)
		if errors.Is(err, appshared.ErrUnsupportedOperation) {
			return EditableDraft{}, ErrDraftNotEditable
		}
		if err != nil {
			return EditableDraft{}, err
		}
	}
	canonical, err := domainmail.NewVersionedServerDraft(draft.AccountID(), draft.MessageID(), draft.Version(), draft.Content().WithBody(body))
	if err != nil {
		return EditableDraft{}, err
	}
	return EditableDraft{VersionedServerDraft: canonical, Rich: rich}, nil
}

// confirmedServerDraft accepts the draft a create or update returned only when
// it holds the body that was sent. Servers wrap HTML and may change line
// endings, so both are compared in the form the composer writes. The providers
// compare the other fields.
func (w *MailWorkflow) confirmedServerDraft(
	ctx context.Context,
	draft domainmail.VersionedServerDraft,
	sent domainmail.DraftContent,
) (domainmail.VersionedServerDraft, error) {
	editable, err := w.editableServerDraft(ctx, draft)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	got, want := editable.Content().Body(), sent.Body()
	if got.IsHTML() != want.IsHTML() || got.HTML() != want.HTML() ||
		normalizeLineEndings(got.PlainText()) != normalizeLineEndings(want.PlainText()) {
		return domainmail.VersionedServerDraft{}, ErrDraftSaveOutcomeUnknown
	}
	return editable.VersionedServerDraft, nil
}

func normalizeLineEndings(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

func (w *MailWorkflow) ensureNoPendingDraftCreation(ctx context.Context) error {
	pending, found, err := w.LoadPendingDraftCreation(ctx)
	if err != nil {
		return err
	}
	if found {
		return &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return nil
}

func (w *MailWorkflow) matchingDraftCreation(
	ctx context.Context,
	operationID domainmail.DraftOperationID,
) (domainmail.PendingDraftCreation, error) {
	pending, found, err := w.LoadPendingDraftCreation(ctx)
	if err != nil {
		return domainmail.PendingDraftCreation{}, err
	}
	if !found {
		return domainmail.PendingDraftCreation{}, ErrPendingDraftCreationNotFound
	}
	if pending.OperationID() != operationID {
		return domainmail.PendingDraftCreation{}, &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return pending, nil
}

func (w *MailWorkflow) stageDraftCreationMarker(ctx context.Context, pending domainmail.PendingDraftCreation) error {
	err := w.cache.StagePendingDraftCreation(ctx, pending)
	if !errors.Is(err, ErrDraftCreationAlreadyPending) {
		if err != nil {
			return fmt.Errorf("stage pending draft creation: %w", err)
		}
		return nil
	}
	existing, found, loadErr := w.LoadPendingDraftCreation(ctx)
	if loadErr != nil {
		return loadErr
	}
	if !found {
		return ErrDraftCreationAlreadyPending
	}
	return &PendingDraftResolutionRequiredError{Pending: existing}
}

func (w *MailWorkflow) clearDraftCreationMarker(ctx context.Context, pending domainmail.PendingDraftCreation) error {
	err := w.cache.ClearPendingDraftCreation(ctx, w.accountID, pending.OperationID())
	if err != nil && !errors.Is(err, ErrPendingDraftCreationNotFound) {
		return fmt.Errorf("clear pending draft creation: %w", err)
	}
	return nil
}

// unknownDraftOutcome wraps err so it matches unknown, whether the provider
// returned it or the request was cancelled or timed out after dispatch.
func unknownDraftOutcome(operation string, err, unknown error) error {
	if errors.Is(err, unknown) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	return fmt.Errorf("%s: %w: %w", operation, unknown, err)
}
