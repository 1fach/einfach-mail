// Package router selects between the Microsoft Graph and Exchange EWS providers
// behind the application ports, enforcing single-account ProviderKind binding and
// capability gating before dispatch.
package router

import (
	"context"
	"sync"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var (
	_ appaccount.AccountProvider   = (*AccountProviderRouter)(nil)
	_ appaccount.SessionProvider   = (*AccountProviderRouter)(nil)
	_ appmail.MailProvider         = (*AccountProviderRouter)(nil)
	_ appcalendar.CalendarProvider = (*AccountProviderRouter)(nil)
)

type Provider interface {
	appaccount.AccountProvider
	appaccount.SessionProvider
}

type activeBinding struct {
	kind         appaccount.ProviderKind
	accountID    domainshared.AccountID
	capabilities domainaccount.Capabilities
}

// AccountProviderRouter routes calls to the single active provider, checking
// ProviderKind and declared capabilities before dispatch.
type AccountProviderRouter struct {
	graph                 Provider
	ews                   Provider
	microsoft365Available bool

	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	active      domainshared.Option[activeBinding]
}

// NewAccountProviderRouter accepts a nil provider when one is unconfigured.
// microsoft365Available controls whether Microsoft 365 sign-in and
// reauthorization are permitted.
func NewAccountProviderRouter(
	graph Provider,
	ews Provider,
	microsoft365Available bool,
) *AccountProviderRouter {
	return &AccountProviderRouter{
		graph:                 graph,
		ews:                   ews,
		microsoft365Available: microsoft365Available,
	}
}

func (r *AccountProviderRouter) ActiveProviderKind() (appaccount.ProviderKind, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	binding, ok := r.active.Get()
	if !ok {
		return 0, false
	}
	return binding.kind, true
}

func (r *AccountProviderRouter) RestoreAccount(ctx context.Context) (appaccount.ConnectedAccount, bool, error) {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	if r.isActive() {
		return appaccount.ConnectedAccount{}, false, appaccount.ErrAccountAlreadyConnected
	}

	if r.ews != nil {
		_, ewsSaved, err := r.ews.SavedCredentialAccountID(ctx)
		if err != nil {
			return appaccount.ConnectedAccount{}, false, err
		}
		if ewsSaved {
			return r.restoreFrom(ctx, appaccount.ProviderExchangeEws, r.ews)
		}
	}

	if r.graph != nil {
		return r.restoreFrom(ctx, appaccount.ProviderMicrosoftGraph, r.graph)
	}
	return appaccount.ConnectedAccount{}, false, nil
}

func (r *AccountProviderRouter) restoreFrom(
	ctx context.Context,
	expectedKind appaccount.ProviderKind,
	backend Provider,
) (appaccount.ConnectedAccount, bool, error) {
	account, found, err := backend.RestoreAccount(ctx)
	if err != nil || !found {
		return appaccount.ConnectedAccount{}, false, err
	}
	if account.ProviderKind != expectedKind {
		return appaccount.ConnectedAccount{}, false, appshared.ErrInvalidResponse
	}
	r.setActive(expectedKind, account.Profile)
	return account, true, nil
}

// SavedCredentialAccountID does not activate a session.
func (r *AccountProviderRouter) SavedCredentialAccountID(ctx context.Context) (domainshared.AccountID, bool, error) {
	if r.ews != nil {
		id, found, err := r.ews.SavedCredentialAccountID(ctx)
		if err != nil || found {
			return id, found, err
		}
	}
	if r.graph != nil {
		return r.graph.SavedCredentialAccountID(ctx)
	}
	return domainshared.AccountID{}, false, nil
}

func (r *AccountProviderRouter) ConnectAccount(
	ctx context.Context,
	request appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	if r.isActive() {
		return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
	}

	switch request.Kind() {
	case appaccount.ProviderMicrosoftGraph:
		if !r.microsoft365Available || r.graph == nil {
			return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
		}
		if r.ews != nil {
			if _, found, err := r.ews.SavedCredentialAccountID(ctx); err != nil {
				return appaccount.ConnectedAccount{}, err
			} else if found {
				return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
			}
		}
		return r.connectWith(ctx, appaccount.ProviderMicrosoftGraph, r.graph, request, cancellation)

	case appaccount.ProviderExchangeEws:
		if r.ews == nil {
			return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
		}
		if _, found, err := r.SavedCredentialAccountID(ctx); err != nil {
			return appaccount.ConnectedAccount{}, err
		} else if found {
			return appaccount.ConnectedAccount{}, appaccount.ErrAccountAlreadyConnected
		}
		return r.connectWith(ctx, appaccount.ProviderExchangeEws, r.ews, request, cancellation)

	default:
		return appaccount.ConnectedAccount{}, appshared.ErrUnsupportedOperation
	}
}

func (r *AccountProviderRouter) connectWith(
	ctx context.Context,
	expectedKind appaccount.ProviderKind,
	backend Provider,
	request appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	account, err := backend.ConnectAccount(ctx, request, cancellation)
	if err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	if account.ProviderKind != expectedKind {
		return appaccount.ConnectedAccount{}, appshared.ErrInvalidResponse
	}
	r.setActive(expectedKind, account.Profile)
	return account, nil
}

func (r *AccountProviderRouter) DiscoverExchangeEwsEndpoint(
	ctx context.Context,
	request appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	if r.ews == nil {
		return appaccount.ExchangeEwsDiscoveryResult{}, appshared.ErrUnsupportedOperation
	}
	return r.ews.DiscoverExchangeEwsEndpoint(ctx, request)
}

func (r *AccountProviderRouter) ReauthorizeAccount(
	ctx context.Context,
	expected domainshared.AccountID,
	request appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	binding, ok := r.activeBinding()
	if !ok {
		return appaccount.ConnectedAccount{}, appaccount.ErrAccountNotConnected
	}
	if binding.accountID != expected {
		return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
	}
	if binding.kind == appaccount.ProviderMicrosoftGraph && !r.microsoft365Available {
		return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
	}
	backend := r.backendForKind(binding.kind)
	if backend == nil {
		return appaccount.ConnectedAccount{}, appshared.ErrServiceUnavailable
	}
	account, err := backend.ReauthorizeAccount(ctx, expected, request, cancellation)
	if err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	if account.ProviderKind != binding.kind {
		return appaccount.ConnectedAccount{}, appshared.ErrInvalidResponse
	}
	if account.Profile.ID() != expected {
		return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
	}
	r.setActive(binding.kind, account.Profile)
	return account, nil
}

func (r *AccountProviderRouter) SignOut(ctx context.Context) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	var targetKind appaccount.ProviderKind
	if binding, ok := r.activeBinding(); ok {
		targetKind = binding.kind
	} else if r.ews != nil {
		_, found, err := r.ews.SavedCredentialAccountID(ctx)
		if err != nil {
			return err
		}
		if found {
			targetKind = appaccount.ProviderExchangeEws
		} else {
			targetKind = appaccount.ProviderMicrosoftGraph
		}
	} else {
		targetKind = appaccount.ProviderMicrosoftGraph
	}

	if backend := r.backendForKind(targetKind); backend != nil {
		if err := backend.SignOut(ctx); err != nil {
			return err
		}
	}
	r.clearActive()
	return nil
}

func (r *AccountProviderRouter) MailCapabilities(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainaccount.MailCapabilities, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return domainaccount.MailCapabilities{}, err
	}
	return backend.MailCapabilities(ctx, accountID)
}

func (r *AccountProviderRouter) ListFolders(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domainmail.Folder, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return nil, err
	}
	return backend.ListFolders(ctx, accountID)
}

func (r *AccountProviderRouter) FolderDelta(
	ctx context.Context,
	accountID domainshared.AccountID,
	continuation domainshared.Option[domainmail.FolderDeltaCursor],
) (domainmail.FolderDeltaRound, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return domainmail.FolderDeltaRound{}, err
	}
	return backend.FolderDelta(ctx, accountID, continuation)
}

func (r *AccountProviderRouter) FolderUnreadCount(
	ctx context.Context,
	folder domainmail.FolderReference,
) (domainshared.Option[domainmail.UnreadCount], error) {
	backend, err := r.requireMailRead(folder.AccountID())
	if err != nil {
		return domainshared.None[domainmail.UnreadCount](), err
	}
	return backend.FolderUnreadCount(ctx, folder)
}

func (r *AccountProviderRouter) FreshFolderHierarchy(
	ctx context.Context,
	accountID domainshared.AccountID,
) (appmail.FolderHierarchySnapshot, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return appmail.FolderHierarchySnapshot{}, err
	}
	return backend.FreshFolderHierarchy(ctx, accountID)
}

func (r *AccountProviderRouter) CreateFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderCreateRequest,
) (domainmail.FolderReference, error) {
	if parent, ok := request.Parent.Get(); ok && parent.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionCreateFolder)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	return backend.CreateFolder(ctx, accountID, request)
}

func (r *AccountProviderRouter) RenameFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderRenameRequest,
	expectedParent domainmail.FolderReference,
) (domainmail.FolderReference, error) {
	if request.Folder.AccountID() != accountID || expectedParent.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionRenameFolder)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	return backend.RenameFolder(ctx, accountID, request, expectedParent)
}

func (r *AccountProviderRouter) MoveFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	request appmail.FolderMoveRequest,
) (domainmail.FolderReference, error) {
	if request.Folder.AccountID() != accountID || request.Destination.AccountID() != accountID {
		return domainmail.FolderReference{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionMoveFolder)
	if err != nil {
		return domainmail.FolderReference{}, err
	}
	return backend.MoveFolder(ctx, accountID, request)
}

func (r *AccountProviderRouter) DeleteFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	folder domainmail.FolderReference,
) error {
	if folder.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionDeleteFolder)
	if err != nil {
		return err
	}
	return backend.DeleteFolder(ctx, accountID, folder)
}

func (r *AccountProviderRouter) MessageDeltaPage(
	ctx context.Context,
	folder domainmail.FolderReference,
	continuation domainshared.Option[domainmail.DeltaLink],
) (appmail.DeltaResponse, error) {
	backend, err := r.requireMailRead(folder.AccountID())
	if err != nil {
		return appmail.DeltaResponse{}, err
	}
	return backend.MessageDeltaPage(ctx, folder, continuation)
}

func (r *AccountProviderRouter) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	cursor domainshared.Option[appmail.SearchCursor],
) (appmail.SearchPage, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionSearchServer)
	if err != nil {
		return appmail.SearchPage{}, err
	}
	return backend.SearchMessages(ctx, folder, query, cursor)
}

func (r *AccountProviderRouter) FetchMessageContent(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) (domainmail.MessageContent, error) {
	backend, err := r.requireMailRead(folder.AccountID())
	if err != nil {
		return domainmail.MessageContent{}, err
	}
	return backend.FetchMessageContent(ctx, folder, messageID)
}

// ListMessageAttachments delegates to the active provider without requiring
// write capabilities so read-only accounts can list attachments.
func (r *AccountProviderRouter) ListMessageAttachments(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) ([]domainmail.Attachment, error) {
	backend, err := r.requireMailRead(folder.AccountID())
	if err != nil {
		return nil, err
	}
	return backend.ListMessageAttachments(ctx, folder, messageID)
}

// DownloadMessageAttachment delegates to the active provider without requiring
// write capabilities so read-only accounts can download and save attachments.
func (r *AccountProviderRouter) DownloadMessageAttachment(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	attachmentID domainmail.AttachmentID,
) ([]byte, error) {
	backend, err := r.requireMailRead(folder.AccountID())
	if err != nil {
		return nil, err
	}
	return backend.DownloadMessageAttachment(ctx, folder, messageID, attachmentID)
}

func (r *AccountProviderRouter) SetMessageReadState(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.ReadState,
) (domainmail.ReadState, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionSetReadState)
	if err != nil {
		return 0, err
	}
	return backend.SetMessageReadState(ctx, folder, messageID, requested)
}

func (r *AccountProviderRouter) MarkFolderRead(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.MarkFolderReadReport, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionMarkFolderRead)
	if err != nil {
		return appmail.MarkFolderReadReport{}, err
	}
	return backend.MarkFolderRead(ctx, folder)
}

func (r *AccountProviderRouter) SetMessageFollowUpFlagStatus(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.FollowUpFlagStatus,
) (domainmail.FollowUpFlagStatus, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionSetFollowUpFlagStatus)
	if err != nil {
		return 0, err
	}
	return backend.SetMessageFollowUpFlagStatus(ctx, folder, messageID, status)
}

func (r *AccountProviderRouter) SetMessageInferenceClassification(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	requested domainmail.InferenceClassification,
) (domainmail.InferenceClassification, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionSetInferenceClassification)
	if err != nil {
		return 0, err
	}
	return backend.SetMessageInferenceClassification(ctx, folder, messageID, requested)
}

func (r *AccountProviderRouter) SetSenderInferenceClassificationOverride(
	ctx context.Context,
	accountID domainshared.AccountID,
	override domainmail.SenderClassificationOverride,
) (domainmail.InferenceClassification, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSetInferenceClassification)
	if err != nil {
		return 0, err
	}
	return backend.SetSenderInferenceClassificationOverride(ctx, accountID, override)
}

func (r *AccountProviderRouter) ListMasterCategories(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domainmail.MasterCategory, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSetCategories)
	if err != nil {
		return nil, err
	}
	return backend.ListMasterCategories(ctx, accountID)
}

func (r *AccountProviderRouter) ListContacts(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domainmail.Contact, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionReadContacts)
	if err != nil {
		return nil, err
	}
	return backend.ListContacts(ctx, accountID)
}

func (r *AccountProviderRouter) SetMessageCategories(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	categories []domainmail.CategoryName,
) ([]domainmail.CategoryName, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionSetCategories)
	if err != nil {
		return nil, err
	}
	return backend.SetMessageCategories(ctx, folder, messageID, categories)
}

func (r *AccountProviderRouter) MoveMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (domainshared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireAnyMailAction(
		ctx,
		source.AccountID(),
		domainaccount.MailActionMove,
		domainaccount.MailActionDelete,
	)
	if err != nil {
		return domainshared.MessageID{}, err
	}
	return backend.MoveMessage(ctx, source, messageID, destination)
}

func (r *AccountProviderRouter) PermanentDeleteMessage(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) error {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionPermanentDelete)
	if err != nil {
		return err
	}
	return backend.PermanentDeleteMessage(ctx, folder, messageID)
}

func (r *AccountProviderRouter) EmptyFolder(
	ctx context.Context,
	folder domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionEmptyDeletedItems)
	if err != nil {
		return appmail.EmptyFolderReport{}, err
	}
	return backend.EmptyFolder(ctx, folder)
}

func (r *AccountProviderRouter) EmptyFolderToDeletedItems(
	ctx context.Context,
	folder domainmail.FolderReference,
	deletedItems domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	if folder.AccountID() != deletedItems.AccountID() {
		return appmail.EmptyFolderReport{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, folder.AccountID(), domainaccount.MailActionEmptyFolder)
	if err != nil {
		return appmail.EmptyFolderReport{}, err
	}
	return backend.EmptyFolderToDeletedItems(ctx, folder, deletedItems)
}

func (r *AccountProviderRouter) CopyMessage(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	destination domainmail.FolderReference,
) (domainshared.MessageID, error) {
	if source.AccountID() != destination.AccountID() {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, source.AccountID(), domainaccount.MailActionCopy)
	if err != nil {
		return domainshared.MessageID{}, err
	}
	return backend.CopyMessage(ctx, source, messageID, destination)
}

func (r *AccountProviderRouter) SetJunkStatus(
	ctx context.Context,
	source domainmail.FolderReference,
	messageID domainshared.MessageID,
	status domainmail.JunkStatus,
	destinationFolderID domainshared.FolderID,
) (domainshared.MessageID, error) {
	backend, err := r.requireMailAction(ctx, source.AccountID(), domainaccount.MailActionSetJunkStatus)
	if err != nil {
		return domainshared.MessageID{}, err
	}
	return backend.SetJunkStatus(ctx, source, messageID, status, destinationFolderID)
}

func (r *AccountProviderRouter) WellKnownFolder(
	ctx context.Context,
	accountID domainshared.AccountID,
	kind domainmail.FolderKind,
) (domainmail.FolderReference, bool, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return domainmail.FolderReference{}, false, err
	}
	return backend.WellKnownFolder(ctx, accountID, kind)
}

func (r *AccountProviderRouter) FolderKinds(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domainmail.FolderKindResolution, error) {
	backend, err := r.requireMailRead(accountID)
	if err != nil {
		return domainmail.FolderKindResolution{}, err
	}
	return backend.FolderKinds(ctx, accountID)
}

func (r *AccountProviderRouter) VerifiedSenders(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domainmail.Recipient, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSendFromAlias)
	if err != nil {
		return nil, err
	}
	return backend.VerifiedSenders(ctx, accountID)
}

func (r *AccountProviderRouter) SendMail(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.Draft,
) error {
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionSend, draft.From())
	if err != nil {
		return err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, draft.Attachments()); err != nil {
		return err
	}
	if err := r.requireOutgoingBody(ctx, accountID, draft.OutgoingBody()); err != nil {
		return err
	}
	return backend.SendMail(ctx, accountID, draft)
}

func (r *AccountProviderRouter) ReplyToMessage(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.ReplyDraft,
) error {
	if draft.Source().AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionReply, draft.From())
	if err != nil {
		return err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, draft.Attachments()); err != nil {
		return err
	}
	if err := r.requireOutgoingBody(ctx, accountID, draft.OutgoingBody()); err != nil {
		return err
	}
	return backend.ReplyToMessage(ctx, accountID, draft)
}

func (r *AccountProviderRouter) ReadForwardSourceText(
	ctx context.Context,
	accountID domainshared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ForwardSourceText, error) {
	if source.AccountID() != accountID {
		return domainmail.ForwardSourceText{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionForward)
	if err != nil {
		return domainmail.ForwardSourceText{}, err
	}
	return backend.ReadForwardSourceText(ctx, accountID, source)
}

func (r *AccountProviderRouter) ReadReplyContext(
	ctx context.Context,
	accountID domainshared.AccountID,
	source domainmail.ReplySource,
) (domainmail.ReplyContext, error) {
	if source.AccountID() != accountID {
		return domainmail.ReplyContext{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireAnyMailAction(
		ctx,
		accountID,
		domainaccount.MailActionReplyAll,
		domainaccount.MailActionForward,
	)
	if err != nil {
		return domainmail.ReplyContext{}, err
	}
	return backend.ReadReplyContext(ctx, accountID, source)
}

func (r *AccountProviderRouter) SetReplyAllDraftRecipients(
	ctx context.Context,
	accountID domainshared.AccountID,
	draftID domainshared.MessageID,
	recipients domainmail.ReplyAllRecipients,
) error {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionReplyAll)
	if err != nil {
		return err
	}
	return backend.SetReplyAllDraftRecipients(ctx, accountID, draftID, recipients)
}

func (r *AccountProviderRouter) CreateReplyAllDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.ReplyAllDraft,
) (domainshared.MessageID, error) {
	if draft.Source().AccountID() != accountID {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionReplyAll, draft.From())
	if err != nil {
		return domainshared.MessageID{}, err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, draft.Attachments()); err != nil {
		return domainshared.MessageID{}, err
	}
	if err := r.requireOutgoingBody(ctx, accountID, draft.OutgoingBody()); err != nil {
		return domainshared.MessageID{}, err
	}
	return backend.CreateReplyAllDraft(ctx, accountID, draft)
}

func (r *AccountProviderRouter) CreateForwardDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	submission domainmail.ForwardSubmission,
) (domainshared.MessageID, error) {
	if submission.Source().AccountID() != accountID {
		return domainshared.MessageID{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionForward, submission.From())
	if err != nil {
		return domainshared.MessageID{}, err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, submission.Attachments()); err != nil {
		return domainshared.MessageID{}, err
	}
	if err := r.requireOutgoingBody(ctx, accountID, submission.OutgoingBody()); err != nil {
		return domainshared.MessageID{}, err
	}
	return backend.CreateForwardDraft(ctx, accountID, submission)
}

func (r *AccountProviderRouter) AttachFilesToDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draftID domainshared.MessageID,
	attachments []domainmail.OutgoingAttachment,
) error {
	backend, err := r.requireAnyMailAction(
		ctx,
		accountID,
		domainaccount.MailActionReplyAll,
		domainaccount.MailActionForward,
	)
	if err != nil {
		return err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, attachments); err != nil {
		return err
	}
	return backend.AttachFilesToDraft(ctx, accountID, draftID, attachments)
}

func (r *AccountProviderRouter) SendDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draftID domainshared.MessageID,
) error {
	backend, err := r.requireAnyMailAction(
		ctx,
		accountID,
		domainaccount.MailActionReplyAll,
		domainaccount.MailActionForward,
	)
	if err != nil {
		return err
	}
	return backend.SendDraft(ctx, accountID, draftID)
}

func (r *AccountProviderRouter) LoadServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	messageID domainshared.MessageID,
) (domainmail.VersionedServerDraft, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSaveDraft)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return backend.LoadServerDraft(ctx, accountID, messageID)
}

func (r *AccountProviderRouter) CreateServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.DraftOperationID,
	content domainmail.DraftContent,
	additions []domainmail.OutgoingAttachment,
) (domainmail.VersionedServerDraft, error) {
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionSaveDraft, content.From())
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	if err := r.requireOutgoingFiles(ctx, accountID, additions); err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	if err := r.requireOutgoingBody(ctx, accountID, content.Body()); err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return backend.CreateServerDraft(ctx, accountID, operationID, content, additions)
}

func (r *AccountProviderRouter) RecoverServerDraftCreation(
	ctx context.Context,
	accountID domainshared.AccountID,
	operationID domainmail.DraftOperationID,
) (domainmail.VersionedServerDraft, error) {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSaveDraft)
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return backend.RecoverServerDraftCreation(ctx, accountID, operationID)
}

func (r *AccountProviderRouter) UpdateServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	update domainmail.DraftUpdate,
) (domainmail.VersionedServerDraft, error) {
	if update.Source().AccountID() != accountID {
		return domainmail.VersionedServerDraft{}, appshared.ErrAccountMismatch
	}
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionSaveDraft, update.Updated().From())
	if err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	if update.ChangesFiles() {
		if _, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSendAttachments); err != nil {
			return domainmail.VersionedServerDraft{}, err
		}
	}
	if err := r.requireOutgoingBody(ctx, accountID, update.Updated().Body()); err != nil {
		return domainmail.VersionedServerDraft{}, err
	}
	return backend.UpdateServerDraft(ctx, accountID, update)
}

func (r *AccountProviderRouter) DiscardServerDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	messageID domainshared.MessageID,
	version domainmail.DraftVersion,
) error {
	backend, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSaveDraft)
	if err != nil {
		return err
	}
	return backend.DiscardServerDraft(ctx, accountID, messageID, version)
}

func (r *AccountProviderRouter) SendSavedDraft(
	ctx context.Context,
	accountID domainshared.AccountID,
	draft domainmail.VersionedServerDraft,
) error {
	if draft.AccountID() != accountID {
		return appshared.ErrAccountMismatch
	}
	if _, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSaveDraft); err != nil {
		return err
	}
	backend, err := r.requireSendActions(ctx, accountID, domainaccount.MailActionSend, draft.Content().From())
	if err != nil {
		return err
	}
	return backend.SendSavedDraft(ctx, accountID, draft)
}

func (r *AccountProviderRouter) CalendarCapabilities(ctx context.Context) (domainaccount.CalendarCapabilities, error) {
	backend, _, err := r.requireActiveBackend()
	if err != nil {
		return domainaccount.CalendarCapabilities{}, err
	}
	return backend.CalendarCapabilities(ctx)
}

func (r *AccountProviderRouter) CalendarSyncStrategy(ctx context.Context) (appcalendar.SyncStrategy, error) {
	backend, _, err := r.requireActiveBackend()
	if err != nil {
		return 0, err
	}
	return backend.CalendarSyncStrategy(ctx)
}

// CalendarOnlineMeetingSupport checks the capability first, so an account that
// cannot write online meetings never reaches its provider's settings.
func (r *AccountProviderRouter) CalendarOnlineMeetingSupport(
	ctx context.Context,
	accountID domainshared.AccountID,
) (domaincalendar.OnlineMeetingSupport, error) {
	backend, err := r.requireCalendarActions(ctx, accountID, domainaccount.CalendarActionWriteOnlineMeetings)
	if err != nil {
		return domaincalendar.OnlineMeetingSupport{}, err
	}
	return backend.CalendarOnlineMeetingSupport(ctx, accountID)
}

func (r *AccountProviderRouter) ListCalendars(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domaincalendar.Calendar, error) {
	backend, err := r.requireCalendarActions(ctx, accountID, domainaccount.CalendarActionViewEvents)
	if err != nil {
		return nil, err
	}
	return backend.ListCalendars(ctx, accountID)
}

func (r *AccountProviderRouter) CalendarDeltaPage(
	ctx context.Context,
	view domaincalendar.ViewReference,
	continuation domainshared.Option[domaincalendar.DeltaLink],
) (appcalendar.DeltaResponse, error) {
	backend, err := r.requireCalendarActions(ctx, view.AccountID(), domainaccount.CalendarActionViewEvents)
	if err != nil {
		return appcalendar.DeltaResponse{}, err
	}
	return backend.CalendarDeltaPage(ctx, view, continuation)
}

func (r *AccountProviderRouter) CalendarViewSnapshot(
	ctx context.Context,
	view domaincalendar.ViewReference,
) (appcalendar.SnapshotResponse, error) {
	backend, err := r.requireCalendarActions(ctx, view.AccountID(), domainaccount.CalendarActionViewEvents)
	if err != nil {
		return appcalendar.SnapshotResponse{}, err
	}
	return backend.CalendarViewSnapshot(ctx, view)
}

// CreateEvent refuses a recurring creation, which must use CreateRecurringEvent.
func (r *AccountProviderRouter) CreateEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	if !creation.View().IsPrimaryCalendar() {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	if creation.Draft().IsRecurring() {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, creation.View().AccountID(), appcalendar.RequiredCreateActions(creation)...)
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	return backend.CreateEvent(ctx, creation)
}

// RecoverEventCreation refuses a recurring creation, which must use
// RecoverRecurringEventCreation.
func (r *AccountProviderRouter) RecoverEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.Occurrence, error) {
	if !creation.View().IsPrimaryCalendar() {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	if creation.Draft().IsRecurring() {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, creation.View().AccountID(), appcalendar.RequiredCreateActions(creation)...)
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	return backend.RecoverEventCreation(ctx, creation)
}

func (r *AccountProviderRouter) LoadVersionedEvent(
	ctx context.Context,
	event domaincalendar.Occurrence,
) (domaincalendar.VersionedEvent, error) {
	if !event.Reference().IsPrimaryCalendar() {
		return domaincalendar.VersionedEvent{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, event.Reference().AccountID(), appcalendar.RequiredLoadActions(event)...)
	if err != nil {
		return domaincalendar.VersionedEvent{}, err
	}
	return backend.LoadVersionedEvent(ctx, event)
}

func (r *AccountProviderRouter) UpdateEvent(
	ctx context.Context,
	update domaincalendar.EventUpdate,
) (domaincalendar.Occurrence, error) {
	if !update.Source().Occurrence().Reference().IsPrimaryCalendar() {
		return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
	}
	accountID := update.Source().Occurrence().Reference().AccountID()
	backend, err := r.requireCalendarActions(ctx, accountID, appcalendar.RequiredUpdateActions(update)...)
	if err != nil {
		return domaincalendar.Occurrence{}, err
	}
	return backend.UpdateEvent(ctx, update)
}

func (r *AccountProviderRouter) DeleteEvent(
	ctx context.Context,
	event domaincalendar.VersionedEvent,
) error {
	if !event.Occurrence().Reference().IsPrimaryCalendar() {
		return appshared.ErrUnsupportedOperation
	}
	accountID := event.Occurrence().Reference().AccountID()
	backend, err := r.requireCalendarActions(ctx, accountID, appcalendar.RequiredDeleteActions(event.Occurrence())...)
	if err != nil {
		return err
	}
	return backend.DeleteEvent(ctx, event)
}

func (r *AccountProviderRouter) CreateRecurringEvent(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	if !creation.View().IsPrimaryCalendar() || !creation.Draft().IsRecurring() {
		return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, creation.View().AccountID(), appcalendar.RequiredCreateActions(creation)...)
	if err != nil {
		return domaincalendar.SeriesMaster{}, err
	}
	return backend.CreateRecurringEvent(ctx, creation)
}

func (r *AccountProviderRouter) RecoverRecurringEventCreation(
	ctx context.Context,
	creation domaincalendar.EventCreation,
) (domaincalendar.SeriesMaster, error) {
	if !creation.View().IsPrimaryCalendar() || !creation.Draft().IsRecurring() {
		return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, creation.View().AccountID(), appcalendar.RequiredCreateActions(creation)...)
	if err != nil {
		return domaincalendar.SeriesMaster{}, err
	}
	return backend.RecoverRecurringEventCreation(ctx, creation)
}

func (r *AccountProviderRouter) LoadVersionedSeriesMaster(
	ctx context.Context,
	view domaincalendar.ViewReference,
	masterID domainshared.EventID,
) (domaincalendar.VersionedSeriesMaster, error) {
	if !view.IsPrimaryCalendar() {
		return domaincalendar.VersionedSeriesMaster{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, view.AccountID(),
		domainaccount.CalendarActionViewEvents, domainaccount.CalendarActionWriteRecurringEvents)
	if err != nil {
		return domaincalendar.VersionedSeriesMaster{}, err
	}
	return backend.LoadVersionedSeriesMaster(ctx, view, masterID)
}

func (r *AccountProviderRouter) UpdateSeriesMaster(
	ctx context.Context,
	update domaincalendar.SeriesMasterUpdate,
) (domaincalendar.SeriesMaster, error) {
	if !update.Source().Master().Reference().IsPrimaryCalendar() {
		return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
	}
	accountID := update.Source().Master().Reference().AccountID()
	backend, err := r.requireCalendarActions(ctx, accountID, appcalendar.RequiredSeriesMasterUpdateActions(update)...)
	if err != nil {
		return domaincalendar.SeriesMaster{}, err
	}
	return backend.UpdateSeriesMaster(ctx, update)
}

func (r *AccountProviderRouter) DeleteSeriesMaster(
	ctx context.Context,
	master domaincalendar.VersionedSeriesMaster,
) error {
	if !master.Master().Reference().IsPrimaryCalendar() {
		return appshared.ErrUnsupportedOperation
	}
	accountID := master.Master().Reference().AccountID()
	backend, err := r.requireCalendarActions(ctx, accountID, appcalendar.RequiredDeleteSeriesMasterActions(master.Master())...)
	if err != nil {
		return err
	}
	return backend.DeleteSeriesMaster(ctx, master)
}

func (r *AccountProviderRouter) LoadVersionedInvitation(
	ctx context.Context,
	view domaincalendar.ViewReference,
	eventID domainshared.EventID,
	seriesMaster bool,
) (domaincalendar.VersionedInvitation, error) {
	if !view.IsPrimaryCalendar() {
		return domaincalendar.VersionedInvitation{}, appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(ctx, view.AccountID(), domainaccount.CalendarActionWriteMeetingInvites)
	if err != nil {
		return domaincalendar.VersionedInvitation{}, err
	}
	return backend.LoadVersionedInvitation(ctx, view, eventID, seriesMaster)
}

func (r *AccountProviderRouter) RespondToInvitation(
	ctx context.Context,
	request domaincalendar.MeetingResponseRequest,
) error {
	if !request.Invitation().View().IsPrimaryCalendar() {
		return appshared.ErrUnsupportedOperation
	}
	backend, err := r.requireCalendarActions(
		ctx, request.Invitation().View().AccountID(), domainaccount.CalendarActionWriteMeetingInvites)
	if err != nil {
		return err
	}
	return backend.RespondToInvitation(ctx, request)
}

func (r *AccountProviderRouter) requireActiveBackend() (Provider, activeBinding, error) {
	binding, ok := r.activeBinding()
	if !ok {
		return nil, activeBinding{}, appshared.ErrSignInRequired
	}
	backend := r.backendForKind(binding.kind)
	if backend == nil {
		return nil, activeBinding{}, appshared.ErrSignInRequired
	}
	return backend, binding, nil
}

func (r *AccountProviderRouter) requireMailRead(accountID domainshared.AccountID) (Provider, error) {
	backend, binding, err := r.requireActiveBackend()
	if err != nil {
		return nil, err
	}
	if binding.accountID != accountID {
		return nil, appshared.ErrAccountMismatch
	}
	return backend, nil
}

func (r *AccountProviderRouter) requireMailAction(
	ctx context.Context,
	accountID domainshared.AccountID,
	action domainaccount.MailAction,
) (Provider, error) {
	return r.requireAnyMailAction(ctx, accountID, action)
}

// requireSendActions requires the send-like action and, when the request names
// a From address, MailActionSendFromAlias too, so no backend sees an alias send
// its account cannot make.
func (r *AccountProviderRouter) requireSendActions(
	ctx context.Context,
	accountID domainshared.AccountID,
	action domainaccount.MailAction,
	from domainshared.Option[domainmail.Recipient],
) (Provider, error) {
	backend, err := r.requireMailAction(ctx, accountID, action)
	if err != nil || !from.IsSome() {
		return backend, err
	}
	return r.requireMailAction(ctx, accountID, domainaccount.MailActionSendFromAlias)
}

// requireOutgoingFiles refuses files an account cannot attach or the limits
// refuse, before any request is dispatched.
func (r *AccountProviderRouter) requireOutgoingFiles(
	ctx context.Context,
	accountID domainshared.AccountID,
	files []domainmail.OutgoingAttachment,
) error {
	if len(files) == 0 {
		return nil
	}
	if _, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSendAttachments); err != nil {
		return err
	}
	return domainmail.ValidateOutgoingAttachments(files)
}

func (r *AccountProviderRouter) requireOutgoingBody(
	ctx context.Context,
	accountID domainshared.AccountID,
	body domainmail.OutgoingBody,
) error {
	if !body.IsHTML() {
		return nil
	}
	_, err := r.requireMailAction(ctx, accountID, domainaccount.MailActionSendHTML)
	return err
}

func (r *AccountProviderRouter) requireAnyMailAction(
	ctx context.Context,
	accountID domainshared.AccountID,
	actions ...domainaccount.MailAction,
) (Provider, error) {
	backend, binding, err := r.requireActiveBackend()
	if err != nil {
		return nil, err
	}
	if binding.accountID != accountID {
		return nil, appshared.ErrAccountMismatch
	}
	if !supportsAnyMailAction(binding.capabilities.Mail(), actions) {
		return nil, appshared.ErrUnsupportedOperation
	}
	backendCaps, err := backend.MailCapabilities(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !supportsAnyMailAction(backendCaps, actions) {
		return nil, appshared.ErrUnsupportedOperation
	}
	return backend, nil
}

func (r *AccountProviderRouter) requireCalendarActions(
	ctx context.Context,
	accountID domainshared.AccountID,
	actions ...domainaccount.CalendarAction,
) (Provider, error) {
	backend, binding, err := r.requireActiveBackend()
	if err != nil {
		return nil, err
	}
	if binding.accountID != accountID {
		return nil, appshared.ErrAccountMismatch
	}
	for _, action := range actions {
		if !binding.capabilities.Calendar().Supports(action) {
			return nil, appshared.ErrUnsupportedOperation
		}
	}
	backendCaps, err := backend.CalendarCapabilities(ctx)
	if err != nil {
		return nil, err
	}
	for _, action := range actions {
		if !backendCaps.Supports(action) {
			return nil, appshared.ErrUnsupportedOperation
		}
	}
	return backend, nil
}

func supportsAnyMailAction(caps domainaccount.MailCapabilities, actions []domainaccount.MailAction) bool {
	for _, action := range actions {
		if caps.Supports(action) {
			return true
		}
	}
	return false
}

func (r *AccountProviderRouter) backendForKind(kind appaccount.ProviderKind) Provider {
	switch kind {
	case appaccount.ProviderMicrosoftGraph:
		return r.graph
	case appaccount.ProviderExchangeEws:
		return r.ews
	default:
		return nil
	}
}

func (r *AccountProviderRouter) activeBinding() (activeBinding, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.active.Get()
}

func (r *AccountProviderRouter) isActive() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.active.IsSome()
}

func (r *AccountProviderRouter) setActive(kind appaccount.ProviderKind, profile domainaccount.Profile) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = domainshared.Some(activeBinding{
		kind:         kind,
		accountID:    profile.ID(),
		capabilities: profile.Capabilities(),
	})
}

func (r *AccountProviderRouter) clearActive() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = domainshared.None[activeBinding]()
}
