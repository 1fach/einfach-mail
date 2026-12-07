package mail

import (
	"context"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SynchronizeAccount replaces the cached folder tree and runs one bounded
// delta round per folder.
//
// The first sync of an account fixes its cutoff at appshared.MailSyncWindow
// before syncStartedAt. A provider cursor reset starts a replacement
// snapshot and reports SyncRebuilding to progress, which may be nil. Mail
// writes stay blocked from the start of the sync until it succeeds.
//
// The report lists new unread Inbox messages, each at most once per workflow.
// An Inbox that has no completed round yet or is rebuilding, including one
// that resets during this sync, reports none, so a first sync or a rebuild
// never announces the backlog. When a folder after the Inbox fails, the
// returned report still lists the Inbox messages already committed, next to
// the error, because the next sync no longer sees them as new.
func (w *MailWorkflow) SynchronizeAccount(
	ctx context.Context,
	syncStartedAt time.Time,
	progress func(SyncProgress),
) (SyncReport, error) {
	reservation, err := w.reservations.ReserveAccount(w.accountID)
	if err != nil {
		return SyncReport{}, err
	}
	defer reservation.Release()
	return w.synchronizeReserved(ctx, syncStartedAt, progress)
}

func (w *MailWorkflow) synchronizeReserved(
	ctx context.Context,
	syncStartedAt time.Time,
	progress func(SyncProgress),
) (SyncReport, error) {
	w.recovery.MarkMailSyncRequired()
	cutoff := appshared.MailSyncCutoff(syncStartedAt.UTC())
	folders, err := w.provider.ListFolders(ctx, w.accountID)
	if err != nil {
		return SyncReport{}, fmt.Errorf("list provider mail folders: %w", err)
	}
	for _, folder := range folders {
		if err := w.ensureFolderAccount(folder.Reference()); err != nil {
			return SyncReport{}, err
		}
	}
	if err := w.cache.EnsureAccountSyncScope(ctx, w.accountID, cutoff); err != nil {
		return SyncReport{}, fmt.Errorf("store mail sync scope: %w", err)
	}
	if err := w.cache.ReplaceFolders(ctx, w.accountID, folders); err != nil {
		return SyncReport{}, fmt.Errorf("replace cached mail folders: %w", err)
	}
	if err := w.resolveFolderKinds(ctx); err != nil {
		return SyncReport{}, err
	}
	inbox, hasInbox := w.cachedInbox(ctx)
	var report SyncReport
	for _, folder := range folders {
		reference := folder.Reference()
		var watch inboxWatch
		if hasInbox && reference == inbox {
			watch, err = w.watchInbox(ctx, reference, cutoff)
			if err != nil {
				return report, err
			}
		}
		folderPages, rebuilt, err := w.syncFolder(ctx, reference, cutoff, progress)
		if err != nil {
			return report, err
		}
		report.PageCount += folderPages
		if watch.active && !rebuilt {
			report.NewInboxMessages = append(report.NewInboxMessages, w.newInboxMessages(ctx, watch)...)
		}
	}
	report.FolderCount = len(folders)
	if err := w.syncMasterCategories(ctx, &report); err != nil {
		return report, err
	}
	if err := w.syncContacts(ctx, &report); err != nil {
		return report, err
	}
	w.recovery.MarkMailSyncReady()
	return report, nil
}

// resolveFolderKinds asks the provider for folder roles while the cache has
// unresolved ones. A provider failure keeps them unresolved for a later sync.
func (w *MailWorkflow) resolveFolderKinds(ctx context.Context) error {
	unresolved, err := w.cache.HasUnresolvedFolderKinds(ctx, w.accountID)
	if err != nil {
		return fmt.Errorf("read cached folder kinds: %w", err)
	}
	if !unresolved {
		return nil
	}
	kinds, providerErr := w.provider.FolderKinds(ctx, w.accountID)
	if providerErr != nil {
		// The kinds stay unresolved and the next sync asks again.
		return nil
	}
	if err := w.cache.StoreFolderKinds(ctx, w.accountID, kinds); err != nil {
		return fmt.Errorf("store folder kinds: %w", err)
	}
	return nil
}

// cachedInbox returns the Inbox from the cached folders, so it sees the kinds
// resolveFolderKinds just stored. A cache that cannot list folders has no
// Inbox to watch; the folder syncs themselves report that failure.
func (w *MailWorkflow) cachedInbox(ctx context.Context) (domainmail.FolderReference, bool) {
	folders, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return domainmail.FolderReference{}, false
	}
	for _, folder := range folders {
		if kind, ok := folder.Kind().Get(); ok && kind == domainmail.FolderKindInbox {
			return folder.Reference(), true
		}
	}
	return domainmail.FolderReference{}, false
}

// inboxWatch is the Inbox as it was before a delta round. The zero value
// watches nothing.
type inboxWatch struct {
	active bool
	folder domainmail.FolderReference
	before map[domainshared.MessageID]struct{}
}

// watchInbox snapshots the cached Inbox when the coming round is an
// incremental one: it has a completed delta link and is not rebuilding. The
// first round and a replacement scan load the whole mailbox, so their
// messages are not new mail. Notifications are best effort: a cache that
// cannot list messages skips them without failing the sync.
func (w *MailWorkflow) watchInbox(
	ctx context.Context,
	inbox domainmail.FolderReference,
	cutoff time.Time,
) (inboxWatch, error) {
	state, err := w.cache.EnsureFolderSyncState(ctx, inbox, cutoff)
	if err != nil {
		return inboxWatch{}, fmt.Errorf("load folder sync state: %w", err)
	}
	if !state.DeltaLink().IsSome() || state.IsRebuilding() {
		return inboxWatch{}, nil
	}
	messages, err := w.cache.ListMessages(ctx, inbox)
	if err != nil {
		return inboxWatch{}, nil
	}
	before := make(map[domainshared.MessageID]struct{}, len(messages))
	for _, message := range messages {
		before[message.ID()] = struct{}{}
	}
	return inboxWatch{active: true, folder: inbox, before: before}, nil
}

// newInboxMessages returns the unread Inbox messages the round added that no
// earlier sync reported. Messages already cached, read, or reported before are
// not new.
func (w *MailWorkflow) newInboxMessages(ctx context.Context, watch inboxWatch) []NewInboxMessage {
	after, err := w.cache.ListMessages(ctx, watch.folder)
	if err != nil {
		return nil
	}
	var arrived []NewInboxMessage
	for _, message := range after {
		if _, cached := watch.before[message.ID()]; cached {
			continue
		}
		if message.Metadata().ReadState() != domainmail.ReadStateUnread || !w.notified.claim(message.ID()) {
			continue
		}
		arrived = append(arrived, NewInboxMessage{Folder: watch.folder, Message: message})
	}
	return arrived
}

// syncFolder runs one folder's delta rounds. rebuilt reports that the
// provider reset the cursor and the folder started a replacement snapshot.
func (w *MailWorkflow) syncFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
	cutoff time.Time,
	progress func(SyncProgress),
) (pages int, rebuilt bool, err error) {
	state, err := w.cache.EnsureFolderSyncState(ctx, folder, cutoff)
	if err != nil {
		return 0, rebuilt, fmt.Errorf("load folder sync state: %w", err)
	}
	attempt := appshared.NewSyncAttempt()
	for {
		request := state.Request()
		link, resuming := request.Get()
		if err := attempt.StartRequest(link.Value(), !resuming); err != nil {
			return 0, rebuilt, err
		}
		response, err := w.provider.MessageDeltaPage(ctx, folder, request)
		if err != nil {
			return 0, rebuilt, fmt.Errorf("load message delta page: %w", err)
		}
		if resetLink, isReset := response.Reset(); isReset {
			state, err = w.cache.BeginMessageFullResync(ctx, folder, state, resetLink)
			if err != nil {
				return 0, rebuilt, fmt.Errorf("begin folder replacement: %w", err)
			}
			rebuilt = true
			if progress != nil {
				progress(SyncRebuilding)
			}
			if err := attempt.RestartAfterReset(); err != nil {
				return 0, rebuilt, err
			}
			continue
		}
		page, responseBytes, _ := response.Page()
		next := page.Progress()
		if err := attempt.AcceptPage(responseBytes, next.Link().Value(), !next.IsComplete()); err != nil {
			return 0, rebuilt, err
		}
		state, err = w.cache.CommitMessageDeltaPage(ctx, folder, state, page, time.Now().UTC())
		if err != nil {
			return 0, rebuilt, fmt.Errorf("commit message delta page: %w", err)
		}
		complete := !state.NextLink().IsSome()
		if err := attempt.PageCommitted(complete); err != nil {
			return 0, rebuilt, err
		}
		if complete {
			return attempt.Pages(), rebuilt, nil
		}
	}
}
