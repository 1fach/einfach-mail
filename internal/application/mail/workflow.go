package mail

import (
	"context"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// MailWorkflow runs one account's mail synchronization, cached browsing,
// message actions, folder management, and sends.
//
// Every write checks the provider's capabilities first, then reserves the
// folders or account it changes, then commits any durable recovery marker,
// and only then dispatches one provider request. It is safe for concurrent use.
type MailWorkflow struct {
	accountID    domainshared.AccountID
	provider     MailProvider
	cache        MailCache
	reservations *appshared.ReservationRegistry
	recovery     *appshared.AccountRecovery
	notified     notifiedMessages

	recoveryOrder composerRecoveryOrder
}

// NewMailWorkflow returns a workflow for accountID. Workflows that share
// reservations and recovery state serialize conflicting operations and share
// write readiness.
func NewMailWorkflow(
	accountID domainshared.AccountID,
	provider MailProvider,
	cache MailCache,
	reservations *appshared.ReservationRegistry,
	recovery *appshared.AccountRecovery,
) *MailWorkflow {
	return &MailWorkflow{
		accountID:    accountID,
		provider:     provider,
		cache:        cache,
		reservations: reservations,
		recovery:     recovery,
	}
}

func (w *MailWorkflow) AccountID() domainshared.AccountID { return w.accountID }

type SyncProgress int

const (
	SyncRebuilding SyncProgress = iota + 1
)

// SyncReport summarizes an account sync.
//
// NewInboxMessages lists the unread messages added to the Inbox that no earlier
// sync of this workflow reported. A failed sync can still carry the ones it
// committed.
//
// An AccessDenied field means the account never granted the permission to read
// the category catalog or the contacts. A SyncFailed field means they could not
// be read or cached for any other reason. Either way the cached copy stays and
// the mail sync is unaffected.
type SyncReport struct {
	FolderCount                  int
	PageCount                    int
	NewInboxMessages             []NewInboxMessage
	MasterCategoriesAccessDenied bool
	MasterCategoriesSyncFailed   bool
	ContactsAccessDenied         bool
	ContactsSyncFailed           bool
}

// Format prints counts only, because the new messages hold senders and subjects.
func (r SyncReport) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf(
		"SyncReport{folder_count: %d, page_count: %d, new_inbox_messages: %d}",
		r.FolderCount, r.PageCount, len(r.NewInboxMessages),
	))
}

type OpenedMessage struct {
	message         domainmail.Message
	body            MessageBodyForDisplay
	recipients      domainmail.MessageRecipients
	loadedFromCache bool
}

func (m OpenedMessage) Message() domainmail.Message { return m.message }

func (m OpenedMessage) Body() MessageBodyForDisplay { return m.body }

// Recipients are the message's To, Cc and Bcc. They come from the same read as
// the body.
func (m OpenedMessage) Recipients() domainmail.MessageRecipients { return m.recipients }

func (m OpenedMessage) LoadedFromCache() bool { return m.loadedFromCache }

func (m OpenedMessage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(
		state,
		fmt.Sprintf("OpenedMessage{message: <redacted>, body: %v, loaded_from_cache: %t}", m.body, m.loadedFromCache),
	)
}

// ReadStateUpdateOutcome's CacheErr is reconciled by the next sync.
type ReadStateUpdateOutcome struct {
	State    domainmail.ReadState
	CacheErr error
}

// CategoriesUpdateOutcome's CacheErr leaves the folder blocked until the next
// sync reconciles it.
type CategoriesUpdateOutcome struct {
	Categories []domainmail.CategoryName
	CacheErr   error
}

// FollowUpFlagUpdateOutcome's CacheErr is reconciled by the next sync.
type FollowUpFlagUpdateOutcome struct {
	Status   domainmail.FollowUpFlagStatus
	CacheErr error
}

type CacheOutcome int

const (
	ConfirmedAndCached CacheOutcome = iota + 1
	// ConfirmedNeedsSync means the cache could not apply the confirmed change,
	// so writes stay blocked until the account syncs.
	ConfirmedNeedsSync
)

type WellKnownFolderMoveOutcome struct {
	Destination domainmail.FolderReference
	Cache       CacheOutcome
}

type MarkFolderReadReconciliation int

const (
	MarkFolderReadNotRequired MarkFolderReadReconciliation = iota + 1
	// MarkFolderReadFolderDeltaRequired means the folder stays blocked until
	// a complete delta round reconciles it.
	MarkFolderReadFolderDeltaRequired
)

type MarkFolderReadOutcome struct {
	Report         MarkFolderReadReport
	Reconciliation MarkFolderReadReconciliation
}

func (w *MailWorkflow) ensureFolderAccount(folders ...domainmail.FolderReference) error {
	for _, folder := range folders {
		if folder.AccountID() != w.accountID {
			return appshared.ErrAccountMismatch
		}
	}
	return nil
}

func (w *MailWorkflow) ensureAccountSyncReady() error {
	if !w.recovery.MailSyncReady() {
		return ErrAccountSyncRequired
	}
	return nil
}

func (w *MailWorkflow) capabilities(ctx context.Context) (domainaccount.MailCapabilities, error) {
	capabilities, err := w.provider.MailCapabilities(ctx, w.accountID)
	if err != nil {
		return domainaccount.MailCapabilities{}, fmt.Errorf("read mail capabilities: %w", err)
	}
	return capabilities, nil
}

func (w *MailWorkflow) ensureMailAction(ctx context.Context, action domainaccount.MailAction) error {
	capabilities, err := w.capabilities(ctx)
	if err != nil {
		return err
	}
	if !capabilities.Supports(action) {
		return appshared.ErrUnsupportedOperation
	}
	return nil
}

// reconciliation blocks mail writes until the next account sync unless the
// operation completes it. Use it as:
//
//	guard := w.beginReconciliation()
//	defer guard.finish()
type reconciliation struct {
	recovery *appshared.AccountRecovery
	complete bool
}

func (w *MailWorkflow) beginReconciliation() *reconciliation {
	return &reconciliation{recovery: w.recovery}
}

func (r *reconciliation) markComplete() { r.complete = true }

func (r *reconciliation) finish() {
	if !r.complete {
		r.recovery.MarkMailSyncRequired()
	}
}
