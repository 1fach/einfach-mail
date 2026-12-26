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
// not be cleared. The next RecoverPendingDraftSave reads the draft again and
// clears the marker.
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
// not be cleared, so the next attempt resolves it again. StillPending means the
// draft was found and read, and its marker stays: a save that wrote files is not
// known to be complete, so the draft is never taken for saved in full. The marker
// is released by a complete save, by FinishDraftSave, by the user accepting the
// draft as it is, or by discarding it.
type DraftRecovery struct {
	Kind         DraftRecoveryKind
	Draft        EditableDraft
	MarkerErr    error
	StillPending bool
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

func (w *MailWorkflow) LoadPendingDraftSave(ctx context.Context) (domainmail.PendingDraftSave, bool, error) {
	pending, found, err := w.cache.LoadPendingDraftSave(ctx, w.accountID)
	if err != nil {
		return domainmail.PendingDraftSave{}, false, fmt.Errorf("load pending draft creation: %w", err)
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
// the first write. A confirmed draft clears the marker, and so does a definite
// rejection, because nothing was created. An uncertain create keeps it and
// returns ErrDraftSaveOutcomeUnknown: the create is never retried, and
// RecoverPendingDraftSave finds the draft by its tag.
//
// With additions the save is more than one write on some providers. A save that
// created the draft and then stopped returns a *PartialDraftSaveError after the
// marker names the draft, so the draft is never taken for complete. A confirmed
// draft is accepted only when its files are exactly the additions.
func (w *MailWorkflow) SaveNewDraft(
	ctx context.Context,
	content domainmail.DraftContent,
	additions []domainmail.OutgoingAttachment,
	createdAt time.Time,
) (DraftCreationOutcome, error) {
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return DraftCreationOutcome{}, err
	}
	if err := w.ensureDraftFiles(ctx, nil, additions); err != nil {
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
	if err := w.ensureNoPendingDraftSave(ctx); err != nil {
		return DraftCreationOutcome{}, err
	}
	subject := domainshared.None[string]()
	if content.Subject() != "" {
		subject = domainshared.Some(content.Subject())
	}
	pending := domainmail.NewPendingDraftSave(w.accountID, domainmail.NewDraftOperationID(), subject, createdAt)
	if len(additions) > 0 {
		pending = pending.WithFiles()
	}
	if err := w.stageDraftSaveMarker(ctx, pending); err != nil {
		return DraftCreationOutcome{}, err
	}

	draft, err := w.provider.CreateServerDraft(ctx, w.accountID, pending.OperationID(), content, additions)
	var partial *PartialDraftSaveError
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, draft.MessageID()); identityErr != nil {
			return DraftCreationOutcome{}, unknownDraftOutcome("save draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		confirmed, confirmErr := w.confirmedServerDraft(ctx, draft, content)
		if confirmErr == nil && !domainmail.FilesMatchAdditions(additions, confirmed.Attachments()) {
			confirmErr = ErrDraftSaveOutcomeUnknown
		}
		switch {
		case confirmErr != nil && pending.HasFiles():
			return DraftCreationOutcome{}, w.draftSaveStopped(ctx, pending, draft.MessageID(), true, confirmErr)
		case confirmErr != nil:
			return DraftCreationOutcome{}, unknownDraftOutcome("save draft", confirmErr, ErrDraftSaveOutcomeUnknown)
		}
		return DraftCreationOutcome{Draft: confirmed, MarkerErr: w.clearDraftSaveMarker(ctx, pending)}, nil
	case errors.As(err, &partial):
		return DraftCreationOutcome{}, w.draftSaveStopped(ctx, pending, partial.DraftID, partial.Uncertain, partial.Cause)
	case appshared.OutcomeUnknown(err, ErrDraftSaveOutcomeUnknown):
		return DraftCreationOutcome{}, unknownDraftOutcome("save draft", err, ErrDraftSaveOutcomeUnknown)
	default:
		if clearErr := w.clearDraftSaveMarker(ctx, pending); clearErr != nil {
			return DraftCreationOutcome{}, &RejectedDraftNeedsResolutionError{Pending: pending, Provider: err, Cache: clearErr}
		}
		return DraftCreationOutcome{}, fmt.Errorf("save draft: %w", err)
	}
}

// RecoverPendingDraftSave reads the draft a marker is about and sends no write.
//
// For a create whose outcome is unknown it looks in Drafts for the draft tagged
// with the marker's operation ID. Exactly one match returns the draft. A save
// that wrote no file then clears the marker, so the next save updates the draft
// in place. A save that wrote files keeps it, because nothing proves the files
// landed: the draft is read and shown, and stays unsent until a save completes.
// A complete lookup with no match clears the marker, and saving again cannot
// duplicate anything. More than one match or any failure keeps the marker.
//
// For a marker that names its draft the draft is read by its ID. This is the
// read that reconciles an uncertain write: the marker moves to incomplete and
// stays. A draft that is gone clears it.
func (w *MailWorkflow) RecoverPendingDraftSave(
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
	pending, err := w.matchingDraftSave(ctx, operationID)
	if err != nil {
		return DraftRecovery{}, err
	}
	if id, named := pending.DraftID().Get(); named {
		return w.reconcileNamedDraft(ctx, pending, id)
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
		if pending.HasFiles() {
			return w.keepIncomplete(ctx, pending.ForDraft(draft.MessageID(), false), editable)
		}
		return DraftRecovery{Kind: DraftRecoveryFound, Draft: editable, MarkerErr: w.clearDraftSaveMarker(ctx, pending)}, nil
	case errors.Is(err, ErrDraftCreationNotFound):
		return DraftRecovery{Kind: DraftRecoveryNotCreated, MarkerErr: w.clearDraftSaveMarker(ctx, pending)}, nil
	default:
		return DraftRecovery{}, unknownDraftOutcome("recover draft", err, ErrDraftSaveOutcomeUnknown)
	}
}

// reconcileNamedDraft reads the draft of a marker that already names it.
func (w *MailWorkflow) reconcileNamedDraft(
	ctx context.Context,
	pending domainmail.PendingDraftSave,
	draftID domainshared.MessageID,
) (DraftRecovery, error) {
	draft, err := w.provider.LoadServerDraft(ctx, w.accountID, draftID)
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, draftID); identityErr != nil {
			return DraftRecovery{}, unknownDraftOutcome("reconcile draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		editable, editErr := w.editableServerDraft(ctx, draft)
		if editErr != nil {
			return DraftRecovery{}, unknownDraftOutcome("reconcile draft", editErr, ErrDraftSaveOutcomeUnknown)
		}
		return w.keepIncomplete(ctx, pending.ForDraft(draftID, false), editable)
	case errors.Is(err, ErrDraftChanged):
		return DraftRecovery{Kind: DraftRecoveryNotCreated, MarkerErr: w.clearDraftSaveMarker(ctx, pending)}, nil
	default:
		return DraftRecovery{}, unknownDraftOutcome("reconcile draft", err, ErrDraftSaveOutcomeUnknown)
	}
}

// keepIncomplete stores the marker as incomplete once a read has shown the draft.
func (w *MailWorkflow) keepIncomplete(
	ctx context.Context,
	pending domainmail.PendingDraftSave,
	draft EditableDraft,
) (DraftRecovery, error) {
	if err := w.cache.AdvancePendingDraftSave(ctx, pending); err != nil {
		return DraftRecovery{}, fmt.Errorf("advance pending draft save: %w", err)
	}
	return DraftRecovery{Kind: DraftRecoveryFound, Draft: draft, StillPending: true}, nil
}

// FinishDraftSave releases the marker of a save that stopped, when the draft the
// composer holds is what the server holds. It reads the draft, requires the same
// version, content and files, and only then clears the marker. A draft that
// differs is ErrDraftChanged and keeps the marker.
func (w *MailWorkflow) FinishDraftSave(ctx context.Context, held domainmail.VersionedServerDraft) error {
	if held.AccountID() != w.accountID {
		return appshared.ErrAccountMismatch
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSaveDraft); err != nil {
		return err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	pending, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil {
		return err
	}
	if id, named := pending.DraftID().Get(); !found || !named || id != held.MessageID() ||
		pending.Phase() != domainmail.DraftSaveIncomplete {
		return ErrPendingDraftSaveNotFound
	}
	current, err := w.provider.LoadServerDraft(ctx, w.accountID, held.MessageID())
	if err != nil {
		return fmt.Errorf("read draft: %w", err)
	}
	if err := w.ensureDraftIdentity(current, held.MessageID()); err != nil {
		return appshared.ErrInvalidResponse
	}
	editable, err := w.editableServerDraft(ctx, current)
	if err != nil {
		return err
	}
	if !editable.Version().Equal(held.Version()) || !editable.Content().Equal(held.Content()) ||
		!domainmail.SameFiles(editable.Attachments(), held.Attachments()) {
		return ErrDraftChanged
	}
	return w.clearDraftSaveMarker(ctx, pending)
}

// DismissPendingDraftSave drops the marker after the user decided to check
// Drafts by hand. It sends nothing. An absent marker is already resolved. A
// different marker is a *PendingDraftResolutionRequiredError.
func (w *MailWorkflow) DismissPendingDraftSave(ctx context.Context, operationID domainmail.DraftOperationID) error {
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return err
	}
	defer reservation.Release()
	pending, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil || !found {
		return err
	}
	if pending.OperationID() != operationID {
		return &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return w.clearDraftSaveMarker(ctx, pending)
}

// UpdateServerDraft commits the Drafts folder's durable write marker before the
// first write, which the provider applies only while the server still holds the
// update's source version. A confirmed write and a definite refusal,
// ErrDraftChanged among them, clear the marker. An uncertain outcome keeps it,
// and the folder stays blocked until the next sync reconciles it.
//
// An update that writes files, or that finishes an incomplete save of the same
// draft, is more than one write on some providers and also holds a draft save
// marker. The save is complete only when the draft the provider read after the
// last write has the content and the files the update asked for. A save that
// stopped returns a *PartialDraftSaveError and leaves the marker naming the
// draft, so the draft is never sent as if it were complete, including after a
// restart. A save of a draft whose marker is uncertain is refused until a read
// has reconciled it (RecoverPendingDraftSave).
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
	if update, err = domainmail.NewDraftFilesUpdate(source, updated, update.Additions(), update.Removals()); err != nil {
		return DraftWriteOutcome{}, err
	}
	if update.ChangesFiles() {
		kept := update.KeptFiles()
		if err := w.ensureDraftFiles(ctx, kept, update.Additions()); err != nil {
			return DraftWriteOutcome{}, err
		}
	}
	if err := w.ensureVerifiedSender(ctx, update.Updated().From()); err != nil {
		return DraftWriteOutcome{}, err
	}
	folder, reservation, err := w.prepareDraftWrite(ctx)
	if err != nil {
		return DraftWriteOutcome{}, err
	}
	defer reservation.Release()
	marker, err := w.beginDraftEdit(ctx, update)
	if err != nil {
		return DraftWriteOutcome{}, w.clearFolderMarkerAfter(ctx, folder, err)
	}

	draft, err := w.provider.UpdateServerDraft(ctx, w.accountID, update)
	var partial *PartialDraftSaveError
	switch {
	case err == nil:
		if identityErr := w.ensureDraftIdentity(draft, source.MessageID()); identityErr != nil {
			return DraftWriteOutcome{}, unknownDraftOutcome("update draft", identityErr, ErrDraftSaveOutcomeUnknown)
		}
		confirmed, confirmErr := w.confirmedServerDraft(ctx, draft, updated)
		if confirmErr == nil && !update.ConfirmsFiles(confirmed.Attachments()) {
			confirmErr = ErrDraftSaveOutcomeUnknown
		}
		switch {
		case confirmErr != nil && marker.tracked:
			return DraftWriteOutcome{}, w.draftSaveStopped(ctx, marker.pending, source.MessageID(), true, confirmErr)
		case confirmErr != nil:
			return DraftWriteOutcome{}, unknownDraftOutcome("update draft", confirmErr, ErrDraftSaveOutcomeUnknown)
		}
		cacheErr := w.cache.ClearFolderWriteSyncRequirement(ctx, folder)
		if marker.tracked {
			cacheErr = errors.Join(cacheErr, w.clearDraftSaveMarker(ctx, marker.pending))
		}
		return DraftWriteOutcome{Draft: confirmed, CacheErr: cacheErr}, nil
	case errors.As(err, &partial) && marker.tracked:
		return DraftWriteOutcome{}, w.draftSaveStopped(ctx, marker.pending, source.MessageID(), partial.Uncertain, partial.Cause)
	case appshared.OutcomeUnknown(err, ErrDraftSaveOutcomeUnknown):
		return DraftWriteOutcome{}, unknownDraftOutcome("update draft", err, ErrDraftSaveOutcomeUnknown)
	default:
		return DraftWriteOutcome{}, w.clearFolderMarkerAfter(ctx, folder, w.endDraftEdit(ctx, marker, err))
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
		return DraftDiscardOutcome{CacheErr: errors.Join(cacheErr, w.clearMarkerOfDraft(ctx, messageID))}, nil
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
	if err := w.ensureNoPendingDraftSave(ctx); err != nil {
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
	if len(draft.Attachments()) > 0 {
		err := w.ensureMailAction(ctx, domainaccount.MailActionSendAttachments)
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
	canonical, err = canonical.WithAttachments(draft.Attachments())
	if err != nil {
		return EditableDraft{}, ErrDraftNotEditable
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

func (w *MailWorkflow) ensureNoPendingDraftSave(ctx context.Context) error {
	pending, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil {
		return err
	}
	if found {
		return &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return nil
}

func (w *MailWorkflow) matchingDraftSave(
	ctx context.Context,
	operationID domainmail.DraftOperationID,
) (domainmail.PendingDraftSave, error) {
	pending, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil {
		return domainmail.PendingDraftSave{}, err
	}
	if !found {
		return domainmail.PendingDraftSave{}, ErrPendingDraftSaveNotFound
	}
	if pending.OperationID() != operationID {
		return domainmail.PendingDraftSave{}, &PendingDraftResolutionRequiredError{Pending: pending}
	}
	return pending, nil
}

func (w *MailWorkflow) stageDraftSaveMarker(ctx context.Context, pending domainmail.PendingDraftSave) error {
	err := w.cache.StagePendingDraftSave(ctx, pending)
	if !errors.Is(err, ErrDraftSaveAlreadyPending) {
		if err != nil {
			return fmt.Errorf("stage pending draft creation: %w", err)
		}
		return nil
	}
	existing, found, loadErr := w.LoadPendingDraftSave(ctx)
	if loadErr != nil {
		return loadErr
	}
	if !found {
		return ErrDraftSaveAlreadyPending
	}
	return &PendingDraftResolutionRequiredError{Pending: existing}
}

func (w *MailWorkflow) clearDraftSaveMarker(ctx context.Context, pending domainmail.PendingDraftSave) error {
	err := w.cache.ClearPendingDraftSave(ctx, w.accountID, pending.OperationID())
	if err != nil && !errors.Is(err, ErrPendingDraftSaveNotFound) {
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

// ensureDraftFiles applies the outgoing limits to the files a draft would hold,
// the ones it keeps and the ones to upload, and needs MailActionSendAttachments
// for any file. It runs before any reservation or marker.
func (w *MailWorkflow) ensureDraftFiles(
	ctx context.Context,
	kept []domainmail.Attachment,
	additions []domainmail.OutgoingAttachment,
) error {
	if err := domainmail.ValidateDraftFiles(kept, additions); err != nil {
		return err
	}
	if len(additions) == 0 {
		return nil
	}
	return w.ensureMailAction(ctx, domainaccount.MailActionSendAttachments)
}

// draftEditMarker is the marker that tracks one update. tracked is false for an
// update that is a single write, which keeps the folder marker alone. adopted is
// true when the update continues the incomplete save of the same draft.
type draftEditMarker struct {
	pending          domainmail.PendingDraftSave
	tracked, adopted bool
}

// beginDraftEdit stages the marker of an update that is more than one write, or
// adopts the incomplete marker of the same draft. A marker for another draft
// leaves a single-write update alone and refuses a tracked one. An uncertain
// marker of this draft refuses the update with *PendingDraftResolutionRequiredError
// until a read has reconciled it.
func (w *MailWorkflow) beginDraftEdit(ctx context.Context, update domainmail.DraftUpdate) (draftEditMarker, error) {
	existing, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil {
		return draftEditMarker{}, err
	}
	draftID := update.Source().MessageID()
	if named, ok := existing.DraftID().Get(); found && ok && named == draftID {
		if existing.Phase() != domainmail.DraftSaveIncomplete {
			return draftEditMarker{}, &PendingDraftResolutionRequiredError{Pending: existing}
		}
		next := existing.ForDraft(draftID, true)
		if update.ChangesFiles() {
			next = next.WithFiles()
		}
		if err := w.cache.AdvancePendingDraftSave(ctx, next); err != nil {
			return draftEditMarker{}, fmt.Errorf("advance pending draft save: %w", err)
		}
		return draftEditMarker{pending: next, tracked: true, adopted: true}, nil
	}
	if !update.ChangesFiles() {
		return draftEditMarker{}, nil
	}
	subject := domainshared.None[string]()
	if text := update.Updated().Subject(); text != "" {
		subject = domainshared.Some(text)
	}
	pending := domainmail.NewPendingDraftEdit(w.accountID, domainmail.NewDraftOperationID(), draftID, subject, time.Now()).WithFiles()
	if err := w.stageDraftSaveMarker(ctx, pending); err != nil {
		return draftEditMarker{}, err
	}
	return draftEditMarker{pending: pending, tracked: true}, nil
}

// endDraftEdit handles a refusal that wrote nothing. A marker staged for this
// save goes away. An adopted one returns to incomplete, because the draft is
// still the partial draft it was.
func (w *MailWorkflow) endDraftEdit(ctx context.Context, marker draftEditMarker, cause error) error {
	err := fmt.Errorf("update draft: %w", cause)
	if !marker.tracked {
		return err
	}
	var markerErr error
	if id, _ := marker.pending.DraftID().Get(); marker.adopted {
		markerErr = w.cache.AdvancePendingDraftSave(ctx, marker.pending.ForDraft(id, false))
	} else {
		markerErr = w.clearDraftSaveMarker(ctx, marker.pending)
	}
	return errors.Join(err, markerErr)
}

// draftSaveStopped records that a save stopped after it dispatched a write. The
// marker names the draft and says whether the last write is uncertain. The
// result is a *PartialDraftSaveError, which matches ErrDraftSaveOutcomeUnknown
// when it is uncertain.
func (w *MailWorkflow) draftSaveStopped(
	ctx context.Context,
	pending domainmail.PendingDraftSave,
	draftID domainshared.MessageID,
	uncertain bool,
	cause error,
) error {
	if cause == nil {
		cause = ErrDraftSaveIncomplete
	}
	if err := w.cache.AdvancePendingDraftSave(ctx, pending.ForDraft(draftID, uncertain)); err != nil {
		cause = errors.Join(cause, fmt.Errorf("advance pending draft save: %w", err))
	}
	return &PartialDraftSaveError{DraftID: draftID, Uncertain: uncertain, Cause: cause}
}

// clearMarkerOfDraft clears the marker that names draftID, after the draft is
// gone. Another draft's marker is left alone.
func (w *MailWorkflow) clearMarkerOfDraft(ctx context.Context, draftID domainshared.MessageID) error {
	pending, found, err := w.LoadPendingDraftSave(ctx)
	if err != nil {
		return err
	}
	if id, named := pending.DraftID().Get(); !found || !named || id != draftID {
		return nil
	}
	return w.clearDraftSaveMarker(ctx, pending)
}
