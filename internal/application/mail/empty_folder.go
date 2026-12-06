package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

// EmptyFolderOutcome is what an empty of Deleted Items left behind.
type EmptyFolderOutcome struct {
	Report EmptyFolderReport
	// CacheCleared means every cached message of the folder was removed and the
	// folder is writable again: the server confirmed the whole folder gone.
	CacheCleared bool
	// SyncRequired means the run did not settle every message. The cache is
	// unchanged and the folder stays blocked until a complete delta round
	// decides each message.
	SyncRequired bool
	// CacheErr is non-nil when the server confirmed the empty but the cache
	// could not drop the rows; the folder then stays blocked until the next sync.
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
