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

// ListMasterCategories returns the cached category catalog in provider order.
// It reads the cache only; a sync refreshes the catalog.
func (w *MailWorkflow) ListMasterCategories(ctx context.Context) ([]domainmail.MasterCategory, error) {
	categories, err := w.cache.ListMasterCategories(ctx, w.accountID)
	if err != nil {
		return nil, fmt.Errorf("list cached master categories: %w", err)
	}
	return categories, nil
}

// SetMessageCategories replaces the categories of one cached message, in any
// folder.
//
// requested is deduplicated ignoring case and bounded before anything else
// happens. The folder's durable write marker is committed before dispatch and
// the request is sent once, never retried. A definite provider failure clears
// the marker; an uncertain outcome, or a confirmation of another set, keeps the
// folder blocked until a complete delta round reconciles it.
func (w *MailWorkflow) SetMessageCategories(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested []domainmail.CategoryName,
) (CategoriesUpdateOutcome, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return CategoriesUpdateOutcome{}, err
	}
	normalized, err := domainmail.NormalizeCategories(requested)
	if err != nil {
		return CategoriesUpdateOutcome{}, err
	}
	if err := w.ensureMailAction(ctx, domainaccount.MailActionSetCategories); err != nil {
		return CategoriesUpdateOutcome{}, err
	}
	reservation, err := w.reserveFolderForWrite(ctx, folder)
	if err != nil {
		return CategoriesUpdateOutcome{}, err
	}
	defer reservation.Release()
	if err := w.stageMessageWrite(ctx, folder, messageID); err != nil {
		return CategoriesUpdateOutcome{}, err
	}

	confirmed, err := w.provider.SetMessageCategories(ctx, folder, messageID, normalized)
	stored, normalizeErr := domainmail.NormalizeCategories(confirmed)
	confirmsRequest := normalizeErr == nil && domainmail.EqualCategorySetsCaseInsensitive(stored, normalized)
	if err := w.confirmMessageUpdate(ctx, folder, err, confirmsRequest); err != nil {
		return CategoriesUpdateOutcome{}, err
	}
	return CategoriesUpdateOutcome{
		Categories: stored,
		CacheErr:   w.cache.SetMessageCategories(ctx, folder, messageID, stored),
	}, nil
}

// syncMasterCategories refreshes the cached category catalog for an account
// whose provider supports categories.
//
// It never fails the mail sync, so a mailbox that denies the catalog still
// reads and writes mail. A failed read keeps the cached catalog. Only
// cancellation is returned, because the caller's sync is then abandoned.
func (w *MailWorkflow) syncMasterCategories(ctx context.Context, report *SyncReport) error {
	capabilities, err := w.provider.MailCapabilities(ctx, w.accountID)
	if err != nil {
		return w.catalogReadFailed(ctx, report, err)
	}
	if !capabilities.Supports(domainaccount.MailActionSetCategories) {
		return nil
	}
	categories, err := w.provider.ListMasterCategories(ctx, w.accountID)
	switch {
	case err == nil:
		if err := w.cache.ReplaceMasterCategories(ctx, w.accountID, categories); err != nil {
			report.MasterCategoriesSyncFailed = true
		}
		return nil
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return nil
	case errors.Is(err, appshared.ErrAccessDenied):
		report.MasterCategoriesAccessDenied = true
		return nil
	default:
		return w.catalogReadFailed(ctx, report, err)
	}
}

func (w *MailWorkflow) catalogReadFailed(ctx context.Context, report *SyncReport, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("read master categories: %w", err)
	}
	report.MasterCategoriesSyncFailed = true
	return nil
}
