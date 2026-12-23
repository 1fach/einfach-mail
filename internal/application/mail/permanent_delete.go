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

// PermanentDeleteOutcome's CacheErr leaves the folder blocked until the next
// sync removes the row.
type PermanentDeleteOutcome struct {
	CacheErr error
}

// PermanentlyDeleteMessage deletes a message of Deleted Items so the user cannot
// recover it.
//
// The folder's durable write marker is committed before dispatch, and the
// request is sent once, never retried. A definite provider failure clears the
// marker. An uncertain outcome keeps the marker and the cached row until the
// folder's next complete delta round decides it: a removed message was deleted,
// any other stays listed.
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

func (w *MailWorkflow) ensureDeletedItems(ctx context.Context, folder domainmail.FolderReference, scopeErr error) error {
	return w.ensureFolderKind(ctx, folder, domainmail.FolderKindDeletedItems, scopeErr)
}

// ensureFolderKind also returns scopeErr for a folder of unresolved kind.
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
