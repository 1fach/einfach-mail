package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

// EmptyFolderOutcome is what an empty of Deleted Items, or of a folder into
// Deleted Items, left behind.
type EmptyFolderOutcome struct {
	Report EmptyFolderReport
	// CacheCleared means every cached message of the folder was removed and the
	// folder is writable again: the server confirmed the whole folder gone.
	CacheCleared bool
	// SyncRequired means the run did not settle every message, or a cache
	// write after it failed. The folder stays blocked until a complete delta
	// round decides each message.
	SyncRequired bool
	// DestinationSyncRequired is set by EmptyFolder when messages moved into
	// Deleted Items, or may have: Deleted Items keeps its durable write marker
	// until a sync lists them, and stays blocked meanwhile.
	DestinationSyncRequired bool
	// CacheErr is non-nil when the server confirmed the empty but the cache
	// could not drop the rows or clear a marker; the folder then stays blocked
	// until the next sync.
	CacheErr error
}

// EmptyDeletedItems deletes every message of the Deleted Items folder so the
// user cannot recover it, including messages older than the cache holds.
//
// The folder's durable write marker is committed before dispatch, the
// reservation is held until the provider returns, and the request is never
// retried. Nothing is required of the cache: this is a folder operation, so
// the per-message guard against uncached messages does not apply.
//
// A definite failure clears the marker. An uncertain outcome keeps the marker
// and the cached rows, and the next complete delta round decides each message.
// A report that settled every message clears the folder's cached rows with the
// marker; a report that settled only some leaves the cache to that round.
func (w *MailWorkflow) EmptyDeletedItems(
	ctx context.Context,
	folder domainmail.FolderReference,
) (EmptyFolderOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return EmptyFolderOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionEmptyDeletedItems); err != nil {
		return EmptyFolderOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return EmptyFolderOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureDeletedItems(ctx, folder, ErrEmptyFolderScope); err != nil {
		return EmptyFolderOutcome{}, err
	}
	if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		return EmptyFolderOutcome{}, fmt.Errorf("commit folder write marker: %w", err)
	}

	report, err := w.provider.EmptyFolder(ctx, folder)
	if err != nil {
		if appshared.OutcomeUnknown(err, ErrEmptyFolderOutcomeUnknown) {
			if errors.Is(err, ErrEmptyFolderOutcomeUnknown) {
				return EmptyFolderOutcome{}, fmt.Errorf("empty deleted items: %w", err)
			}
			return EmptyFolderOutcome{}, fmt.Errorf("empty deleted items: %w: %w", ErrEmptyFolderOutcomeUnknown, err)
		}
		return EmptyFolderOutcome{}, w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("empty deleted items: %w", err))
	}
	return w.settleEmptyFolder(ctx, folder, report)
}

// settleEmptyFolder applies a provider report: a settled folder drops its
// cached rows, an untouched one only its marker, and anything in between keeps
// both for the next delta round.
func (w *MailWorkflow) settleEmptyFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
	report EmptyFolderReport,
) (EmptyFolderOutcome, error) {
	outcome := EmptyFolderOutcome{Report: report}
	switch {
	case report.emptiedEverything():
		outcome.CacheErr = w.cache.RemoveCachedFolderMessages(ctx, folder)
		outcome.CacheCleared = outcome.CacheErr == nil
	case report.changedNothing():
		if err := w.cache.ClearFolderWriteSyncRequirement(ctx, folder); err != nil {
			return EmptyFolderOutcome{}, fmt.Errorf("clear folder write marker: %w", err)
		}
	default:
		outcome.SyncRequired = true
	}
	return outcome, nil
}

func (r EmptyFolderReport) emptiedEverything() bool {
	switch r.kind {
	case EmptyFolderNothing, EmptyFolderAll:
		return true
	case EmptyFolderItems:
		return r.counts.deleted == r.counts.total
	default:
		return false
	}
}

// changedNothing is true for a report whose every message was definitely
// refused or never tried, so the server folder is as it was.
func (r EmptyFolderReport) changedNothing() bool {
	return r.kind == EmptyFolderItems && r.counts.deleted == 0 && r.counts.uncertain == 0
}

// EmptyFolder moves the direct messages of a folder to Deleted Items so the
// user can recover them. Subfolders and their messages stay where they are.
//
// The folder must be a visible ordinary folder or a well-known folder other
// than Deleted Items, and Deleted Items must resolve. Both folders are
// reserved together and both get a durable write marker before dispatch; if the
// second marker cannot be committed the first is cleared and nothing is sent.
// The request is never retried.
//
// An uncertain outcome keeps both markers. A definite failure clears both. A
// report that moved every message removes the source's cached rows and marker
// but keeps the Deleted Items marker until a sync lists the moved messages.
func (w *MailWorkflow) EmptyFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
) (EmptyFolderOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return EmptyFolderOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionEmptyFolder); err != nil {
		return EmptyFolderOutcome{}, err
	}
	deletedItems, err := w.checkEmptyFolderTarget(ctx, folder)
	if err != nil {
		return EmptyFolderOutcome{}, err
	}
	reservation, err := w.reservations.ReserveFolders(folder, deletedItems)
	if err != nil {
		return EmptyFolderOutcome{}, err
	}
	defer reservation.Release()
	if err := w.stageEmptyFolder(ctx, folder, deletedItems); err != nil {
		return EmptyFolderOutcome{}, err
	}

	report, err := w.provider.EmptyFolderToDeletedItems(ctx, folder, deletedItems)
	if err != nil {
		if appshared.OutcomeUnknown(err, ErrEmptyFolderOutcomeUnknown) {
			if errors.Is(err, ErrEmptyFolderOutcomeUnknown) {
				return EmptyFolderOutcome{}, fmt.Errorf("empty folder: %w", err)
			}
			return EmptyFolderOutcome{}, fmt.Errorf("empty folder: %w: %w", ErrEmptyFolderOutcomeUnknown, err)
		}
		return EmptyFolderOutcome{}, w.clearFolderMarkersAfter(ctx, fmt.Errorf("empty folder: %w", err), folder, deletedItems)
	}
	return w.settleEmptyFolderToDeletedItems(ctx, folder, deletedItems, report), nil
}

// checkEmptyFolderTarget validates the account, the folder against a fresh
// hierarchy, and the Deleted Items role, and returns Deleted Items.
func (w *MailWorkflow) checkEmptyFolderTarget(
	ctx context.Context,
	folder domainmail.FolderReference,
) (domainmail.FolderReference, error) {
	if err := w.ensureAccountSyncReady(); err != nil {
		return domainmail.FolderReference{}, err
	}
	snapshot, err := w.freshHierarchy(ctx)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	if _, err := requireVisibleOrdinary(snapshot, folder); err != nil {
		return domainmail.FolderReference{}, err
	}
	resolution, err := w.resolveAllFolderKinds(ctx)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	deletedItemsID, assigned := resolution.Status(domainmail.FolderKindDeletedItems).Assigned()
	if !assigned {
		return domainmail.FolderReference{}, deletedItemsUnavailable()
	}
	if deletedItemsID == folder.FolderID() {
		return domainmail.FolderReference{}, ErrEmptyFolderScope
	}
	return domainmail.NewFolderReference(w.accountID, deletedItemsID), nil
}

// stageEmptyFolder repeats the checks under the reservation and commits the
// durable write marker of the folder, then of Deleted Items.
func (w *MailWorkflow) stageEmptyFolder(
	ctx context.Context,
	folder, deletedItems domainmail.FolderReference,
) error {
	current, err := w.checkEmptyFolderTarget(ctx, folder)
	if err != nil {
		return err
	}
	if current != deletedItems {
		return ErrFolderHierarchyChanged
	}
	visible, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("list cached mail folders: %w", err)
	}
	if _, found := findFolder(visible, folder); !found {
		return ErrFolderHierarchyChanged
	}
	if _, found := findFolder(visible, deletedItems); !found {
		return deletedItemsUnavailable()
	}
	if err := w.ensureFoldersWritable(ctx, folder, deletedItems); err != nil {
		return err
	}
	if err := w.cache.RequireFolderWriteSync(ctx, folder); err != nil {
		return fmt.Errorf("commit folder write marker: %w", err)
	}
	if err := w.cache.RequireFolderWriteSync(ctx, deletedItems); err != nil {
		return w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("commit folder write marker: %w", err))
	}
	return nil
}

func deletedItemsUnavailable() error {
	return &WellKnownFolderError{Kind: domainmail.FolderKindDeletedItems, Err: ErrWellKnownFolderUnavailable}
}

// settleEmptyFolderToDeletedItems applies a provider report to the two markers
// and the source's cached rows. Deleted Items keeps its marker whenever
// messages moved into it, because its cache does not list them yet.
func (w *MailWorkflow) settleEmptyFolderToDeletedItems(
	ctx context.Context,
	folder, deletedItems domainmail.FolderReference,
	report EmptyFolderReport,
) EmptyFolderOutcome {
	outcome := EmptyFolderOutcome{Report: report}
	switch {
	case report.Kind() == EmptyFolderNothing:
		w.dropSourceRows(ctx, folder, &outcome)
		w.clearDestinationMarker(ctx, deletedItems, &outcome)
	case report.changedNothing():
		if err := w.cache.ClearFolderWriteSyncRequirement(ctx, folder); err != nil {
			outcome.SyncRequired = true
			outcome.CacheErr = errors.Join(outcome.CacheErr, fmt.Errorf("clear folder write marker: %w", err))
		}
		w.clearDestinationMarker(ctx, deletedItems, &outcome)
	case report.emptiedEverything():
		w.dropSourceRows(ctx, folder, &outcome)
		outcome.DestinationSyncRequired = true
	default:
		outcome.SyncRequired = true
		outcome.DestinationSyncRequired = true
	}
	return outcome
}

func (w *MailWorkflow) dropSourceRows(ctx context.Context, folder domainmail.FolderReference, outcome *EmptyFolderOutcome) {
	err := w.cache.RemoveCachedFolderMessages(ctx, folder)
	outcome.CacheCleared = err == nil
	outcome.CacheErr = errors.Join(outcome.CacheErr, err)
}

func (w *MailWorkflow) clearDestinationMarker(ctx context.Context, deletedItems domainmail.FolderReference, outcome *EmptyFolderOutcome) {
	if err := w.cache.ClearFolderWriteSyncRequirement(ctx, deletedItems); err != nil {
		outcome.DestinationSyncRequired = true
		outcome.CacheErr = errors.Join(outcome.CacheErr, fmt.Errorf("clear folder write marker: %w", err))
	}
}

// clearFolderMarkersAfter removes the write markers of folders after a
// definite provider failure and returns that failure, joined with any cache
// failure.
func (w *MailWorkflow) clearFolderMarkersAfter(ctx context.Context, cause error, folders ...domainmail.FolderReference) error {
	for _, folder := range folders {
		cause = w.clearFolderMarkerAfter(ctx, folder, cause)
	}
	return cause
}
