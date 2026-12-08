package mail

import (
	"context"
	"errors"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SynchronizeAccount brings the cached folder tree up to date and runs one
// bounded delta round per folder.
//
// The folder tree follows the provider's folder delta when it has one, and is
// replaced by a full folder listing otherwise, including when the provider
// rejects the saved folder position. After a folder delta continuation, a
// folder whose messages changed, or whose unread count was never known, reads
// its own unread count, because that delta does not announce a count that
// changed alone.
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
	tree, err := w.syncFolderTree(ctx, cutoff)
	if err != nil {
		return SyncReport{}, err
	}
	folders := tree.folders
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
		folderPages, rebuilt, hadChanges, err := w.syncFolder(ctx, reference, cutoff, progress)
		if err != nil {
			return report, err
		}
		if err := w.refreshFolderUnread(ctx, tree, folder, hadChanges || rebuilt); err != nil {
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
// hadChanges reports that the folder's messages may have changed since the last
// sync that completed: a committed page carried a change, the provider reset
// the cursor, or this sync resumed a scan an earlier sync left unfinished.
func (w *MailWorkflow) syncFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
	cutoff time.Time,
	progress func(SyncProgress),
) (pages int, rebuilt, hadChanges bool, err error) {
	state, err := w.cache.EnsureFolderSyncState(ctx, folder, cutoff)
	if err != nil {
		return 0, rebuilt, hadChanges, fmt.Errorf("load folder sync state: %w", err)
	}
	hadChanges = state.NextLink().IsSome() || state.IsRebuilding()
	attempt := appshared.NewSyncAttempt()
	for {
		request := state.Request()
		link, resuming := request.Get()
		if err := attempt.StartRequest(link.Value(), !resuming); err != nil {
			return 0, rebuilt, hadChanges, err
		}
		response, err := w.provider.MessageDeltaPage(ctx, folder, request)
		if err != nil {
			return 0, rebuilt, hadChanges, fmt.Errorf("load message delta page: %w", err)
		}
		if resetLink, isReset := response.Reset(); isReset {
			state, err = w.cache.BeginMessageFullResync(ctx, folder, state, resetLink)
			if err != nil {
				return 0, rebuilt, hadChanges, fmt.Errorf("begin folder replacement: %w", err)
			}
			rebuilt = true
			if progress != nil {
				progress(SyncRebuilding)
			}
			if err := attempt.RestartAfterReset(); err != nil {
				return 0, rebuilt, hadChanges, err
			}
			continue
		}
		page, responseBytes, _ := response.Page()
		next := page.Progress()
		if err := attempt.AcceptPage(responseBytes, next.Link().Value(), !next.IsComplete()); err != nil {
			return 0, rebuilt, hadChanges, err
		}
		state, err = w.cache.CommitMessageDeltaPage(ctx, folder, state, page, time.Now().UTC())
		if err != nil {
			return 0, rebuilt, hadChanges, fmt.Errorf("commit message delta page: %w", err)
		}
		hadChanges = hadChanges || len(page.Changes()) > 0
		complete := !state.NextLink().IsSome()
		if err := attempt.PageCommitted(complete); err != nil {
			return 0, rebuilt, hadChanges, err
		}
		if complete {
			return attempt.Pages(), rebuilt, hadChanges, nil
		}
	}
}

// refreshFolderUnread reads folder's unread count from the provider and stores
// it when a folder delta left the stored report stale: the delta continuation
// does not announce a count that changed alone, so a folder whose messages
// changed, or whose count was never known, asks for its own. A folder whose
// unread count the delta itself reported already has a fresh one.
//
// A read that fails leaves the count unknown, which the next sync refreshes,
// rather than a count that no later sync would revisit.
func (w *MailWorkflow) refreshFolderUnread(
	ctx context.Context,
	tree syncedFolders,
	folder domainmail.Folder,
	messagesChanged bool,
) error {
	reference := folder.Reference()
	if !tree.incremental {
		return nil
	}
	if _, reported := tree.reportedUnread[reference.FolderID()]; reported {
		return nil
	}
	if !messagesChanged && folder.UnreadCount().IsSome() {
		return nil
	}
	unread, err := w.provider.FolderUnreadCount(ctx, reference)
	switch {
	case err == nil:
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return nil
	case errors.Is(err, ErrFolderNotFound):
		// The folder was removed after the folder delta; the next one drops it.
		return w.markUnreadUnknown(ctx, reference)
	default:
		return errors.Join(fmt.Errorf("load folder unread count: %w", err), w.markUnreadUnknown(ctx, reference))
	}
	if err := w.cache.RebaselineFolderUnread(ctx, reference, unread); err != nil {
		return fmt.Errorf("store folder unread count: %w", err)
	}
	return nil
}

func (w *MailWorkflow) markUnreadUnknown(ctx context.Context, folder domainmail.FolderReference) error {
	if err := w.cache.RebaselineFolderUnread(ctx, folder, domainshared.None[domainmail.UnreadCount]()); err != nil {
		return fmt.Errorf("store folder unread count: %w", err)
	}
	return nil
}
