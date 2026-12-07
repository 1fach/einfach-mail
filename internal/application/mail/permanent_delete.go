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

// PermanentDeleteOutcome is a provider-confirmed permanent delete. CacheErr is
// non-nil when the cache could not drop the row; the folder then stays blocked
// until the next sync removes it.
type PermanentDeleteOutcome struct {
	CacheErr error
}

// PermanentlyDeleteMessage deletes one cached message of Deleted Items so the
// user cannot recover it.
//
// The folder's durable write marker is committed before dispatch and the
// request is sent once, never retried. A definite provider failure clears the
// marker. An uncertain outcome keeps the marker and the cached row, and the
// next complete delta round of the folder decides it: a removed message was
// deleted, any other stays listed. The row is removed only after the provider
// confirms.
func (w *MailWorkflow) PermanentlyDeleteMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (PermanentDeleteOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return PermanentDeleteOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionPermanentDelete); err != nil {
		return PermanentDeleteOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return PermanentDeleteOutcome{}, err
	}
	defer reservation.Release()
	if err := w.ensureDeletedItems(ctx, folder, ErrPermanentDeleteScope); err != nil {
		return PermanentDeleteOutcome{}, err
	}
	if err := w.stageMessageWrite(ctx, folder, messageID); err != nil {
		return PermanentDeleteOutcome{}, err
	}

	if err := w.provider.PermanentDeleteMessage(ctx, folder, messageID); err != nil {
		if appshared.OutcomeUnknown(err, ErrPermanentDeleteOutcomeUnknown) {
			if errors.Is(err, ErrPermanentDeleteOutcomeUnknown) {
				return PermanentDeleteOutcome{}, fmt.Errorf("permanent delete: %w", err)
			}
			return PermanentDeleteOutcome{}, fmt.Errorf("permanent delete: %w: %w", ErrPermanentDeleteOutcomeUnknown, err)
		}
		return PermanentDeleteOutcome{}, w.clearFolderMarkerAfter(ctx, folder, fmt.Errorf("permanent delete: %w", err))
	}
	return PermanentDeleteOutcome{CacheErr: w.cache.RemoveCachedMessage(ctx, folder, messageID)}, nil
}

// ensureDeletedItems returns scopeErr for a folder the cache does not know as
// Deleted Items.
func (w *MailWorkflow) ensureDeletedItems(ctx context.Context, folder domainmail.FolderReference, scopeErr error) error {
	return w.ensureFolderKind(ctx, folder, domainmail.FolderKindDeletedItems, scopeErr)
}

// ensureFolderKind returns scopeErr for a folder the cache does not know as
// kind. A folder whose kind is unresolved is not any kind.
func (w *MailWorkflow) ensureFolderKind(
	ctx context.Context,
	folder domainmail.FolderReference,
	kind domainmail.FolderKind,
	scopeErr error,
) error {
	visible, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("list cached mail folders: %w", err)
	}
	found, ok := findFolder(visible, folder)
	if !ok {
		return scopeErr
	}
	if known, resolved := found.Kind().Get(); !resolved || known != kind {
		return scopeErr
	}
	return nil
}
