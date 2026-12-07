package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

// ListContacts returns the cached contacts in provider order. It reads the
// cache only; a sync refreshes the contacts.
func (w *MailWorkflow) ListContacts(ctx context.Context) ([]domainmail.Contact, error) {
	contacts, err := w.cache.ListContacts(ctx, w.accountID)
	if err != nil {
		return nil, fmt.Errorf("list cached contacts: %w", err)
	}
	return contacts, nil
}

// syncContacts refreshes the cached contact snapshot for an account whose
// provider can read contacts.
//
// It never fails the mail sync for a contacts problem, so a mailbox that denies
// contacts still reads and writes mail. A failed read keeps the cached snapshot.
// Only what abandons the whole sync is returned: cancellation, an ended
// session, and another account's data.
func (w *MailWorkflow) syncContacts(ctx context.Context, report *SyncReport) error {
	capabilities, err := w.provider.MailCapabilities(ctx, w.accountID)
	if err != nil {
		return w.contactsReadFailed(ctx, report, err)
	}
	if !capabilities.Supports(domainaccount.MailActionReadContacts) {
		return nil
	}
	contacts, err := w.provider.ListContacts(ctx, w.accountID)
	switch {
	case err == nil:
		if err := w.cache.ReplaceContacts(ctx, w.accountID, contacts); err != nil {
			report.ContactsSyncFailed = true
		}
		return nil
	case errors.Is(err, appshared.ErrAccessDenied):
		report.ContactsAccessDenied = true
		return nil
	default:
		return w.contactsReadFailed(ctx, report, err)
	}
}

func (w *MailWorkflow) contactsReadFailed(ctx context.Context, report *SyncReport, err error) error {
	if ctx.Err() != nil ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, appshared.ErrSignInRequired) || errors.Is(err, appshared.ErrAccountMismatch) {
		return fmt.Errorf("read contacts: %w", err)
	}
	report.ContactsSyncFailed = true
	return nil
}
