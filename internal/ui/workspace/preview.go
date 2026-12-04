package workspace

import (
	"context"
	"sync"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uisettings "einfach-mail/internal/ui/settings"
)

// PreviewScenario selects an offline synthetic workspace configuration.
type PreviewScenario int

// Supported offline preview scenarios.
const (
	PreviewStandard PreviewScenario = iota
	PreviewFullAccess
	PreviewDisconnected
	PreviewExchangeForm
	PreviewMailSyncRecovery
)

// PreviewOptions configures NewPreviewWorkspace.
type PreviewOptions struct {
	Scenario            PreviewScenario
	InitialDestination  Destination
	InitialSettings     uisettings.AppearanceSettings
	SettingsStore       uisettings.SettingsStore
	MailViewFactory     MailViewFactory
	CalendarViewFactory CalendarViewFactory
	OnVibrancyChange    func(enabled bool)
	PostUI              func(func())
}

// NewPreviewWorkspace constructs a self-contained offline Workspace backed by
// synthetic in-memory domain/application fixtures for smoke tests and visual
// previews without touching network, OS keychain, or persistence packages.
func NewPreviewWorkspace(opts PreviewOptions) *Workspace {
	account := previewAccount(opts.Scenario)
	restores := opts.Scenario != PreviewDisconnected && opts.Scenario != PreviewExchangeForm
	provider := &previewProvider{
		account:  account,
		restores: restores,
		failSync: opts.Scenario == PreviewMailSyncRecovery,
	}
	store := opts.SettingsStore
	if store == nil {
		store = uisettings.NewMemoryStore(opts.InitialSettings)
	}
	sessionFactory := appaccount.NewAccountSessionFactory(provider, &previewCacheFactory{accountID: account.Profile.ID()})
	workflow := appaccount.NewAccountWorkflow(provider)
	if restores {
		_, _, _ = workflow.RestoreAccount(context.Background())
	}
	w := NewWorkspace(Options{
		Workflow:            workflow,
		SessionFactory:      sessionFactory,
		SettingsStore:       store,
		MailViewFactory:     opts.MailViewFactory,
		CalendarViewFactory: opts.CalendarViewFactory,
		OnVibrancyChange:    opts.OnVibrancyChange,
		PostUI:              opts.PostUI,
		SkipInitialRestore:  true,
	})
	if restores {
		w.accountView.SetConnectedAccountForPreview(account)
		switch opts.InitialDestination {
		case DestinationMail, DestinationCalendar:
			if session, err := sessionFactory.OpenSession(context.Background(), account.Profile.ID()); err == nil {
				w.session = session
			}
			w.NavigateTo(opts.InitialDestination)
		case DestinationSettings:
			w.NavigateTo(DestinationSettings)
		}
	} else {
		if opts.Scenario == PreviewExchangeForm {
			w.accountView.OpenExchangeFormForPreview()
		}
		if opts.InitialDestination == DestinationSettings {
			w.NavigateTo(DestinationSettings)
		}
	}
	return w
}

func previewAccount(scenario PreviewScenario) appaccount.ConnectedAccount {
	id, err := domainshared.NewAccountID("preview-account")
	if err != nil {
		panic(err)
	}
	caps := domainaccount.NewCapabilities(
		domainaccount.MailCapabilities{},
		domainaccount.ViewOnlyCalendarCapabilities(),
	)
	if scenario == PreviewFullAccess {
		caps = domainaccount.FullAccessCapabilities()
	}
	profile, err := domainaccount.NewProfile(id, domainaccount.Identity{
		DisplayName:       "Einfach Mail Preview",
		MailboxAddress:    "preview@example.test",
		UserPrincipalName: "preview@example.test",
	}, caps)
	if err != nil {
		panic(err)
	}
	return appaccount.ConnectedAccount{
		Profile:      profile,
		ProviderKind: appaccount.ProviderMicrosoftGraph,
	}
}

type previewProvider struct {
	mu       sync.Mutex
	account  appaccount.ConnectedAccount
	restores bool
	failSync bool
}

func (p *previewProvider) RestoreAccount(context.Context) (appaccount.ConnectedAccount, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.restores {
		return appaccount.ConnectedAccount{}, false, nil
	}
	return p.account, true, nil
}

func (p *previewProvider) SavedCredentialAccountID(context.Context) (domainshared.AccountID, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.restores {
		return domainshared.AccountID{}, false, nil
	}
	return p.account.Profile.ID(), true, nil
}

func (p *previewProvider) ConnectAccount(
	_ context.Context,
	req appaccount.ConnectionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	if err := cancellation.BeginCredentialCommit(); err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restores = true
	acc := p.account
	acc.ProviderKind = req.Kind()
	p.account = acc
	return acc, nil
}

func (p *previewProvider) DiscoverExchangeEwsEndpoint(
	context.Context,
	appaccount.ExchangeEwsDiscoveryRequest,
) (appaccount.ExchangeEwsDiscoveryResult, error) {
	return appaccount.ExchangeEwsDiscoveryResult{
		Kind:     appaccount.DiscoveryEndpoint,
		Endpoint: "https://preview.example.test/EWS/Exchange.asmx",
	}, nil
}

func (p *previewProvider) ReauthorizeAccount(
	_ context.Context,
	expected domainshared.AccountID,
	_ appaccount.PermissionRequest,
	cancellation *appaccount.OperationCancellation,
) (appaccount.ConnectedAccount, error) {
	if expected != p.account.Profile.ID() {
		return appaccount.ConnectedAccount{}, appshared.ErrAccountMismatch
	}
	if err := cancellation.BeginCredentialCommit(); err != nil {
		return appaccount.ConnectedAccount{}, err
	}
	return p.account, nil
}

func (p *previewProvider) SignOut(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.restores = false
	return nil
}

func (p *previewProvider) MailCapabilities(context.Context, domainshared.AccountID) (domainaccount.MailCapabilities, error) {
	return p.account.Profile.Capabilities().Mail(), nil
}

func (p *previewProvider) ListFolders(context.Context, domainshared.AccountID) ([]domainmail.Folder, error) {
	return nil, nil
}

func (p *previewProvider) FreshFolderHierarchy(context.Context, domainshared.AccountID) (appmail.FolderHierarchySnapshot, error) {
	return appmail.FolderHierarchySnapshot{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CreateFolder(context.Context, domainshared.AccountID, appmail.FolderCreateRequest) (domainmail.FolderReference, error) {
	return domainmail.FolderReference{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) RenameFolder(context.Context, domainshared.AccountID, appmail.FolderRenameRequest, domainmail.FolderReference) (domainmail.FolderReference, error) {
	return domainmail.FolderReference{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) MoveFolder(context.Context, domainshared.AccountID, appmail.FolderMoveRequest) (domainmail.FolderReference, error) {
	return domainmail.FolderReference{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) MessageDeltaPage(_ context.Context, folder domainmail.FolderReference, _ domainshared.Option[domainmail.DeltaLink]) (appmail.DeltaResponse, error) {
	p.mu.Lock()
	fail := p.failSync
	p.failSync = false
	p.mu.Unlock()
	if fail {
		return appmail.DeltaResponse{}, appshared.ErrServiceUnavailable
	}
	link := domainmail.NewDeltaLink("https://preview.example.test/delta/" + folder.FolderID().Value())
	return appmail.NewDeltaPageResponse(domainmail.NewDeltaPage(nil, domainmail.CompletedDeltaRound(link)), 0), nil
}

func (p *previewProvider) FetchMessageBody(context.Context, domainmail.FolderReference, domainshared.MessageID) (domainmail.MessageBody, error) {
	return domainmail.NewMessageBody(domainmail.BodyTypeText, "Synthetic preview body"), nil
}

func (p *previewProvider) SetMessageReadState(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.ReadState) (domainmail.ReadState, error) {
	return 0, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) MarkFolderRead(context.Context, domainmail.FolderReference) (appmail.MarkFolderReadReport, error) {
	return appmail.MarkFolderReadReport{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SetMessageFollowUpFlagStatus(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.FollowUpFlagStatus) (domainmail.FollowUpFlagStatus, error) {
	return 0, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) MoveMessage(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.FolderReference) (domainshared.MessageID, error) {
	return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CopyMessage(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.FolderReference) (domainshared.MessageID, error) {
	return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SetJunkStatus(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.JunkStatus, domainshared.FolderID) (domainshared.MessageID, error) {
	return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) WellKnownFolder(context.Context, domainshared.AccountID, domainmail.FolderKind) (domainmail.FolderReference, bool, error) {
	return domainmail.FolderReference{}, false, nil
}

func (p *previewProvider) FolderKinds(context.Context, domainshared.AccountID) (domainmail.FolderKindResolution, error) {
	return domainmail.FolderKindResolution{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SendMail(context.Context, domainshared.AccountID, domainmail.Draft) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) ReplyToMessage(context.Context, domainshared.AccountID, domainmail.ReplyDraft) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) ForwardMessage(context.Context, domainshared.AccountID, domainmail.ForwardDraft) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) ReadForwardSourceText(context.Context, domainshared.AccountID, domainmail.ReplySource) (domainmail.ForwardSourceText, error) {
	return domainmail.ForwardSourceText{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CreateReplyAllDraft(context.Context, domainshared.AccountID, domainmail.ReplyAllDraft) (domainshared.MessageID, error) {
	return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CreateForwardDraft(context.Context, domainshared.AccountID, domainmail.ForwardSubmission) (domainshared.MessageID, error) {
	return domainshared.MessageID{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SendDraft(context.Context, domainshared.AccountID, domainshared.MessageID) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CalendarCapabilities(context.Context) (domainaccount.CalendarCapabilities, error) {
	return p.account.Profile.Capabilities().Calendar(), nil
}

func (p *previewProvider) CalendarSyncStrategy(context.Context) (appcalendar.SyncStrategy, error) {
	return appcalendar.SyncByDelta, nil
}

func (p *previewProvider) CalendarDeltaPage(context.Context, domaincalendar.ViewReference, domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
	link := domaincalendar.NewDeltaLink("https://preview.example.test/calendar/delta")
	return appcalendar.NewDeltaPageResponse(domaincalendar.NewDeltaPage(nil, domaincalendar.CompletedDeltaRound(link)), 0), nil
}

func (p *previewProvider) CalendarViewSnapshot(context.Context, domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
	return appcalendar.SnapshotResponse{}, nil
}

func (p *previewProvider) CreateEvent(context.Context, domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
	return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) RecoverEventCreation(context.Context, domaincalendar.EventCreation) (domaincalendar.Occurrence, error) {
	return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) LoadVersionedEvent(context.Context, domaincalendar.Occurrence) (domaincalendar.VersionedEvent, error) {
	return domaincalendar.VersionedEvent{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) UpdateEvent(context.Context, domaincalendar.EventUpdate) (domaincalendar.Occurrence, error) {
	return domaincalendar.Occurrence{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) DeleteEvent(context.Context, domaincalendar.VersionedEvent) error {
	return appshared.ErrUnsupportedOperation
}

type previewCacheFactory struct {
	accountID domainshared.AccountID
}

func (f *previewCacheFactory) OpenForAccount(_ context.Context, accountID domainshared.AccountID) (appaccount.SessionCache, error) {
	if accountID != f.accountID {
		return nil, appshared.ErrCacheAccountMismatch
	}
	return &previewSessionCache{accountID: accountID}, nil
}

func (f *previewCacheFactory) RemoveForAccount(_ context.Context, accountID domainshared.AccountID) error {
	if accountID != f.accountID {
		return appshared.ErrCacheAccountMismatch
	}
	return nil
}

type previewSessionCache struct {
	accountID domainshared.AccountID
}

func (c *previewSessionCache) RemoveAccount(context.Context, domainshared.AccountID) error {
	return nil
}

func (c *previewSessionCache) ReplaceFolders(context.Context, domainshared.AccountID, []domainmail.Folder) error {
	return nil
}

func (c *previewSessionCache) HasUnresolvedFolderKinds(context.Context, domainshared.AccountID) (bool, error) {
	return false, nil
}

func (c *previewSessionCache) StoreFolderKinds(context.Context, domainshared.AccountID, domainmail.FolderKindResolution) error {
	return nil
}

func (c *previewSessionCache) EnsureAccountSyncScope(context.Context, domainshared.AccountID, time.Time) error {
	return nil
}

func (c *previewSessionCache) EnsureFolderSyncState(context.Context, domainmail.FolderReference, time.Time) (appmail.SyncState, error) {
	return appmail.SyncState{}, nil
}

func (c *previewSessionCache) LoadFolderSyncState(context.Context, domainmail.FolderReference) (appmail.SyncState, bool, error) {
	return appmail.SyncState{}, false, nil
}

func (c *previewSessionCache) CommitMessageDeltaPage(context.Context, domainmail.FolderReference, appmail.SyncState, domainmail.DeltaPage, time.Time) (appmail.SyncState, error) {
	return appmail.SyncState{}, nil
}

func (c *previewSessionCache) BeginMessageFullResync(context.Context, domainmail.FolderReference, appmail.SyncState, domainmail.DeltaLink) (appmail.SyncState, error) {
	return appmail.SyncState{}, nil
}

func (c *previewSessionCache) ListFolders(context.Context, domainshared.AccountID) ([]domainmail.Folder, error) {
	return nil, nil
}

func (c *previewSessionCache) ListMessages(context.Context, domainmail.FolderReference) ([]domainmail.Message, error) {
	return nil, nil
}

func (c *previewSessionCache) ReadMessage(context.Context, domainmail.FolderReference, domainshared.MessageID) (appmail.CachedMessage, bool, error) {
	return appmail.CachedMessage{}, false, nil
}

func (c *previewSessionCache) MessageReadState(context.Context, domainmail.FolderReference, domainshared.MessageID) (domainmail.ReadState, bool, error) {
	return 0, false, nil
}

func (c *previewSessionCache) SetMessageReadState(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.ReadState) error {
	return nil
}

func (c *previewSessionCache) SetMessageFollowUpFlagStatus(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.FollowUpFlagStatus) error {
	return nil
}

func (c *previewSessionCache) FolderWriteSyncRequired(context.Context, domainmail.FolderReference) (bool, error) {
	return false, nil
}

func (c *previewSessionCache) RequireFolderWriteSync(context.Context, domainmail.FolderReference) error {
	return nil
}

func (c *previewSessionCache) ClearFolderWriteSyncRequirement(context.Context, domainmail.FolderReference) error {
	return nil
}

func (c *previewSessionCache) MoveCachedMessage(context.Context, domainmail.FolderReference, domainmail.FolderReference, domainshared.MessageID, domainshared.MessageID) error {
	return nil
}

func (c *previewSessionCache) CopyCachedMessage(context.Context, domainmail.FolderReference, domainmail.FolderReference, domainshared.MessageID, domainshared.MessageID) error {
	return nil
}

func (c *previewSessionCache) StoreMessageBody(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.MessageBody) error {
	return nil
}

func (c *previewSessionCache) LoadPendingSend(context.Context, domainshared.AccountID) (domainmail.PendingSend, bool, error) {
	return domainmail.PendingSend{}, false, nil
}

func (c *previewSessionCache) StagePendingSend(context.Context, domainmail.PendingSend) error {
	return nil
}

func (c *previewSessionCache) AdvancePendingSend(context.Context, domainmail.PendingSend, domainmail.PendingSend) error {
	return nil
}

func (c *previewSessionCache) ClearPendingSend(context.Context, domainshared.AccountID, domainmail.SendOperationID) error {
	return nil
}

func (c *previewSessionCache) EnsureView(context.Context, domaincalendar.ViewReference) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) AccountHasActiveReplacement(context.Context, domainshared.AccountID) (bool, error) {
	return false, nil
}

func (c *previewSessionCache) MarkCalendarWriteSyncRequired(context.Context, domaincalendar.ViewReference) error {
	return nil
}

func (c *previewSessionCache) AccountHasCalendarWriteSyncRequired(context.Context, domainshared.AccountID) (bool, error) {
	return false, nil
}

func (c *previewSessionCache) ClearCalendarWriteSyncRequired(context.Context, domainshared.AccountID) error {
	return nil
}

func (c *previewSessionCache) CommitCalendarDeltaPage(context.Context, domaincalendar.ViewReference, domaincalendar.DeltaPage, time.Time) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) ReplaceCalendarSnapshot(context.Context, domaincalendar.ViewReference, []domaincalendar.Occurrence, time.Time) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) BeginCalendarFullResync(context.Context, domaincalendar.ViewReference, domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) ListEvents(context.Context, domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error) {
	return nil, nil
}

func (c *previewSessionCache) StageEventCreation(context.Context, domaincalendar.EventCreation) (appcalendar.CreationStage, error) {
	return 0, nil
}

func (c *previewSessionCache) PendingEventCreation(context.Context, domainshared.AccountID) (domaincalendar.PendingEventCreation, bool, error) {
	return domaincalendar.PendingEventCreation{}, false, nil
}

func (c *previewSessionCache) MarkEventCreationRejected(context.Context, domaincalendar.EventCreation) error {
	return nil
}

func (c *previewSessionCache) DiscardEventCreation(context.Context, domaincalendar.EventCreation) error {
	return nil
}

func (c *previewSessionCache) CommitEventCreation(context.Context, domaincalendar.EventCreation, domaincalendar.Occurrence) error {
	return nil
}

func (c *previewSessionCache) CommitEventUpdate(context.Context, domaincalendar.EventUpdate, domaincalendar.Occurrence) error {
	return nil
}

func (c *previewSessionCache) CommitEventDeletion(context.Context, domaincalendar.VersionedEvent) error {
	return nil
}
