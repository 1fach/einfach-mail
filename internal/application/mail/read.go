package mail

import (
	"context"
	"fmt"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (w *MailWorkflow) ListCachedFolders(ctx context.Context) ([]domainmail.Folder, error) {
	folders, err := w.cache.ListFolders(ctx, w.accountID)
	if err != nil {
		return nil, fmt.Errorf("list cached mail folders: %w", err)
	}
	return folders, nil
}

// ListCachedMessages returns messages newest first.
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

// OpenMessage fetches a body and recipients missing from the cache once under
// the folder's reservation, stores both raw, and sanitizes the body only for
// display. A message whose content is cached opens with no provider call.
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
	content, fromCache := cached.Content.Get()
	if !fromCache {
		cached, content, fromCache, err = w.readOrFetchContent(ctx, folder, messageID)
		if err != nil {
			return OpenedMessage{}, err
		}
	}
	return OpenedMessage{
		message:         cached.Message,
		body:            PrepareMessageBodyForDisplay(content.Body()),
		recipients:      content.Recipients(),
		loadedFromCache: fromCache,
	}, nil
}

func (w *MailWorkflow) readOrFetchContent(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (CachedMessage, domainmail.MessageContent, bool, error) {
	reservation, err := w.reservations.ReserveFolders(folder)
	if err != nil {
		return CachedMessage{}, domainmail.MessageContent{}, false, err
	}
	defer reservation.Release()
	cached, err := w.readCachedMessage(ctx, folder, messageID)
	if err != nil {
		return CachedMessage{}, domainmail.MessageContent{}, false, err
	}
	if content, found := cached.Content.Get(); found {
		return cached, content, true, nil
	}
	content, err := w.provider.FetchMessageContent(ctx, folder, messageID)
	if err != nil {
		return CachedMessage{}, domainmail.MessageContent{}, false, fmt.Errorf("fetch message content: %w", err)
	}
	if err := w.cache.StoreMessageContent(ctx, folder, messageID, content); err != nil {
		return CachedMessage{}, domainmail.MessageContent{}, false, fmt.Errorf("store message content: %w", err)
	}
	return cached, content, false, nil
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

// LoadMessageHTML reads the raw cached body, fetching it only when missing, and
// never stores the sanitized output.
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
	content, found := cached.Content.Get()
	if !found {
		_, content, _, err = w.readOrFetchContent(ctx, folder, messageID)
		if err != nil {
			return MessageHTMLForDisplay{}, err
		}
	}
	return PrepareMessageHTMLForDisplay(content.Body()), nil
}
