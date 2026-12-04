package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SetMessageReadState sets one cached message's read state.
//
// The folder's durable write marker is committed before dispatch. A
// definite provider failure clears it; an uncertain outcome keeps the folder
// blocked until a complete delta round reconciles it.
func (w *MailWorkflow) SetMessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.ReadState,
) (ReadStateUpdateOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return ReadStateUpdateOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSetReadState); err != nil {
		return ReadStateUpdateOutcome{}, err
	}
	reservation, err := w.prepareMessageWrite(ctx, folder, messageID)
	if err != nil {
		return ReadStateUpdateOutcome{}, err
	}
	defer reservation.Release()

	confirmed, err := w.provider.SetMessageReadState(ctx, folder, messageID, requested)
	if err := w.confirmMessageUpdate(ctx, folder, err, confirmed == requested); err != nil {
		return ReadStateUpdateOutcome{}, err
	}
	return ReadStateUpdateOutcome{
		State:    confirmed,
		CacheErr: w.cache.SetMessageReadState(ctx, folder, messageID, confirmed),
	}, nil
}

// SetMessageFollowUpFlagStatus sets a cached message's follow-up flag to
// Flagged, Complete, or NotFlagged, with the same marker rules as
// SetMessageReadState.
func (w *MailWorkflow) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.FollowUpFlagStatus,
) (FollowUpFlagUpdateOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return FollowUpFlagUpdateOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSetFollowUpFlagStatus); err != nil {
		return FollowUpFlagUpdateOutcome{}, err
	}
	reservation, err := w.prepareMessageWrite(ctx, folder, messageID)
	if err != nil {
		return FollowUpFlagUpdateOutcome{}, err
	}
	defer reservation.Release()

	confirmed, err := w.provider.SetMessageFollowUpFlagStatus(ctx, folder, messageID, requested)
	if err := w.confirmMessageUpdate(ctx, folder, err, confirmed == requested); err != nil {
		return FollowUpFlagUpdateOutcome{}, err
	}
	return FollowUpFlagUpdateOutcome{
		Status:   confirmed,
		CacheErr: w.cache.SetMessageFollowUpFlagStatus(ctx, folder, messageID, confirmed),
	}, nil
}

// MarkFolderRead marks every unread message of a folder read.
//
// Cached read states stay unchanged; unless the provider changed nothing,
// the folder stays blocked until a complete delta round reconciles it.
func (w *MailWorkflow) MarkFolderRead(
	ctx context.Context,
	folder domainmail.FolderReference,
) (MarkFolderReadOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return MarkFolderReadOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionMarkFolderRead); err != nil {
		return MarkFolderReadOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return MarkFolderReadOutcome{}, err
	}
	defer reservation.Release()
	if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		return MarkFolderReadOutcome{}, fmt.Errorf("commit folder write marker: %w", err)
	}

	report, err := w.provider.MarkFolderRead(ctx, folder)
	if err != nil {
		if appshared.OutcomeUnknown(err, ErrMessageUpdateOutcomeUnknown) {
			return MarkFolderReadOutcome{}, fmt.Errorf("mark folder read: %w", err)
		}
		return MarkFolderReadOutcome{}, w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("mark folder read: %w", err))
	}
	reconciliation := MarkFolderReadFolderDeltaRequired
	if report.Kind() == MarkFolderReadNoUnread ||
		(report.Kind() == MarkFolderReadItems && report.Counts().allFailed()) {
		reconciliation = MarkFolderReadNotRequired
		if err := w.cache.ClearFolderWriteSyncRequirement(ctx, folder); err != nil {
			return MarkFolderReadOutcome{}, fmt.Errorf("clear folder write marker: %w", err)
		}
	}
	return MarkFolderReadOutcome{Report: report, Reconciliation: reconciliation}, nil
}

// MoveMessage moves a cached message to another visible folder of the account.
//
// A move into Deleted Items needs the delete capability. An uncertain
// outcome blocks mail writes until the next account sync.
func (w *MailWorkflow) MoveMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (CacheOutcome, error) {
	if err := w.ensureFolderAccount(source, destination); err != nil {
		return 0, err
	}
	if source == destination {
		return 0, ErrInvalidMoveDestination
	}
	reservation, err := w.reservations.ReserveFolders(source, destination)
	if err != nil {
		return 0, err
	}
	defer reservation.Release()
	if err := w.ensureAccountSyncReady(); err != nil {
		return 0, err
	}
	visible, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return 0, fmt.Errorf("list cached mail folders: %w", err)
	}
	destinationFolder, found := findFolder(visible, destination)
	if _, sourceFound := findFolder(visible, source); !sourceFound || !found {
		return 0, ErrInvalidMoveDestination
	}
	if err := w.ensureMoveDestinationAction(ctx, destinationFolder); err != nil {
		return 0, err
	}
	if err := w.ensureFoldersWritable(ctx, source, destination); err != nil {
		return 0, err
	}
	if _, err := w.readCachedMessage(ctx, source, messageID); err != nil {
		return 0, err
	}
	return w.confirmAndCacheMove(ctx, source, messageID, destination, func() (domainshared.MessageID, error) {
		return w.provider.MoveMessage(ctx, source, messageID, destination)
	})
}

// CopyMessage copies a cached message to another visible folder of the account.
//
// The folders and message are checked before the reservation so an invalid
// request fails without contending for it, and again under the reservation
// because a sync may have changed them in between.
func (w *MailWorkflow) CopyMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (CacheOutcome, error) {
	if err := w.ensureFolderAccount(source, destination); err != nil {
		return 0, err
	}
	if source == destination {
		return 0, ErrInvalidCopyDestination
	}
	if err := w.ensureCopyFoldersVisible(ctx, source, destination); err != nil {
		return 0, err
	}
	if _, err := w.readCachedMessage(ctx, source, messageID); err != nil {
		return 0, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionCopy); err != nil {
		return 0, err
	}
	reservation, err := w.reservations.ReserveFolders(source, destination)
	if err != nil {
		return 0, err
	}
	defer reservation.Release()
	if err := w.ensureAccountSyncReady(); err != nil {
		return 0, err
	}
	if err := w.ensureCopyFoldersVisible(ctx, source, destination); err != nil {
		return 0, err
	}
	if _, err := w.readCachedMessage(ctx, source, messageID); err != nil {
		return 0, err
	}
	if err := w.ensureFoldersWritable(ctx, source, destination); err != nil {
		return 0, err
	}
	return w.confirmAndCacheCopy(ctx, source, messageID, destination)
}

// MoveMessageToWellKnownFolder moves a cached message into the folder the
// mailbox uses for kind, such as Archive or Deleted Items.
func (w *MailWorkflow) MoveMessageToWellKnownFolder(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	kind domainmail.FolderKind,
) (WellKnownFolderMoveOutcome, error) {
	return w.moveToWellKnownFolder(ctx, source, messageID, wellKnownMove{kind: kind})
}

// SetJunkStatus moves a cached message to Junk Email, or back to Inbox.
func (w *MailWorkflow) SetJunkStatus(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.JunkStatus,
) (WellKnownFolderMoveOutcome, error) {
	kind := domainmail.FolderKindInbox
	if status == domainmail.JunkStatusJunk {
		kind = domainmail.FolderKindJunkEmail
	}
	return w.moveToWellKnownFolder(ctx, source, messageID, wellKnownMove{kind: kind, junk: domainshared.Some(status)})
}

// wellKnownMove is a move into a role folder, optionally as a junk change.
type wellKnownMove struct {
	kind domainmail.FolderKind
	junk domainshared.Option[domainmail.JunkStatus]
}

func (m wellKnownMove) requiredAction() domainaccount.MailAction {
	if m.junk.IsSome() {
		return domainaccount.MailActionSetJunkStatus
	}
	return domainaccount.MailActionForMoveTo(domainshared.Some(m.kind))
}

func (w *MailWorkflow) moveToWellKnownFolder(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	move wellKnownMove,
) (WellKnownFolderMoveOutcome, error) {
	if err := w.ensureFolderAccount(source); err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, move.requiredAction()); err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	sourceReservation, err := w.reserveMoveSource(ctx, source, messageID)
	if err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	defer sourceReservation.Release()
	destination, err := w.resolveWellKnownFolder(ctx, source, move.kind)
	if err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	destinationReservation, err := w.reserveWellKnownDestination(ctx, source, destination, move.kind)
	if err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	defer destinationReservation.Release()

	outcome, err := w.confirmAndCacheMove(ctx, source, messageID, destination, func() (domainshared.MessageID, error) {
		if status, isJunk := move.junk.Get(); isJunk {
			return w.provider.SetJunkStatus(ctx, source, messageID, status, destination.FolderID())
		}
		return w.provider.MoveMessage(ctx, source, messageID, destination)
	})
	if err != nil {
		return WellKnownFolderMoveOutcome{}, err
	}
	return WellKnownFolderMoveOutcome{Destination: destination, Cache: outcome}, nil
}

func (w *MailWorkflow) reserveMoveSource(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
) (*appshared.Reservation, error) {
	reservation, err := w.reservations.ReserveFolders(source)
	if err != nil {
		return nil, err
	}
	if err := w.ensureAccountSyncReady(); err != nil {
		reservation.Release()
		return nil, err
	}
	if _, err := w.readCachedMessage(ctx, source, messageID); err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

func (w *MailWorkflow) resolveWellKnownFolder(
	ctx context.Context,
	source domainmail.FolderReference,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, error) {
	destination, found, err := w.provider.WellKnownFolder(ctx, w.accountID, kind)
	if err != nil {
		return domainmail.FolderReference{}, fmt.Errorf("resolve well-known folder: %w", err)
	}
	if !found || destination.AccountID() != source.AccountID() {
		return domainmail.FolderReference{}, &WellKnownFolderError{Kind: kind, Err: ErrWellKnownFolderUnavailable}
	}
	if destination == source {
		return domainmail.FolderReference{}, &WellKnownFolderError{Kind: kind, Err: ErrAlreadyInWellKnownFolder}
	}
	return destination, nil
}

func (w *MailWorkflow) reserveWellKnownDestination(
	ctx context.Context,
	source, destination domainmail.FolderReference,
	kind domainmail.FolderKind,
) (*appshared.Reservation, error) {
	reservation, err := w.reservations.ReserveFolders(destination)
	if err != nil {
		return nil, err
	}
	if err := w.validateWellKnownDestination(ctx, source, destination, kind); err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

func (w *MailWorkflow) validateWellKnownDestination(
	ctx context.Context,
	source, destination domainmail.FolderReference,
	kind domainmail.FolderKind,
) error {
	visible, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("list cached mail folders: %w", err)
	}
	if _, found := findFolder(visible, source); !found {
		return ErrInvalidMoveDestination
	}
	if _, found := findFolder(visible, destination); !found {
		return &WellKnownFolderError{Kind: kind, Err: ErrWellKnownFolderUnavailable}
	}
	return w.ensureFoldersWritable(ctx, source, destination)
}

// ensureMoveDestinationAction checks the action a move into destination
// needs. A destination whose kind is unknown could still be Deleted Items,
// so an account without the delete capability asks the provider.
func (w *MailWorkflow) ensureMoveDestinationAction(ctx context.Context, destination domainmail.Folder) error {
	capabilities, err := w.capabilities(ctx)
	if err != nil {
		return err
	}
	kind := destination.Kind()
	if !capabilities.Supports(domainaccount.MailActionForMoveTo(kind)) {
		return appshared.ErrUnsupportedOperation
	}
	if kind.IsSome() || capabilities.Supports(domainaccount.MailActionDelete) {
		return nil
	}
	deletedItems, found, err := w.provider.WellKnownFolder(ctx, w.accountID, domainmail.FolderKindDeletedItems)
	if err != nil {
		return fmt.Errorf("resolve deleted items folder: %w", err)
	}
	if found && deletedItems == destination.Reference() {
		return appshared.ErrUnsupportedOperation
	}
	return nil
}

func (w *MailWorkflow) ensureCopyFoldersVisible(ctx context.Context, source, destination domainmail.FolderReference) error {
	visible, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("list cached mail folders: %w", err)
	}
	_, sourceFound := findFolder(visible, source)
	_, destinationFound := findFolder(visible, destination)
	if !sourceFound || !destinationFound {
		return ErrInvalidCopyDestination
	}
	return nil
}

func (w *MailWorkflow) ensureFoldersWritable(ctx context.Context, folders ...domainmail.FolderReference) error {
	for _, folder := range folders {
		required, err := w.cache.FolderWriteSyncRequired(ctx, folder)
		if err != nil {
			return fmt.Errorf("read folder write marker: %w", err)
		}
		if required {
			return ErrFolderSyncRequired
		}
	}
	return nil
}

// confirmAndCacheMove dispatches one move and applies the confirmed result
// to the cache. Only an uncertain or uncached outcome leaves mail writes
// blocked until the next account sync.
func (w *MailWorkflow) confirmAndCacheMove(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
	dispatch func() (domainshared.MessageID, error),
) (CacheOutcome, error) {
	guard := w.beginReconciliation()
	defer guard.finish()
	confirmedID, err := dispatch()
	if err != nil {
		if !appshared.OutcomeUnknown(err, ErrMoveOutcomeUnknown) {
			guard.markComplete()
		}
		return 0, fmt.Errorf("move message: %w", err)
	}
	if err := w.cache.MoveCachedMessage(ctx, source, destination, messageID, confirmedID); err != nil {
		return ConfirmedNeedsSync, nil
	}
	guard.markComplete()
	return ConfirmedAndCached, nil
}

func (w *MailWorkflow) confirmAndCacheCopy(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (CacheOutcome, error) {
	guard := w.beginReconciliation()
	defer guard.finish()
	confirmedID, err := w.provider.CopyMessage(ctx, source, messageID, destination)
	if err != nil {
		if !appshared.OutcomeUnknown(err, ErrCopyOutcomeUnknown) {
			guard.markComplete()
		}
		return 0, fmt.Errorf("copy message: %w", err)
	}
	if confirmedID == messageID {
		return 0, ErrCopyOutcomeUnknown
	}
	if err := w.cache.CopyCachedMessage(ctx, source, destination, messageID, confirmedID); err != nil {
		return ConfirmedNeedsSync, nil
	}
	guard.markComplete()
	return ConfirmedAndCached, nil
}

// prepareMessageWrite reserves folder, checks the message is cached, and
// commits the folder's durable write marker before dispatch.
func (w *MailWorkflow) prepareMessageWrite(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (*appshared.Reservation, error) {
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return nil, err
	}
	if err := w.stageMessageWrite(ctx, folder, messageID); err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

func (w *MailWorkflow) stageMessageWrite(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) error {
	_, found, err := w.cache.MessageReadState(ctx, folder, messageID)
	if err != nil {
		return fmt.Errorf("read cached message state: %w", err)
	}
	if !found {
		return ErrMessageNotCached
	}
	if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		return fmt.Errorf("commit folder write marker: %w", err)
	}
	return nil
}

func (w *MailWorkflow) reserveFolderForWrite(
	ctx context.Context,
	folder domainmail.FolderReference,
) (*appshared.Reservation, error) {
	reservation, err := w.reservations.ReserveFolders(folder)
	if err != nil {
		return nil, err
	}
	if err := w.ensureAccountSyncReady(); err != nil {
		reservation.Release()
		return nil, err
	}
	if err := w.ensureFoldersWritable(ctx, folder); err != nil {
		reservation.Release()
		return nil, err
	}
	return reservation, nil
}

// confirmMessageUpdate interprets a message write result. An uncertain
// result keeps the folder marker; a definite failure clears it; a success
// must confirm exactly the requested value.
func (w *MailWorkflow) confirmMessageUpdate(
	ctx context.Context,
	folder domainmail.FolderReference,
	providerErr error,
	confirmsRequest bool,
) error {
	switch {
	case providerErr != nil && appshared.OutcomeUnknown(providerErr, ErrMessageUpdateOutcomeUnknown):
		return fmt.Errorf("update message: %w", providerErr)
	case providerErr != nil:
		return w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("update message: %w", providerErr))
	case !confirmsRequest:
		return ErrMessageUpdateOutcomeUnknown
	default:
		return nil
	}
}

// clearFolderMarkerAfter removes the folder's write marker after a definite
// provider failure and returns that failure, joined with any cache failure.
func (w *MailWorkflow) clearFolderMarkerAfter(ctx context.Context, folder domainmail.FolderReference, cause error) error {
	if err := w.cache.ClearFolderWriteSyncRequirement(ctx, folder); err != nil {
		return errors.Join(cause, fmt.Errorf("clear folder write marker: %w", err))
	}
	return cause
}

func findFolder(folders []domainmail.Folder, reference domainmail.FolderReference) (domainmail.Folder, bool) {
	for _, folder := range folders {
		if folder.Reference() == reference {
			return folder, true
		}
	}
	return domainmail.Folder{}, false
}
