package mail

import (
	"context"
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// SynchronizeAccount replaces the cached folder tree and runs one bounded
// delta round per folder.
//
// The first sync of an account fixes its cutoff at appshared.MailSyncWindow
// before syncStartedAt. A provider cursor reset starts a replacement
// snapshot and reports SyncRebuilding to progress, which may be nil. Mail
// writes stay blocked from the start of the sync until it succeeds.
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
	pages := 0
	for _, folder := range folders {
		folderPages, err := w.syncFolder(ctx, folder.Reference(), cutoff, progress)
		if err != nil {
			return SyncReport{}, err
		}
		pages += folderPages
	}
	w.recovery.MarkMailSyncReady()
	return SyncReport{FolderCount: len(folders), PageCount: pages}, nil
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

func (w *MailWorkflow) syncFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
	cutoff time.Time,
	progress func(SyncProgress),
) (int, error) {
	state, err := w.cache.EnsureFolderSyncState(ctx, folder, cutoff)
	if err != nil {
		return 0, fmt.Errorf("load folder sync state: %w", err)
	}
	attempt := appshared.NewSyncAttempt()
	for {
		request := state.Request()
		link, resuming := request.Get()
		if err := attempt.StartRequest(link.Value(), !resuming); err != nil {
			return 0, err
		}
		response, err := w.provider.MessageDeltaPage(ctx, folder, request)
		if err != nil {
			return 0, fmt.Errorf("load message delta page: %w", err)
		}
		if resetLink, isReset := response.Reset(); isReset {
			state, err = w.cache.BeginMessageFullResync(ctx, folder, state, resetLink)
			if err != nil {
				return 0, fmt.Errorf("begin folder replacement: %w", err)
			}
			if progress != nil {
				progress(SyncRebuilding)
			}
			if err := attempt.RestartAfterReset(); err != nil {
				return 0, err
			}
			continue
		}
		page, responseBytes, _ := response.Page()
		next := page.Progress()
		if err := attempt.AcceptPage(responseBytes, next.Link().Value(), !next.IsComplete()); err != nil {
			return 0, err
		}
		state, err = w.cache.CommitMessageDeltaPage(ctx, folder, state, page, time.Now().UTC())
		if err != nil {
			return 0, fmt.Errorf("commit message delta page: %w", err)
		}
		complete := !state.NextLink().IsSome()
		if err := attempt.PageCommitted(complete); err != nil {
			return 0, err
		}
		if complete {
			return attempt.Pages(), nil
		}
	}
}
