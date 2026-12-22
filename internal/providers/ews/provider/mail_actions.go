package provider

import (
	"context"
	"errors"
	"fmt"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/transport"
	"einfach-mail/internal/providers/ews/wire"
)

const unreadQueryPageSize = 100

// SetMessageInferenceClassification implements [appmail.MailProvider]. Focused
// and Other is a Microsoft Graph feature, so EWS never offers it and a call is
// refused without any request.
func (p *Provider) SetMessageInferenceClassification(
	context.Context,
	domainmail.FolderReference,
	domainshared.MessageID,
	domainmail.InferenceClassification,
) (domainmail.InferenceClassification, error) {
	return 0, appshared.ErrUnsupportedOperation
}

// SetSenderInferenceClassificationOverride implements [appmail.MailProvider].
// It is refused for the same reason as SetMessageInferenceClassification.
func (p *Provider) SetSenderInferenceClassificationOverride(
	context.Context,
	domainshared.AccountID,
	domainmail.SenderClassificationOverride,
) (domainmail.InferenceClassification, error) {
	return 0, appshared.ErrUnsupportedOperation
}

// ListMasterCategories implements [appmail.MailProvider]. Categories are a
// Microsoft Graph feature, so EWS never offers them and a call is refused
// without any request.
func (p *Provider) ListMasterCategories(
	context.Context,
	domainshared.AccountID,
) ([]domainmail.MasterCategory, error) {
	return nil, appshared.ErrUnsupportedOperation
}

// ListContacts implements [appmail.MailProvider]. Contacts sync is a Microsoft
// Graph feature, so EWS never offers it and a call is refused without any
// request.
func (p *Provider) ListContacts(context.Context, domainshared.AccountID) ([]domainmail.Contact, error) {
	return nil, appshared.ErrUnsupportedOperation
}

// SetMessageCategories implements [appmail.MailProvider]. It is refused for the
// same reason as ListMasterCategories.
func (p *Provider) SetMessageCategories(
	context.Context,
	domainmail.FolderReference,
	domainshared.MessageID,
	[]domainmail.CategoryName,
) ([]domainmail.CategoryName, error) {
	return nil, appshared.ErrUnsupportedOperation
}

// SetMessageReadState implements [appmail.MailProvider].
func (p *Provider) SetMessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.ReadState,
) (domainmail.ReadState, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return 0, err
	}
	v, err := session.ews.EnsureVersion(ctx)
	if err != nil {
		return 0, mapSessionReadError(err)
	}

	it, err := fetchFreshMessageItem(ctx, session, messageID.Value())
	if err != nil {
		return 0, err
	}

	isRead := requested == domainmail.ReadStateRead
	if isRead && v < wire.Exchange2013SP1 && it.ReadReceiptPending() {
		if err := suppressReadReceiptsFor(ctx, session, []wire.ItemID{it.ItemID}); err != nil {
			return 0, err
		}
	}

	op := wire.MarkRead([]wire.BaseItemID{it.ItemID}, isRead, v)
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return 0, mapMessageUpdateWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return 0, appmail.ErrMessageUpdateOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return 0, mapMessageUpdateResponseError(msgErr)
	}
	if len(msg.Items.Items) > 0 {
		updated := msg.Items.Items[0]
		if !isMessageDerivedElement(updated.Kind()) {
			return 0, appmail.ErrMessageUpdateOutcomeUnknown
		}
		session.rememberItemID(updated.ItemID)
	}
	return requested, nil
}

// MarkFolderRead implements [appmail.MailProvider]. Uses MarkAllItemsAsRead on
// Exchange 2013+ and falls back to paginated unread search + batched
// UpdateItem (with SuppressReadReceipt pre-send when RN_PENDING) on < 2013.
func (p *Provider) MarkFolderRead(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.MarkFolderReadReport, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return appmail.MarkFolderReadReport{}, err
	}
	v, err := session.ews.EnsureVersion(ctx)
	if err != nil {
		return appmail.MarkFolderReadReport{}, mapSessionReadError(err)
	}

	if v >= wire.Exchange2013 {
		return p.markFolderReadNative(ctx, session, folder)
	}
	return p.markFolderReadBatched(ctx, session, folder, v)
}

func (p *Provider) markFolderReadNative(
	ctx context.Context,
	session *accountSession,
	folder domainmail.FolderReference,
) (appmail.MarkFolderReadReport, error) {
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.MarkAllItemsAsRead{
		Read:    true,
		Folders: wire.FolderIDs{wire.FolderID{ID: folder.FolderID().Value()}},
	})
	if err != nil {
		return appmail.MarkFolderReadReport{}, mapMessageUpdateWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.MarkFolderReadReport{}, appmail.ErrMessageUpdateOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.HasCode(msgErr, wire.CodeFolderNotFound) {
			return appmail.MarkFolderReadReport{}, fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, msgErr)
		}
		return appmail.MarkFolderReadReport{}, mapCommonError(msgErr)
	}
	return appmail.FolderLevelReport(appmail.MarkFolderReadConfirmed), nil
}

func (p *Provider) markFolderReadBatched(
	ctx context.Context,
	session *accountSession,
	folder domainmail.FolderReference,
	v wire.Version,
) (appmail.MarkFolderReadReport, error) {
	unread, err := findUnreadMessageIDs(ctx, session, folder.FolderID().Value())
	if err != nil {
		return appmail.MarkFolderReadReport{}, err
	}
	total := len(unread)
	if total == 0 {
		return appmail.NoUnreadReport(), nil
	}

	var breakdown appmail.MarkFolderReadBreakdown
	for start := 0; start < total; start += wire.MaxGetItemBatch {
		end := min(start+wire.MaxGetItemBatch, total)
		batch := unread[start:end]

		if ok, stop := suppressBatchReadReceipts(ctx, session, batch, v, &breakdown); stop {
			breakdown.NotAttempted += total - end
			return buildItemsReport(total, breakdown)
		} else if !ok {
			continue
		}

		if stop := applyMarkReadBatch(ctx, session, batch, v, &breakdown); stop {
			breakdown.NotAttempted += total - end
			return buildItemsReport(total, breakdown)
		}
	}
	return buildItemsReport(total, breakdown)
}

func suppressBatchReadReceipts(
	ctx context.Context,
	session *accountSession,
	batch []wire.Item,
	v wire.Version,
	breakdown *appmail.MarkFolderReadBreakdown,
) (proceed bool, stop bool) {
	if v >= wire.Exchange2013SP1 {
		return true, false
	}
	var pendingReceipts []wire.ItemID
	for _, it := range batch {
		if it.ReadReceiptPending() {
			pendingReceipts = append(pendingReceipts, it.ItemID)
		}
	}
	if len(pendingReceipts) == 0 {
		return true, false
	}
	if err := suppressReadReceiptsFor(ctx, session, pendingReceipts); err != nil {
		if errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) {
			breakdown.Uncertain += len(batch)
			return false, true
		}
		breakdown.Failed += len(batch)
		return false, false
	}
	return true, false
}

func applyMarkReadBatch(
	ctx context.Context,
	session *accountSession,
	batch []wire.Item,
	v wire.Version,
	breakdown *appmail.MarkFolderReadBreakdown,
) (stop bool) {
	baseIDs := make([]wire.BaseItemID, len(batch))
	for i, it := range batch {
		baseIDs[i] = it.ItemID
	}
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.MarkRead(baseIDs, true, v))
	if err != nil {
		return recordMarkReadBatchError(err, resp, len(batch), breakdown)
	}
	tallyBatchMessages(resp.Messages.Items, breakdown)
	if handled := len(resp.Messages.Items); handled < len(batch) {
		breakdown.Uncertain += len(batch) - handled
	}
	return false
}

func recordMarkReadBatchError(
	err error,
	resp wire.ItemResponse,
	batchLen int,
	breakdown *appmail.MarkFolderReadBreakdown,
) (stop bool) {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		breakdown.Uncertain += batchLen
		return true
	}
	var throttled *transport.ThrottledError
	if errors.As(err, &throttled) {
		tallyBatchMessages(resp.Messages.Items, breakdown)
		if handled := len(resp.Messages.Items); handled < batchLen {
			breakdown.Failed += batchLen - handled
		}
		return true
	}
	breakdown.Failed += batchLen
	return false
}

func tallyBatchMessages(items []wire.ItemMessage, breakdown *appmail.MarkFolderReadBreakdown) {
	for _, m := range items {
		if m.Err() == nil {
			breakdown.Confirmed++
		} else {
			breakdown.Failed++
		}
	}
}

func buildItemsReport(total int, breakdown appmail.MarkFolderReadBreakdown) (appmail.MarkFolderReadReport, error) {
	counts, err := appmail.NewMarkFolderReadCounts(total, breakdown)
	if err != nil {
		return appmail.MarkFolderReadReport{}, err
	}
	return appmail.ItemsReport(counts), nil
}

func findUnreadMessageIDs(
	ctx context.Context,
	session *accountSession,
	folderID string,
) ([]wire.Item, error) {
	unread := []wire.Item{}
	offset := 0
	for {
		resp, err := ews.Call[wire.FindItemResponse](ctx, session.ews, wire.FindItem{
			Folders: wire.FolderIDs{wire.FolderID{ID: folderID}},
			Shape: wire.ItemShape{
				BaseShape:            wire.ShapeIDOnly,
				AdditionalProperties: wire.Paths{wire.MessageFlagsProperty},
			},
			IndexedPage: &wire.IndexedPageItemView{
				MaxEntries: unreadQueryPageSize,
				Offset:     offset,
			},
			Restriction: wire.Comparison{
				Op:    "IsEqualTo",
				Path:  wire.FieldURI{FieldURI: "message:IsRead"},
				Value: "false",
			},
		})
		if err != nil {
			return nil, mapMessageReadError(err)
		}
		msg, err := resp.Messages.Single()
		if err != nil {
			return nil, appshared.ErrInvalidResponse
		}
		if msgErr := msg.Err(); msgErr != nil {
			return nil, mapMessageReadError(msgErr)
		}
		for _, it := range msg.RootFolder.Items.Items {
			if isMessageDerivedElement(it.Kind()) && it.ItemID.ID != "" {
				unread = append(unread, it)
			}
		}
		if msg.RootFolder.Complete() || len(msg.RootFolder.Items.Items) == 0 {
			return unread, nil
		}
		offset += len(msg.RootFolder.Items.Items)
	}
}

func suppressReadReceiptsFor(
	ctx context.Context,
	session *accountSession,
	ids []wire.ItemID,
) error {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.SuppressReadReceipts{IDs: ids})
	if err != nil {
		return mapMessageUpdateWriteError(err)
	}
	for _, m := range resp.Messages.Items {
		if msgErr := m.Err(); msgErr != nil {
			if wire.HasCode(msgErr, wire.CodeItemNotFound) {
				return appmail.ErrMessageChanged
			}
			return mapMessageUpdateResponseError(msgErr)
		}
	}
	return nil
}

// SetMessageFollowUpFlagStatus implements [appmail.MailProvider].
func (p *Provider) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.FollowUpFlagStatus,
) (domainmail.FollowUpFlagStatus, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return 0, err
	}
	it, err := fetchFreshMessageItem(ctx, session, messageID.Value())
	if err != nil {
		return 0, err
	}
	wireFlag, err := toWireFlagStatus(status)
	if err != nil {
		return 0, err
	}
	op, err := wire.SetFollowUpFlag([]wire.BaseItemID{it.ItemID}, wireFlag, time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("%w: %w", appshared.ErrInvalidResponse, err)
	}
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return 0, mapMessageUpdateWriteError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return 0, appmail.ErrMessageUpdateOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return 0, mapMessageUpdateResponseError(msgErr)
	}
	if len(msg.Items.Items) > 0 {
		updated := msg.Items.Items[0]
		if !isMessageDerivedElement(updated.Kind()) {
			return 0, appmail.ErrMessageUpdateOutcomeUnknown
		}
		session.rememberItemID(updated.ItemID)
	}
	return status, nil
}

// MoveMessage implements [appmail.MailProvider]. Never refuses for read-receipt risk.
func (p *Provider) MoveMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (domainshared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	session, err := p.requireSession(source.AccountID())
	if err != nil {
		return domainshared.MessageID{}, err
	}
	return p.transferMessage(ctx, session, messageID, destination.FolderID(), false)
}

// CopyMessage implements [appmail.MailProvider].
func (p *Provider) CopyMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (domainshared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	session, err := p.requireSession(source.AccountID())
	if err != nil {
		return domainshared.MessageID{}, err
	}
	return p.transferMessage(ctx, session, messageID, destination.FolderID(), true)
}

func (p *Provider) transferMessage(
	ctx context.Context,
	session *accountSession,
	messageID domainshared.MessageID,
	destinationFolderID domainshared.FolderID,
	isCopy bool,
) (domainshared.MessageID, error) {
	unknownErr := appmail.ErrMoveOutcomeUnknown
	if isCopy {
		unknownErr = appmail.ErrCopyOutcomeUnknown
	}
	var op wire.Operation
	dest := wire.FolderID{ID: destinationFolderID.Value()}
	ids := wire.ItemIDs{wire.ItemID{ID: messageID.Value()}}
	if isCopy {
		op = wire.CopyItem{Destination: dest, IDs: ids}
	} else {
		op = wire.MoveItem{Destination: dest, IDs: ids}
	}

	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, op)
	if err != nil {
		return domainshared.MessageID{}, mapTransferError(err, unknownErr)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainshared.MessageID{}, unknownErr
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domainshared.MessageID{}, mapMessageUpdateResponseError(msgErr)
	}
	if len(msg.Items.Items) == 0 || msg.Items.Items[0].ItemID.ID == "" {
		// Pre-2010 SP1 servers omit ReturnNewItemIds; returning the unknown
		// outcome signals MailWorkflow to require a destination sync.
		return domainshared.MessageID{}, fmt.Errorf("transfer completed without returned item id: %w", unknownErr)
	}
	moved := msg.Items.Items[0]
	if !isMessageDerivedElement(moved.Kind()) {
		return domainshared.MessageID{}, unknownErr
	}
	session.rememberItemID(moved.ItemID)
	newID, err := domainshared.NewMessageID(moved.ItemID.ID)
	if err != nil {
		return domainshared.MessageID{}, unknownErr
	}
	return newID, nil
}

// SetJunkStatus implements [appmail.MailProvider]. Uses MarkAsJunk on Exchange
// 2013+ and falls back to MoveItem on older servers. Never refuses for
// read-receipt risk.
func (p *Provider) SetJunkStatus(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.JunkStatus,
	destinationFolderID domainshared.FolderID,
) (domainshared.MessageID, error) {
	session, err := p.requireSession(source.AccountID())
	if err != nil {
		return domainshared.MessageID{}, err
	}
	v, err := session.ews.EnsureVersion(ctx)
	if err != nil {
		return domainshared.MessageID{}, mapSessionReadError(err)
	}
	if v < wire.Exchange2013 {
		return p.transferMessage(ctx, session, messageID, destinationFolderID, false)
	}

	resp, err := ews.Call[wire.MarkAsJunkResponse](ctx, session.ews, wire.MarkAsJunk{
		IsJunk: status == domainmail.JunkStatusJunk,
		Move:   true,
		IDs:    wire.ItemIDs{wire.ItemID{ID: messageID.Value()}},
	})
	if err != nil {
		return domainshared.MessageID{}, mapTransferError(err, appmail.ErrMoveOutcomeUnknown)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return domainshared.MessageID{}, appmail.ErrMoveOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		return domainshared.MessageID{}, mapMessageUpdateResponseError(msgErr)
	}
	if msg.MovedItemID == nil || msg.MovedItemID.ID == "" {
		return domainshared.MessageID{}, fmt.Errorf("mark as junk completed without moved item id: %w", appmail.ErrMoveOutcomeUnknown)
	}
	session.rememberItemID(*msg.MovedItemID)
	newID, err := domainshared.NewMessageID(msg.MovedItemID.ID)
	if err != nil {
		return domainshared.MessageID{}, appmail.ErrMoveOutcomeUnknown
	}
	return newID, nil
}

// EmptyFolder empties folder with EmptyFolder HardDelete, leaving its
// subfolders alone. It is one request on Exchange 2010 and later; an older
// server fails before any request is built. The request is sent once.
func (p *Provider) EmptyFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return appmail.EmptyFolderReport{}, err
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.EmptyFolder{
		Type:             wire.DeleteHard,
		DeleteSubFolders: false,
		Folders:          wire.FolderIDs{wire.FolderID{ID: folder.FolderID().Value()}},
	})
	if err != nil {
		return appmail.EmptyFolderReport{}, mapTransferError(err, appmail.ErrEmptyFolderOutcomeUnknown)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.EmptyFolderReport{}, appmail.ErrEmptyFolderOutcomeUnknown
	}
	if err := msg.Err(); err != nil {
		return appmail.EmptyFolderReport{}, mapMessageUpdateResponseError(err)
	}
	return appmail.FolderEmptiedReport(), nil
}

// EmptyFolderToDeletedItems moves the direct messages of folder to Deleted
// Items with EmptyFolder DeleteType MoveToDeletedItems, leaving its subfolders
// alone, so the user can recover them. It is one request on Exchange 2010 and
// later; an older server fails before any request is built. The request is
// sent once. Per docs/ews-design.md section 5 it makes no read-receipt check
// and scans nothing first.
func (p *Provider) EmptyFolderToDeletedItems(
	ctx context.Context,
	folder domainmail.FolderReference,
	deletedItems domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return appmail.EmptyFolderReport{}, err
	}
	if deletedItems.AccountID() != folder.AccountID() {
		return appmail.EmptyFolderReport{}, appshared.ErrAccountMismatch
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.EmptyFolder{
		Type:             wire.DeleteMoveToDeletedItems,
		DeleteSubFolders: false,
		Folders:          wire.FolderIDs{wire.FolderID{ID: folder.FolderID().Value()}},
	})
	if err != nil {
		if isUncertainEWSWriteError(err) {
			return appmail.EmptyFolderReport{}, fmt.Errorf("%w: %w", appmail.ErrEmptyFolderOutcomeUnknown, err)
		}
		return appmail.EmptyFolderReport{}, mapCommonError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.EmptyFolderReport{}, appmail.ErrEmptyFolderOutcomeUnknown
	}
	if msgErr := msg.Err(); msgErr != nil {
		if wire.HasCode(msgErr, wire.CodeTimeoutExpired, wire.CodeInternalServerError) {
			return appmail.EmptyFolderReport{}, fmt.Errorf("%w: %w", appmail.ErrEmptyFolderOutcomeUnknown, msgErr)
		}
		return appmail.EmptyFolderReport{}, mapMessageUpdateResponseError(msgErr)
	}
	return appmail.FolderEmptiedReport(), nil
}

// PermanentDeleteMessage deletes a message with DeleteItem HardDelete, which
// no client can recover. ErrorItemNotFound is a definite failure and not a
// confirmation: another client may have moved the message, and reporting a
// deletion that did not happen would be false. The request is sent once.
func (p *Provider) PermanentDeleteMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) error {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return err
	}
	resp, err := ews.Call[wire.SimpleResponse](ctx, session.ews, wire.DeleteItem{
		Type: wire.DeleteHard,
		IDs:  wire.ItemIDs{wire.ItemID{ID: messageID.Value()}},
	})
	if err != nil {
		return mapTransferError(err, appmail.ErrPermanentDeleteOutcomeUnknown)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return appmail.ErrPermanentDeleteOutcomeUnknown
	}
	if err := msg.Err(); err != nil {
		return mapMessageUpdateResponseError(err)
	}
	return nil
}

func fetchFreshMessageItem(ctx context.Context, session *accountSession, itemID string) (wire.Item, error) {
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetItem{
		IDs: wire.ItemIDs{wire.ItemID{ID: itemID}},
		Shape: wire.ItemShape{
			BaseShape:            wire.ShapeIDOnly,
			AdditionalProperties: wire.Paths{wire.MessageFlagsProperty, wire.FieldURI{FieldURI: "message:IsRead"}},
		},
	})
	if err != nil {
		return wire.Item{}, mapMessageReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return wire.Item{}, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return wire.Item{}, mapMessageReadError(msgErr)
	}
	it, err := msg.Items.Single()
	if err != nil {
		return wire.Item{}, appshared.ErrInvalidResponse
	}
	if !isMessageDerivedElement(it.Kind()) {
		return wire.Item{}, appmail.ErrUnsupportedItemKind
	}
	if it.ItemID.ChangeKey == "" {
		return wire.Item{}, appshared.ErrInvalidResponse
	}
	session.rememberItemID(it.ItemID)
	return it, nil
}

func toWireFlagStatus(status domainmail.FollowUpFlagStatus) (wire.FlagStatus, error) {
	switch status {
	case domainmail.FollowUpFlagged:
		return wire.Flagged, nil
	case domainmail.FollowUpComplete:
		return wire.FlagComplete, nil
	case domainmail.FollowUpNotFlagged:
		return wire.NotFlagged, nil
	default:
		return 0, appshared.ErrInvalidResponse
	}
}

func mapMessageUpdateWriteError(err error) error {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", appmail.ErrMessageUpdateOutcomeUnknown, err)
	}
	return mapCommonError(err)
}

func mapTransferError(err error, unknownErr error) error {
	if errors.Is(err, transport.ErrOutcomeUnknown) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", unknownErr, err)
	}
	return mapCommonError(err)
}

func mapMessageUpdateResponseError(err error) error {
	if wire.HasCode(err, wire.CodeItemNotFound, "ErrorStaleObject", "ErrorInvalidChangeKey", "ErrorIrresolvableConflict") {
		return fmt.Errorf("%w: %w", appmail.ErrMessageChanged, err)
	}
	if wire.HasCode(err, wire.CodeFolderNotFound) {
		return fmt.Errorf("%w: %w", appmail.ErrFolderNotFound, err)
	}
	return mapCommonError(err)
}
