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

// syncedFolders is the folder tree a sync pass reconciled with the provider.
type syncedFolders struct {
	// folders are the visible folders, each synced after the tree is stored.
	folders []domainmail.Folder
	// incremental reports that the tree came from a folder delta continuation.
	// Only then can a folder keep an unread report an earlier sync stored.
	incremental bool
	// reportedUnread holds the folders whose unread count this pass took from
	// the provider's folder delta. No other folder has a report from this pass.
	reportedUnread map[domainshared.FolderID]struct{}
}

// syncFolderTree brings the cached folder tree up to date. It continues a saved
// folder delta when the provider has one and falls back to listing every
// folder when the provider has no folder delta, rejects the saved position, or
// returns a round that does not describe a coherent tree.
func (w *MailWorkflow) syncFolderTree(ctx context.Context, cutoff time.Time) (syncedFolders, error) {
	tree, usedDelta, err := w.syncFolderDelta(ctx, cutoff)
	if err != nil || usedDelta {
		return tree, err
	}
	return w.syncFolderList(ctx, cutoff)
}

func (w *MailWorkflow) syncFolderList(ctx context.Context, cutoff time.Time) (syncedFolders, error) {
	folders, err := w.provider.ListFolders(ctx, w.accountID)
	if err != nil {
		return syncedFolders{}, fmt.Errorf("list provider mail folders: %w", err)
	}
	for _, folder := range folders {
		if err := w.ensureFolderAccount(folder.Reference()); err != nil {
			return syncedFolders{}, err
		}
	}
	if err := w.ensureSyncScope(ctx, cutoff); err != nil {
		return syncedFolders{}, err
	}
	if err := w.cache.ReplaceFolders(ctx, w.accountID, folders); err != nil {
		return syncedFolders{}, fmt.Errorf("replace cached mail folders: %w", err)
	}
	return syncedFolders{folders: folders}, nil
}

func (w *MailWorkflow) ensureSyncScope(ctx context.Context, cutoff time.Time) error {
	if err := w.cache.EnsureAccountSyncScope(ctx, w.accountID, cutoff); err != nil {
		return fmt.Errorf("store mail sync scope: %w", err)
	}
	return nil
}

// syncFolderDelta reports false, with no error, when the caller must list every folder.
func (w *MailWorkflow) syncFolderDelta(ctx context.Context, cutoff time.Time) (syncedFolders, bool, error) {
	cursor, hasCursor, err := w.cache.LoadFolderDeltaCursor(ctx, w.accountID)
	if err != nil {
		return syncedFolders{}, false, fmt.Errorf("load folder delta cursor: %w", err)
	}
	continuation := domainshared.None[domainmail.FolderDeltaCursor]()
	if hasCursor {
		continuation = domainshared.Some(cursor)
	}
	round, err := w.provider.FolderDelta(ctx, w.accountID, continuation)
	switch {
	case err == nil:
	case errors.Is(err, appshared.ErrUnsupportedOperation):
		return syncedFolders{}, false, nil
	case hasCursor && errors.Is(err, appshared.ErrDeltaCursorRejected):
		return syncedFolders{}, false, w.dropFolderDeltaCursor(ctx)
	default:
		return syncedFolders{}, false, fmt.Errorf("load folder delta: %w", err)
	}

	if hasCursor {
		return w.applyFolderDeltaRound(ctx, cutoff, cursor, round)
	}
	return w.storeInitialFolderDelta(ctx, cutoff, round)
}

func (w *MailWorkflow) dropFolderDeltaCursor(ctx context.Context) error {
	if err := w.cache.ClearFolderDeltaCursor(ctx, w.accountID); err != nil {
		return fmt.Errorf("clear folder delta cursor: %w", err)
	}
	return nil
}

// storeInitialFolderDelta replaces the cached tree with the visible tree an
// initial round lists, and saves the round's link with it.
func (w *MailWorkflow) storeInitialFolderDelta(
	ctx context.Context,
	cutoff time.Time,
	round domainmail.FolderDeltaRound,
) (syncedFolders, bool, error) {
	if !round.IsInitial() {
		return syncedFolders{}, false, nil
	}
	folders, root, ok := visibleFolderTree(w.accountID, round.Changes())
	if !ok {
		return syncedFolders{}, false, nil
	}
	if err := w.ensureSyncScope(ctx, cutoff); err != nil {
		return syncedFolders{}, false, err
	}
	cursor := domainmail.NewFolderDeltaCursor(round.NextLink(), root)
	if err := w.cache.ReplaceFoldersWithCursor(ctx, w.accountID, folders, cursor); err != nil {
		return syncedFolders{}, false, fmt.Errorf("replace cached mail folders: %w", err)
	}
	return syncedFolders{folders: folders}, true, nil
}

// applyFolderDeltaRound applies a continuation round to the cached tree. A round
// the cache refuses as a broken tree drops the cursor, so the caller lists
// every folder and rebuilds the tree.
func (w *MailWorkflow) applyFolderDeltaRound(
	ctx context.Context,
	cutoff time.Time,
	cursor domainmail.FolderDeltaCursor,
	round domainmail.FolderDeltaRound,
) (syncedFolders, bool, error) {
	if round.IsInitial() {
		return syncedFolders{}, false, w.dropFolderDeltaCursor(ctx)
	}
	upserts, removed, reported, ok := folderDeltaWrites(w.accountID, cursor.MailboxRoot(), round.Changes())
	if !ok {
		return syncedFolders{}, false, w.dropFolderDeltaCursor(ctx)
	}
	if err := w.ensureSyncScope(ctx, cutoff); err != nil {
		return syncedFolders{}, false, err
	}
	next := domainmail.NewFolderDeltaCursor(round.NextLink(), cursor.MailboxRoot())
	err := w.cache.ApplyFolderDelta(ctx, w.accountID, upserts, removed, next)
	if errors.Is(err, appshared.ErrCacheInvalidData) {
		return syncedFolders{}, false, w.dropFolderDeltaCursor(ctx)
	}
	if err != nil {
		return syncedFolders{}, false, fmt.Errorf("apply cached folder delta: %w", err)
	}
	folders, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return syncedFolders{}, false, fmt.Errorf("list cached mail folders: %w", err)
	}
	return syncedFolders{folders: folders, incremental: true, reportedUnread: reported}, true, nil
}

// lastFolderChanges keeps the final change for each folder, in the order the
// folders first appeared.
func lastFolderChanges(changes []domainmail.FolderDeltaChange) []domainmail.FolderDeltaChange {
	index := make(map[domainshared.FolderID]int, len(changes))
	last := make([]domainmail.FolderDeltaChange, 0, len(changes))
	for _, change := range changes {
		if at, seen := index[change.ID()]; seen {
			last[at] = change
			continue
		}
		index[change.ID()] = len(last)
		last = append(last, change)
	}
	return last
}

// visibleFolderTree builds the folders an initial round lists. Removed and
// hidden folders, and every folder below a hidden one, are left out.
//
// It reports false unless the visible folders form one coherent tree: every
// folder names a parent, all top-level folders share one parent that is not
// itself listed (the mailbox root), and every folder reaches that root.
func visibleFolderTree(
	accountID domainshared.AccountID,
	changes []domainmail.FolderDeltaChange,
) ([]domainmail.Folder, domainshared.FolderID, bool) {
	var none domainshared.FolderID
	upserts := make(map[domainshared.FolderID]domainmail.FolderDeltaChange, len(changes))
	order := make([]domainshared.FolderID, 0, len(changes))
	for _, change := range lastFolderChanges(changes) {
		if change.IsRemoved() {
			continue
		}
		upserts[change.ID()] = change
		order = append(order, change.ID())
	}

	hidden := hiddenFolders(upserts)
	var visible []domainmail.FolderDeltaChange
	for _, id := range order {
		if _, isHidden := hidden[id]; !isHidden {
			visible = append(visible, upserts[id])
		}
	}
	if len(visible) == 0 {
		return nil, none, false
	}

	listed := make(map[domainshared.FolderID]struct{}, len(visible))
	for _, change := range visible {
		listed[change.ID()] = struct{}{}
	}
	var root domainshared.FolderID
	hasRoot := false
	for _, change := range visible {
		parent, ok := change.ParentID().Get()
		if !ok {
			return nil, none, false
		}
		if _, inTree := listed[parent]; inTree {
			continue
		}
		if hasRoot && parent != root {
			return nil, none, false
		}
		root, hasRoot = parent, true
	}
	if !hasRoot {
		return nil, none, false
	}

	folders := make([]domainmail.Folder, 0, len(visible))
	for _, change := range visible {
		folder, err := newDeltaFolder(accountID, root, change)
		if err != nil {
			return nil, none, false
		}
		folders = append(folders, folder)
	}
	if !reachesRoot(folders) {
		return nil, none, false
	}
	return folders, root, true
}

// hiddenFolders returns the hidden folders and every folder below one.
func hiddenFolders(upserts map[domainshared.FolderID]domainmail.FolderDeltaChange) map[domainshared.FolderID]struct{} {
	children := make(map[domainshared.FolderID][]domainshared.FolderID, len(upserts))
	var queue []domainshared.FolderID
	hidden := map[domainshared.FolderID]struct{}{}
	for id, change := range upserts {
		if parent, ok := change.ParentID().Get(); ok {
			children[parent] = append(children[parent], id)
		}
		if change.IsHidden() {
			hidden[id] = struct{}{}
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, child := range children[id] {
			if _, seen := hidden[child]; !seen {
				hidden[child] = struct{}{}
				queue = append(queue, child)
			}
		}
	}
	return hidden
}

// reachesRoot reports whether every folder's parent chain ends at a top-level folder.
func reachesRoot(folders []domainmail.Folder) bool {
	parents := make(map[domainshared.FolderID]domainshared.Option[domainmail.FolderReference], len(folders))
	for _, folder := range folders {
		parents[folder.Reference().FolderID()] = folder.Parent()
	}
	for _, folder := range folders {
		id := folder.Reference().FolderID()
		for steps := 0; ; steps++ {
			parent, known := parents[id]
			if !known || steps > len(folders) {
				return false
			}
			next, hasParent := parent.Get()
			if !hasParent {
				break
			}
			id = next.FolderID()
		}
	}
	return true
}

func newDeltaFolder(
	accountID domainshared.AccountID,
	root domainshared.FolderID,
	change domainmail.FolderDeltaChange,
) (domainmail.Folder, error) {
	parent := domainshared.None[domainmail.FolderReference]()
	if parentID, ok := change.ParentID().Get(); ok && parentID != root {
		parent = domainshared.Some(domainmail.NewFolderReference(accountID, parentID))
	}
	folder, err := domainmail.NewFolder(
		domainmail.NewFolderReference(accountID, change.ID()),
		parent,
		change.DisplayName(),
	)
	if err != nil {
		return domainmail.Folder{}, err
	}
	return folder.WithUnreadCount(change.UnreadCount()), nil
}

// folderDeltaWrites splits a continuation round into the folders to upsert and
// the folder IDs to remove, and lists the upserts that carry an unread count.
// A hidden folder is removed, since the cache holds only visible folders. It
// reports false for an upsert that names no parent or builds no valid folder.
func folderDeltaWrites(
	accountID domainshared.AccountID,
	root domainshared.FolderID,
	changes []domainmail.FolderDeltaChange,
) ([]domainmail.Folder, []domainshared.FolderID, map[domainshared.FolderID]struct{}, bool) {
	var upserts []domainmail.Folder
	var removed []domainshared.FolderID
	reported := map[domainshared.FolderID]struct{}{}
	for _, change := range lastFolderChanges(changes) {
		if change.IsRemoved() || change.IsHidden() {
			removed = append(removed, change.ID())
			continue
		}
		if !change.ParentID().IsSome() {
			return nil, nil, nil, false
		}
		folder, err := newDeltaFolder(accountID, root, change)
		if err != nil {
			return nil, nil, nil, false
		}
		upserts = append(upserts, folder)
		if change.UnreadCount().IsSome() {
			reported[change.ID()] = struct{}{}
		}
	}
	return upserts, removed, reported, true
}
