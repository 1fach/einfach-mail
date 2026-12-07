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
}

// NewMailWorkflow returns a workflow for accountID. Workflows that share
// reservations and recovery state serialize conflicting operations and
// share write readiness; an AccountSession wires them for one account.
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

// AccountID returns the account this workflow is bound to.
func (w *MailWorkflow) AccountID() domainshared.AccountID { return w.accountID }

// SyncProgress is a notable step of an account sync.
type SyncProgress int

const (
	// SyncRebuilding means a folder started replacing its cached snapshot.
	SyncRebuilding SyncProgress = iota + 1
)

// SyncReport summarizes an account sync.
//
// NewInboxMessages lists the unread messages the sync added to the Inbox that
// no earlier sync of this workflow reported. A failed sync can still carry
// the ones it committed before it failed.
//
// MasterCategoriesAccessDenied is true when the provider refused to read the
// category catalog, which means the account never granted the permission to
// read it. MasterCategoriesSyncFailed is true when the catalog could not be
// read or cached for any other reason. Either way the previously cached
// catalog stays and the mail sync itself is unaffected.
//
// ContactsAccessDenied and ContactsSyncFailed say the same of the contacts that
// recipient suggestions use: denied means the account never granted the
// permission to read them, and either way the cached contacts stay.
type SyncReport struct {
	FolderCount                  int
	PageCount                    int
	NewInboxMessages             []NewInboxMessage
	MasterCategoriesAccessDenied bool
	MasterCategoriesSyncFailed   bool
	ContactsAccessDenied         bool
	ContactsSyncFailed           bool
}

// Format prints counts only for every verb, as the new messages hold senders
// and subjects.
func (r SyncReport) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, fmt.Sprintf(
		"SyncReport{folder_count: %d, page_count: %d, new_inbox_messages: %d}",
		r.FolderCount, r.PageCount, len(r.NewInboxMessages),
	))
}

// OpenedMessage is a cached message with its body prepared for display.
type OpenedMessage struct {
	message         domainmail.Message
	body            MessageBodyForDisplay
	loadedFromCache bool
}

// Message returns the cached message metadata.
func (m OpenedMessage) Message() domainmail.Message { return m.message }

// Body returns the body after the display policy.
func (m OpenedMessage) Body() MessageBodyForDisplay { return m.body }

// LoadedFromCache reports whether the body came from the cache rather than the provider.
func (m OpenedMessage) LoadedFromCache() bool { return m.loadedFromCache }

// Format prints the redacted form for every verb.
func (m OpenedMessage) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(
		state,
		fmt.Sprintf("OpenedMessage{message: <redacted>, body: %v, loaded_from_cache: %t}", m.body, m.loadedFromCache),
	)
}

// ReadStateUpdateOutcome is a provider-confirmed read state. CacheErr is
// non-nil when the cache could not store it; the next sync reconciles it.
type ReadStateUpdateOutcome struct {
	State    domainmail.ReadState
	CacheErr error
}

// CategoriesUpdateOutcome is a provider-confirmed category list for one
// message. CacheErr is non-nil when the cache could not store it; the folder
// then stays blocked until the next sync reconciles it.
type CategoriesUpdateOutcome struct {
	Categories []domainmail.CategoryName
	CacheErr   error
}

// FollowUpFlagUpdateOutcome is a provider-confirmed follow-up status.
// CacheErr is non-nil when the cache could not store it; the next sync
// reconciles it.
type FollowUpFlagUpdateOutcome struct {
	Status   domainmail.FollowUpFlagStatus
	CacheErr error
}

// CacheOutcome is whether a provider-confirmed move or copy reached the cache.
type CacheOutcome int

const (
	// ConfirmedAndCached means the provider confirmed the change and the cache applied it.
	ConfirmedAndCached CacheOutcome = iota + 1
	// ConfirmedNeedsSync means the provider confirmed the change but the cache
	// could not apply it; writes stay blocked until the account syncs.
	ConfirmedNeedsSync
)

// WellKnownFolderMoveOutcome is a confirmed move into a well-known folder.
type WellKnownFolderMoveOutcome struct {
	Destination domainmail.FolderReference
	Cache       CacheOutcome
}

// MarkFolderReadReconciliation is whether cached state needs a folder delta
// sync after a mark-folder-read request.
type MarkFolderReadReconciliation int

const (
	// MarkFolderReadNotRequired means the provider changed nothing.
	MarkFolderReadNotRequired MarkFolderReadReconciliation = iota + 1
	// MarkFolderReadFolderDeltaRequired means the folder stays blocked until
	// a complete delta round reconciles it.
	MarkFolderReadFolderDeltaRequired
)

// MarkFolderReadOutcome is the provider report and the reconciliation it needs.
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
