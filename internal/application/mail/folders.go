package mail

import (
	"context"
	"errors"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListFolderMoveDestinations returns the cached folders that source can move
// below: visible ordinary folders outside source's subtree whose cached
// placement matches a fresh provider hierarchy.
func (w *MailWorkflow) ListFolderMoveDestinations(
	ctx context.Context,
	source domainmail.FolderReference,
) ([]domainmail.Folder, error) {
	if err := w.ensureFolderAccount(source); err != nil {
		return nil, err
	}
	if err := w.ensureFolderWriteReady(ctx, domainaccount.MailActionMoveFolder); err != nil {
		return nil, err
	}
	snapshot, err := w.freshHierarchy(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := requireVisibleOrdinary(snapshot, source); err != nil {
		return nil, err
	}
	if err := w.ensureNotWellKnown(ctx, source); err != nil {
		return nil, err
	}
	cached, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return nil, fmt.Errorf("list cached mail folders: %w", err)
	}
	var destinations []domainmail.Folder
	for _, entry := range snapshot.entries {
		if entry.hidden || entry.kind != FolderEntryOrdinaryMail ||
			entry.reference == source || snapshot.isDescendant(source, entry.reference) {
			continue
		}
		folder, found := findFolder(cached, entry.reference)
		if !found || folder.Parent() != entry.parent {
			return nil, ErrFolderHierarchyChanged
		}
		destinations = append(destinations, folder)
	}
	return destinations, nil
}

// CreateFolder creates a folder below a visible ordinary parent, or below
// the mailbox root.
//
// The request is validated against a fresh hierarchy before and after the
// account reservation. A confirmed change is followed by an account sync;
// an uncertain one blocks mail writes until a sync succeeds.
func (w *MailWorkflow) CreateFolder(ctx context.Context, request FolderCreateRequest) (FolderMutationOutcome, error) {
	parent, hasParent := request.Parent.Get()
	if hasParent {
		if err := w.ensureFolderAccount(parent); err != nil {
			return FolderMutationOutcome{}, err
		}
	}
	preflight := func(snapshot FolderHierarchySnapshot) error {
		if !hasParent {
			return nil
		}
		_, err := requireVisibleOrdinary(snapshot, parent)
		return err
	}
	reservation, _, err := w.prepareFolderWrite(ctx, domainaccount.MailActionCreateFolder, preflight)
	if err != nil {
		return FolderMutationOutcome{}, err
	}
	reference, err := w.provider.CreateFolder(ctx, w.accountID, request)
	return w.finishFolderWrite(ctx, reservation, reference, err)
}

// RenameFolder renames a visible ordinary folder that has no mailbox role.
func (w *MailWorkflow) RenameFolder(ctx context.Context, request FolderRenameRequest) (FolderMutationOutcome, error) {
	if err := w.ensureFolderAccount(request.Folder); err != nil {
		return FolderMutationOutcome{}, err
	}
	preflight := func(snapshot FolderHierarchySnapshot) error {
		if _, err := requireVisibleOrdinary(snapshot, request.Folder); err != nil {
			return err
		}
		return w.ensureNotWellKnown(ctx, request.Folder)
	}
	reservation, snapshot, err := w.prepareFolderWrite(ctx, domainaccount.MailActionRenameFolder, preflight)
	if err != nil {
		return FolderMutationOutcome{}, err
	}
	target, _ := snapshot.entry(request.Folder)
	expectedParent, hasParent := target.parent.Get()
	if !hasParent {
		expectedParent = snapshot.mailboxRoot
	}
	reference, err := w.provider.RenameFolder(ctx, w.accountID, request, expectedParent)
	return w.finishFolderWrite(ctx, reservation, reference, err)
}

// MoveFolder moves a visible ordinary folder that has no mailbox role below
// another visible ordinary folder outside its own subtree.
func (w *MailWorkflow) MoveFolder(ctx context.Context, request FolderMoveRequest) (FolderMutationOutcome, error) {
	if err := w.ensureFolderAccount(request.Folder, request.Destination); err != nil {
		return FolderMutationOutcome{}, err
	}
	preflight := func(snapshot FolderHierarchySnapshot) error {
		if _, err := requireVisibleOrdinary(snapshot, request.Folder); err != nil {
			return err
		}
		if _, err := requireVisibleOrdinary(snapshot, request.Destination); err != nil {
			return err
		}
		if err := w.ensureNotWellKnown(ctx, request.Folder); err != nil {
			return err
		}
		if request.Folder.FolderID() == request.Destination.FolderID() ||
			snapshot.isDescendant(request.Folder, request.Destination) {
			return ErrInvalidFolderDestination
		}
		return nil
	}
	reservation, _, err := w.prepareFolderWrite(ctx, domainaccount.MailActionMoveFolder, preflight)
	if err != nil {
		return FolderMutationOutcome{}, err
	}
	reference, err := w.provider.MoveFolder(ctx, w.accountID, request)
	return w.finishFolderWrite(ctx, reservation, reference, err)
}

// DeleteFolder moves a visible ordinary folder, with its messages and
// subfolders, to Deleted Items.
//
// It refuses a well-known folder, a folder already inside Deleted Items, and a
// subtree that holds a well-known, search, or unsupported folder, so the
// delete is always a recoverable move on every provider. The same checks run
// before and under the account reservation.
func (w *MailWorkflow) DeleteFolder(ctx context.Context, request FolderDeleteRequest) (FolderMutationOutcome, error) {
	if err := w.ensureFolderAccount(request.Folder); err != nil {
		return FolderMutationOutcome{}, err
	}
	preflight := func(snapshot FolderHierarchySnapshot) error {
		return w.ensureFolderDeletable(ctx, snapshot, request.Folder)
	}
	reservation, _, err := w.prepareFolderWrite(ctx, domainaccount.MailActionDeleteFolder, preflight)
	if err != nil {
		return FolderMutationOutcome{}, err
	}
	err = w.provider.DeleteFolder(ctx, w.accountID, request.Folder)
	return w.finishFolderWrite(ctx, reservation, request.Folder, err)
}

func (w *MailWorkflow) ensureFolderDeletable(
	ctx context.Context,
	snapshot FolderHierarchySnapshot,
	folder domainmail.FolderReference,
) error {
	if _, err := requireVisibleOrdinary(snapshot, folder); err != nil {
		return err
	}
	resolution, err := w.resolveAllFolderKinds(ctx)
	if err != nil {
		return err
	}
	if isWellKnownFolder(&resolution, folder.FolderID()) {
		return ErrWellKnownFolder
	}
	if deletedItemsID, assigned := resolution.Status(domainmail.FolderKindDeletedItems).Assigned(); assigned {
		if deletedItems, found := snapshot.entryByID(deletedItemsID); found &&
			snapshot.isDescendant(deletedItems.reference, folder) {
			return ErrDeleteFolderInDeletedItems
		}
	}
	for _, entry := range snapshot.entries {
		if !snapshot.isDescendant(folder, entry.reference) {
			continue
		}
		if isWellKnownFolder(&resolution, entry.reference.FolderID()) {
			return ErrWellKnownFolder
		}
		if entry.kind != FolderEntryOrdinaryMail {
			return ErrUnsupportedFolderType
		}
	}
	return nil
}

// prepareFolderWrite validates a folder change against a fresh hierarchy,
// reserves the account, and validates it again against a second hierarchy
// read under the reservation, which it returns.
func (w *MailWorkflow) prepareFolderWrite(
	ctx context.Context,
	action domainaccount.MailAction,
	preflight func(FolderHierarchySnapshot) error,
) (*appshared.Reservation, FolderHierarchySnapshot, error) {
	if err := w.checkFolderWrite(ctx, action, preflight); err != nil {
		return nil, FolderHierarchySnapshot{}, err
	}
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return nil, FolderHierarchySnapshot{}, err
	}
	if err := w.ensureFolderWriteReady(ctx, action); err != nil {
		reservation.Release()
		return nil, FolderHierarchySnapshot{}, err
	}
	snapshot, err := w.freshHierarchy(ctx)
	if err == nil {
		err = preflight(snapshot)
	}
	if err != nil {
		reservation.Release()
		return nil, FolderHierarchySnapshot{}, err
	}
	return reservation, snapshot, nil
}

func (w *MailWorkflow) checkFolderWrite(
	ctx context.Context,
	action domainaccount.MailAction,
	preflight func(FolderHierarchySnapshot) error,
) error {
	if err := w.ensureFolderWriteReady(ctx, action); err != nil {
		return err
	}
	snapshot, err := w.freshHierarchy(ctx)
	if err != nil {
		return err
	}
	return preflight(snapshot)
}

func (w *MailWorkflow) ensureFolderWriteReady(ctx context.Context, action domainaccount.MailAction) error {
	if err := w.ensureMailAction(ctx, action); err != nil {
		return err
	}
	return w.ensureAccountSyncReady()
}

func (w *MailWorkflow) freshHierarchy(ctx context.Context) (FolderHierarchySnapshot, error) {
	snapshot, err := w.provider.FreshFolderHierarchy(ctx, w.accountID)
	if err != nil {
		return FolderHierarchySnapshot{}, fmt.Errorf("read folder hierarchy: %w", err)
	}
	if snapshot.accountID != w.accountID {
		return FolderHierarchySnapshot{}, appshared.ErrAccountMismatch
	}
	return snapshot, nil
}

// ensureNotWellKnown refuses a folder the mailbox gives a role. A provider
// that cannot resolve every role refuses every folder.
func (w *MailWorkflow) ensureNotWellKnown(ctx context.Context, folder domainmail.FolderReference) error {
	resolution, err := w.resolveAllFolderKinds(ctx)
	if err != nil {
		return err
	}
	if isWellKnownFolder(&resolution, folder.FolderID()) {
		return ErrWellKnownFolder
	}
	return nil
}

// resolveAllFolderKinds returns the provider's folder roles, or
// ErrFolderKindsUnresolved when it cannot resolve every one of them. A caller
// that acts on a folder's role must fail closed on that error.
func (w *MailWorkflow) resolveAllFolderKinds(ctx context.Context) (domainmail.FolderKindResolution, error) {
	resolution, err := w.provider.FolderKinds(ctx, w.accountID)
	if errors.Is(err, appshared.ErrUnsupportedOperation) {
		return domainmail.FolderKindResolution{}, ErrFolderKindsUnresolved
	}
	if err != nil {
		return domainmail.FolderKindResolution{}, fmt.Errorf("resolve folder kinds: %w", err)
	}
	if resolution.HasUnresolved() {
		return domainmail.FolderKindResolution{}, ErrFolderKindsUnresolved
	}
	return resolution, nil
}

func isWellKnownFolder(resolution *domainmail.FolderKindResolution, folderID domainshared.FolderID) bool {
	for _, assigned := range resolution.Assignments() {
		if assigned == folderID {
			return true
		}
	}
	return false
}

// finishFolderWrite interprets one folder write. A confirmed change releases
// the account reservation and syncs the account; mail writes stay blocked
// until a sync succeeds after any confirmed or uncertain change.
func (w *MailWorkflow) finishFolderWrite(
	ctx context.Context,
	reservation *appshared.Reservation,
	reference domainmail.FolderReference,
	writeErr error,
) (FolderMutationOutcome, error) {
	defer reservation.Release()
	guard := w.beginReconciliation()
	defer guard.finish()
	switch {
	case writeErr != nil && !appshared.OutcomeUnknown(writeErr, ErrFolderWriteOutcomeUnknown):
		guard.markComplete()
		return FolderMutationOutcome{}, fmt.Errorf("change folder: %w", writeErr)
	case writeErr != nil || reference.AccountID() != w.accountID:
		return FolderMutationOutcome{kind: FolderOutcomeUnknownNeedsSync}, nil
	}
	w.recovery.MarkMailSyncRequired()
	reservation.Release()
	if _, err := w.SynchronizeAccount(ctx, time.Now(), nil); err != nil {
		return FolderMutationOutcome{kind: FolderConfirmedNeedsSync, reference: reference}, nil
	}
	guard.markComplete()
	return FolderMutationOutcome{kind: FolderConfirmedAndSynced, reference: reference}, nil
}

func requireVisibleOrdinary(
	snapshot FolderHierarchySnapshot,
	reference domainmail.FolderReference,
) (FolderHierarchyEntry, error) {
	entry, found := snapshot.entry(reference)
	if !found || entry.hidden {
		return FolderHierarchyEntry{}, ErrFolderNotFound
	}
	if entry.kind != FolderEntryOrdinaryMail {
		return FolderHierarchyEntry{}, ErrUnsupportedFolderType
	}
	return entry, nil
}
