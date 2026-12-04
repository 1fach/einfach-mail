package mail

import (
	"context"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListCachedFolders returns the account's cached visible folders.
func (w *MailWorkflow) ListCachedFolders(ctx context.Context) ([]domainmail.Folder, error) {
	folders, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return nil, fmt.Errorf("list cached mail folders: %w", err)
	}
	return folders, nil
}

// ListCachedMessages returns a folder's cached messages, newest first.
func (w *MailWorkflow) ListCachedMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
) ([]domainmail.Message, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return nil, err
	}
	messages, err := w.cache.ListMessages(ctx, folder)
	if err != nil {
		return nil, fmt.Errorf("list cached messages: %w", err)
	}
	return messages, nil
}

// CachedSyncState returns a folder's checkpoint, if one exists.
func (w *MailWorkflow) CachedSyncState(
	ctx context.Context,
	folder domainmail.FolderReference,
) (SyncState, bool, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return SyncState{}, false, err
	}
	state, found, err := w.cache.LoadFolderSyncState(ctx, folder)
	if err != nil {
		return SyncState{}, false, fmt.Errorf("load folder sync state: %w", err)
	}
	return state, found, nil
}

// FolderWriteSyncRequired reports whether a folder is blocked until a
// complete delta round reconciles an earlier write.
func (w *MailWorkflow) FolderWriteSyncRequired(ctx context.Context, folder domainmail.FolderReference) (bool, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return false, err
	}
	required, err := w.cache.FolderWriteSyncRequired(ctx, folder)
	if err != nil {
		return false, fmt.Errorf("read folder write marker: %w", err)
	}
	return required, nil
}

// OpenMessage returns a cached message with its body prepared for display.
//
// A body missing from the cache is fetched once under the folder's
// reservation, stored raw, and sanitized only for display.
func (w *MailWorkflow) OpenMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (OpenedMessage, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return OpenedMessage{}, err
	}
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return OpenedMessage{}, err
	}
	body, fromCache := cached.Body.Get()
	if !fromCache {
		cached, body, fromCache, err = w.readOrFetchBody(ctx, folder, messageID)
		if err != nil {
			return OpenedMessage{}, err
		}
	}
	return OpenedMessage{
		message:         cached.Message,
		body:            PrepareMessageBodyForDisplay(body),
		loadedFromCache: fromCache,
	}, nil
}

func (w *MailWorkflow) readOrFetchBody(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (CachedMessage, domainmail.MessageBody, bool, error) {
	reservation, err := w.reservations.ReserveFolders(folder)
	if err != nil {
		return CachedMessage{}, domainmail.MessageBody{}, false, err
	}
	defer reservation.Release()
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return CachedMessage{}, domainmail.MessageBody{}, false, err
	}
	if body, found := cached.Body.Get(); found {
		return cached, body, true, nil
	}
	body, err := w.provider.FetchMessageBody(ctx, folder, messageID)
	if err != nil {
		return CachedMessage{}, domainmail.MessageBody{}, false, fmt.Errorf("fetch message body: %w", err)
	}
	if err := w.cache.StoreMessageBody(ctx, folder, messageID, body); err != nil {
		return CachedMessage{}, domainmail.MessageBody{}, false, fmt.Errorf("store message body: %w", err)
	}
	return cached, body, false, nil
}

func (w *MailWorkflow) readCachedMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (CachedMessage, error) {
	cached, found, err := w.cache.ReadMessage(ctx, folder, messageID)
	if err != nil {
		return CachedMessage{}, fmt.Errorf("read cached message: %w", err)
	}
	if !found {
		return CachedMessage{}, ErrMessageNotCached
	}
	return cached, nil
}

// LoadMessageHTML returns a message's body sanitized for the opt-in rich
// HTML view. It reads the raw cached body, fetching it only when missing,
// and never stores the sanitized output.
func (w *MailWorkflow) LoadMessageHTML(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (MessageHTMLForDisplay, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return MessageHTMLForDisplay{}, err
	}
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return MessageHTMLForDisplay{}, err
	}
	body, found := cached.Body.Get()
	if !found {
		_, body, _, err = w.readOrFetchBody(ctx, folder, messageID)
		if err != nil {
			return MessageHTMLForDisplay{}, err
		}
	}
	return PrepareMessageHTMLForDisplay(body), nil
}
