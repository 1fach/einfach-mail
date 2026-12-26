package workspace

import (
	"context"
	"slices"
	"strings"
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
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
)

type PreviewScenario int

const (
	PreviewStandard PreviewScenario = iota
	PreviewFullAccess
	PreviewDisconnected
	PreviewExchangeForm
	PreviewMailSyncRecovery
)

type PreviewOptions struct {
	Scenario            PreviewScenario
	InitialDestination  Destination
	InitialSettings     uisettings.AppearanceSettings
	SettingsStore       uisettings.SettingsStore
	MailViewFactory     MailViewFactory
	CalendarViewFactory CalendarViewFactory
	ContactsViewFactory ContactsViewFactory
	OnVibrancyChange    func(enabled bool)
	PostUI              func(func())
	// PopoutHost opens the Mail pane's pop-out windows. Nil leaves Pop out out.
	PopoutHost     uimail.PopoutWindowHost
	WindowControls WindowControls
	// Now is the instant the synthetic mail is seeded relative to. The zero
	// value means the current time.
	Now time.Time
}

// NewPreviewWorkspace is offline: it uses synthetic data and touches no
// network, OS keychain or persistence package.
func NewPreviewWorkspace(opts PreviewOptions) *Workspace {
	account := previewAccount(opts.Scenario)
	restores := opts.Scenario != PreviewDisconnected && opts.Scenario != PreviewExchangeForm
	now := opts.Now.UTC()
	if opts.Now.IsZero() {
		now = time.Now().UTC()
	}
	folders, messages, bodies := previewSeedMail(account.Profile.ID(), now)
	provider := &previewProvider{
		account:  account,
		restores: restores,
		failSync: opts.Scenario == PreviewMailSyncRecovery,
		seededAt: now,
		folders:  folders,
		bodies:   bodies,
	}
	store := opts.SettingsStore
	if store == nil {
		store = uisettings.NewMemoryStore(opts.InitialSettings)
	}
	cache := newPreviewSessionCache(account.Profile.ID(), now, folders, messages, bodies)
	sessionFactory := appaccount.NewAccountSessionFactory(provider, &previewCacheFactory{
		accountID: account.Profile.ID(),
		cache:     cache,
	})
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
		ContactsViewFactory: opts.ContactsViewFactory,
		OnVibrancyChange:    opts.OnVibrancyChange,
		PostUI:              opts.PostUI,
		SkipInitialRestore:  true,
		WindowControls:      opts.WindowControls,
		PopoutHost:          opts.PopoutHost,
	})
	if restores {
		w.accountView.SetConnectedAccountForPreview(account)
		if slices.Contains(previewDestinations, opts.InitialDestination) {
			if session, err := sessionFactory.OpenSession(context.Background(), account.Profile.ID()); err == nil {
				w.setSession(session)
			}
			w.NavigateTo(opts.InitialDestination)
		}
	} else {
		if opts.Scenario == PreviewExchangeForm {
			w.accountView.OpenExchangeFormForPreview()
		}
	}
	return w
}

// previewDestinations are those a preview opens on a mounted pane, with the
// session already open.
var previewDestinations = []Destination{DestinationMail, DestinationCalendar, DestinationAddressBook}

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
		Aliases:           []string{"billing@example.test", "support@example.test"},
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
	seededAt time.Time
	folders  []domainmail.Folder
	bodies   map[domainshared.MessageID]domainmail.MessageBody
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
	result := make([]domainmail.Folder, len(p.folders))
	copy(result, p.folders)
	return result, nil
}

func (p *previewProvider) FolderDelta(
	context.Context,
	domainshared.AccountID,
	domainshared.Option[domainmail.FolderDeltaCursor],
) (domainmail.FolderDeltaRound, error) {
	return domainmail.FolderDeltaRound{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) FolderUnreadCount(
	context.Context,
	domainmail.FolderReference,
) (domainshared.Option[domainmail.UnreadCount], error) {
	return domainshared.None[domainmail.UnreadCount](), appshared.ErrUnsupportedOperation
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

func (p *previewProvider) SearchMessages(context.Context, domainmail.FolderReference, domainmail.SearchQuery, domainshared.Option[appmail.SearchCursor]) (appmail.SearchPage, error) {
	return appmail.SearchPage{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) FetchMessageContent(_ context.Context, _ domainmail.FolderReference, id domainshared.MessageID) (domainmail.MessageContent, error) {
	body, ok := p.bodies[id]
	if !ok {
		body = domainmail.NewMessageBody(domainmail.BodyTypeText, "Synthetic preview body")
	}
	return domainmail.NewMessageContent(body, previewRecipients(id)), nil
}

func (p *previewProvider) ListMessageAttachments(context.Context, domainmail.FolderReference, domainshared.MessageID) ([]domainmail.Attachment, error) {
	return previewAttachmentList(), nil
}

func (p *previewProvider) DownloadMessageAttachment(_ context.Context, _ domainmail.FolderReference, _ domainshared.MessageID, id domainmail.AttachmentID) ([]byte, error) {
	return previewAttachmentData(id)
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

func (p *previewProvider) SetMessageInferenceClassification(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
	return 0, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) ListMasterCategories(context.Context, domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	return nil, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) ListContacts(context.Context, domainshared.AccountID) ([]domainmail.Contact, error) {
	return previewContacts(), nil
}

func (p *previewProvider) SetMessageCategories(context.Context, domainmail.FolderReference, domainshared.MessageID, []domainmail.CategoryName) ([]domainmail.CategoryName, error) {
	return nil, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SetSenderInferenceClassificationOverride(context.Context, domainshared.AccountID, domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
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

func (p *previewProvider) PermanentDeleteMessage(context.Context, domainmail.FolderReference, domainshared.MessageID) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) EmptyFolder(context.Context, domainmail.FolderReference) (appmail.EmptyFolderReport, error) {
	return appmail.EmptyFolderReport{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) WellKnownFolder(context.Context, domainshared.AccountID, domainmail.FolderKind) (domainmail.FolderReference, bool, error) {
	return domainmail.FolderReference{}, false, nil
}

func (p *previewProvider) FolderKinds(context.Context, domainshared.AccountID) (domainmail.FolderKindResolution, error) {
	return domainmail.FolderKindResolution{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) VerifiedSenders(context.Context, domainshared.AccountID) ([]domainmail.Recipient, error) {
	return p.account.Profile.VerifiedSenders(), nil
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

func (p *previewProvider) ReadReplyContext(context.Context, domainshared.AccountID, domainmail.ReplySource) (domainmail.ReplyContext, error) {
	return domainmail.ReplyContext{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SetReplyAllDraftRecipients(context.Context, domainshared.AccountID, domainshared.MessageID, domainmail.ReplyAllRecipients) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) AttachFilesToDraft(context.Context, domainshared.AccountID, domainshared.MessageID, []domainmail.OutgoingAttachment) error {
	return appshared.ErrUnsupportedOperation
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

func (p *previewProvider) LoadServerDraft(context.Context, domainshared.AccountID, domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
	return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CreateServerDraft(context.Context, domainshared.AccountID, domainmail.DraftOperationID, domainmail.DraftContent, []domainmail.OutgoingAttachment) (domainmail.VersionedServerDraft, error) {
	return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) RecoverServerDraftCreation(context.Context, domainshared.AccountID, domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
	return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) UpdateServerDraft(context.Context, domainshared.AccountID, domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
	return domainmail.VersionedServerDraft{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) DiscardServerDraft(context.Context, domainshared.AccountID, domainshared.MessageID, domainmail.DraftVersion) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) SendSavedDraft(context.Context, domainshared.AccountID, domainmail.VersionedServerDraft) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CalendarCapabilities(context.Context) (domainaccount.CalendarCapabilities, error) {
	return p.account.Profile.Capabilities().Calendar(), nil
}

func (p *previewProvider) CalendarSyncStrategy(context.Context) (appcalendar.SyncStrategy, error) {
	return appcalendar.SyncBySnapshot, nil
}

func (p *previewProvider) CalendarDeltaPage(context.Context, domaincalendar.ViewReference, domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.DeltaResponse, error) {
	link := domaincalendar.NewDeltaLink("https://preview.example.test/calendar/delta")
	return appcalendar.NewDeltaPageResponse(domaincalendar.NewDeltaPage(nil, domaincalendar.CompletedDeltaRound(link)), 0), nil
}

// CalendarOnlineMeetingSupport is unsupported, as the preview account cannot
// write events.
func (p *previewProvider) CalendarOnlineMeetingSupport(context.Context, domainshared.AccountID) (domaincalendar.OnlineMeetingSupport, error) {
	return domaincalendar.OnlineMeetingSupport{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) CalendarViewSnapshot(_ context.Context, view domaincalendar.ViewReference) (appcalendar.SnapshotResponse, error) {
	return appcalendar.SnapshotResponse{
		Occurrences: previewEventsOfCalendar(view, p.seededAt),
	}, nil
}

func (p *previewProvider) ListCalendars(_ context.Context, accountID domainshared.AccountID) ([]domaincalendar.Calendar, error) {
	return previewCalendars(accountID), nil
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

func (p *previewProvider) CreateRecurringEvent(context.Context, domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) RecoverRecurringEventCreation(context.Context, domaincalendar.EventCreation) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) LoadVersionedSeriesMaster(context.Context, domaincalendar.ViewReference, domainshared.EventID) (domaincalendar.VersionedSeriesMaster, error) {
	return domaincalendar.VersionedSeriesMaster{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) UpdateSeriesMaster(context.Context, domaincalendar.SeriesMasterUpdate) (domaincalendar.SeriesMaster, error) {
	return domaincalendar.SeriesMaster{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) DeleteSeriesMaster(context.Context, domaincalendar.VersionedSeriesMaster) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) LoadVersionedInvitation(
	_ context.Context,
	view domaincalendar.ViewReference,
	eventID domainshared.EventID,
	seriesMaster bool,
) (domaincalendar.VersionedInvitation, error) {
	if seriesMaster {
		return domaincalendar.VersionedInvitation{}, appshared.ErrUnsupportedOperation
	}
	version, err := domaincalendar.NewEventVersion("preview-version")
	if err != nil {
		return domaincalendar.VersionedInvitation{}, err
	}
	for _, event := range previewCalendarEventsForView(view, p.seededAt) {
		if event.ID() != eventID || !event.CanRespond() {
			continue
		}
		return domaincalendar.NewVersionedInvitation(domaincalendar.VersionedInvitationInput{
			View:              view,
			EventID:           eventID,
			Subject:           event.Subject(),
			Time:              event.Time(),
			Organizer:         event.Organizer(),
			MyResponse:        event.MyResponse(),
			ResponseRequested: event.ResponseRequested() == domainshared.Some(true),
			Version:           version,
		})
	}
	return domaincalendar.VersionedInvitation{}, appshared.ErrUnsupportedOperation
}

func (p *previewProvider) RespondToInvitation(context.Context, domaincalendar.MeetingResponseRequest) error {
	return appshared.ErrUnsupportedOperation
}

type previewCacheFactory struct {
	accountID domainshared.AccountID
	cache     *previewSessionCache
}

func (f *previewCacheFactory) OpenForAccount(_ context.Context, accountID domainshared.AccountID) (appaccount.SessionCache, error) {
	if accountID != f.accountID {
		return nil, appshared.ErrCacheAccountMismatch
	}
	if f.cache != nil {
		return f.cache, nil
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
	mu         sync.Mutex
	accountID  domainshared.AccountID
	seededAt   time.Time
	cutoff     time.Time
	folders    []domainmail.Folder
	syncStates map[domainmail.FolderReference]appmail.SyncState
	messages   map[domainmail.FolderReference][]domainmail.Message
	contents   map[domainshared.MessageID]domainmail.MessageContent
	signature  domainmail.Signature
	// recovery is the kept message of the preview session, in memory like the rest.
	recovery    domainmail.ComposerRecovery
	hasRecovery bool
	categories  []domainmail.MasterCategory
	contacts    []domainmail.Contact
	events      map[previewViewKey][]domaincalendar.Occurrence
	viewStates  map[previewViewKey]appcalendar.SyncState
	calendars   []domaincalendar.Calendar
}

type previewViewKey struct {
	startUnix  int64
	endUnix    int64
	calendarID string
}

func viewKeyFor(view domaincalendar.ViewReference) previewViewKey {
	r := view.Range()
	key := previewViewKey{
		startUnix: r.Start().UTC().UnixNano(),
		endUnix:   r.End().UTC().UnixNano(),
	}
	if id, secondary := view.CalendarID().Get(); secondary {
		key.calendarID = id.Value()
	}
	return key
}

func newPreviewSessionCache(
	accountID domainshared.AccountID,
	now time.Time,
	folders []domainmail.Folder,
	messages map[domainmail.FolderReference][]domainmail.Message,
	bodies map[domainshared.MessageID]domainmail.MessageBody,
) *previewSessionCache {
	syncStates := make(map[domainmail.FolderReference]appmail.SyncState, len(folders))
	cutoff := appshared.MailSyncCutoff(now)
	for _, folder := range folders {
		ref := folder.Reference()
		link := domainmail.NewDeltaLink("https://preview.example.test/delta/" + ref.FolderID().Value())
		if state, err := appmail.RestoreSyncState(appmail.SyncCheckpoint{
			Cutoff:             cutoff,
			DeltaLink:          domainshared.Some(link),
			LastSynchronizedAt: domainshared.Some(now),
			CheckpointRevision: 1,
		}); err == nil {
			syncStates[ref] = state
		}
	}
	contents := make(map[domainshared.MessageID]domainmail.MessageContent, len(bodies))
	for id, body := range bodies {
		contents[id] = domainmail.NewMessageContent(body, previewRecipients(id))
	}
	return &previewSessionCache{
		accountID:  accountID,
		seededAt:   now,
		cutoff:     cutoff,
		folders:    folders,
		syncStates: syncStates,
		messages:   messages,
		contents:   contents,
		categories: previewMasterCategories(),
		contacts:   previewContacts(),
		events:     make(map[previewViewKey][]domaincalendar.Occurrence),
		viewStates: make(map[previewViewKey]appcalendar.SyncState),
		calendars:  previewCalendars(accountID),
	}
}

func (c *previewSessionCache) RemoveAccount(context.Context, domainshared.AccountID) error {
	return nil
}

func (c *previewSessionCache) Close() error { return nil }

func (c *previewSessionCache) LoadFolderDeltaCursor(
	context.Context,
	domainshared.AccountID,
) (domainmail.FolderDeltaCursor, bool, error) {
	return domainmail.FolderDeltaCursor{}, false, nil
}

func (c *previewSessionCache) ClearFolderDeltaCursor(context.Context, domainshared.AccountID) error {
	return nil
}

func (c *previewSessionCache) ReplaceFoldersWithCursor(
	ctx context.Context,
	account domainshared.AccountID,
	folders []domainmail.Folder,
	_ domainmail.FolderDeltaCursor,
) error {
	return c.ReplaceFolders(ctx, account, folders)
}

func (c *previewSessionCache) ApplyFolderDelta(
	context.Context,
	domainshared.AccountID,
	[]domainmail.Folder,
	[]domainshared.FolderID,
	domainmail.FolderDeltaCursor,
) error {
	return appshared.ErrUnsupportedOperation
}

func (c *previewSessionCache) RebaselineFolderUnread(
	context.Context,
	domainmail.FolderReference,
	domainshared.Option[domainmail.UnreadCount],
) error {
	return nil
}

func (c *previewSessionCache) ReplaceFolders(_ context.Context, _ domainshared.AccountID, folders []domainmail.Folder) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(folders) > 0 {
		out := make([]domainmail.Folder, len(folders))
		copy(out, folders)
		c.folders = out
	}
	return nil
}

func (c *previewSessionCache) HasUnresolvedFolderKinds(context.Context, domainshared.AccountID) (bool, error) {
	return false, nil
}

func (c *previewSessionCache) StoreFolderKinds(context.Context, domainshared.AccountID, domainmail.FolderKindResolution) error {
	return nil
}

func (c *previewSessionCache) EnsureAccountSyncScope(_ context.Context, _ domainshared.AccountID, cutoff time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cutoff.IsZero() {
		c.cutoff = cutoff
	}
	return nil
}

func (c *previewSessionCache) EnsureFolderSyncState(_ context.Context, folder domainmail.FolderReference, cutoff time.Time) (appmail.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.syncStates != nil {
		if st, ok := c.syncStates[folder]; ok {
			return st, nil
		}
	}
	return appmail.InitialSyncState(cutoff), nil
}

func (c *previewSessionCache) LoadFolderSyncState(_ context.Context, folder domainmail.FolderReference) (appmail.SyncState, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.syncStates != nil {
		st, ok := c.syncStates[folder]
		return st, ok, nil
	}
	return appmail.SyncState{}, false, nil
}

func (c *previewSessionCache) CommitMessageDeltaPage(
	_ context.Context,
	folder domainmail.FolderReference,
	state appmail.SyncState,
	page domainmail.DeltaPage,
	syncedAt time.Time,
) (appmail.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.syncStates == nil {
		c.syncStates = make(map[domainmail.FolderReference]appmail.SyncState)
	}
	cutoff := state.Cutoff()
	if cutoff.IsZero() {
		cutoff = c.cutoff
	}
	link := page.Progress().Link()
	nextState, err := appmail.RestoreSyncState(appmail.SyncCheckpoint{
		Cutoff:             cutoff,
		DeltaLink:          domainshared.Some(link),
		LastSynchronizedAt: domainshared.Some(syncedAt.UTC()),
		CheckpointRevision: state.CheckpointRevision() + 1,
	})
	if err != nil {
		return state, err
	}
	c.syncStates[folder] = nextState
	return nextState, nil
}

func (c *previewSessionCache) BeginMessageFullResync(context.Context, domainmail.FolderReference, appmail.SyncState, domainmail.DeltaLink) (appmail.SyncState, error) {
	return appmail.SyncState{}, nil
}

func (c *previewSessionCache) ListFolders(context.Context, domainshared.AccountID) ([]domainmail.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]domainmail.Folder, len(c.folders))
	copy(out, c.folders)
	return out, nil
}

func (c *previewSessionCache) ListMessages(_ context.Context, folder domainmail.FolderReference) ([]domainmail.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	msgs := c.messages[folder]
	out := make([]domainmail.Message, len(msgs))
	copy(out, msgs)
	return out, nil
}

// SearchMessages matches the subject, sender and preview, ignoring case as the
// SQLite cache does (FoldSearchText), in seeded order, newest first.
func (c *previewSessionCache) SearchMessages(_ context.Context, folder domainmail.FolderReference, query domainmail.SearchQuery, limit int) ([]domainmail.Message, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	needle := domainmail.FoldSearchText(query.Text())
	var out []domainmail.Message
	for _, msg := range c.messages[folder] {
		if len(out) == limit {
			break
		}
		if strings.Contains(domainmail.FoldSearchText(previewSearchText(msg)), needle) {
			out = append(out, msg)
		}
	}
	return out, nil
}

func previewSearchText(msg domainmail.Message) string {
	meta := msg.Metadata()
	subject, _ := meta.Subject().Get()
	text := subject
	if from, ok := meta.Origin().From().Get(); ok {
		name, _ := from.DisplayName().Get()
		text += "\n" + name + "\n" + from.Address()
	}
	if preview, ok := meta.Preview().Get(); ok {
		text += "\n" + preview.Value()
	}
	return text
}

func (c *previewSessionCache) ReadMessage(_ context.Context, folder domainmail.FolderReference, id domainshared.MessageID) (appmail.CachedMessage, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range c.messages[folder] {
		if msg.ID() == id {
			content, hasContent := c.contents[id]
			optContent := domainshared.None[domainmail.MessageContent]()
			if hasContent {
				optContent = domainshared.Some(content)
			}
			return appmail.CachedMessage{Message: msg, Content: optContent}, true, nil
		}
	}
	return appmail.CachedMessage{}, false, nil
}

func (c *previewSessionCache) MessageReadState(_ context.Context, folder domainmail.FolderReference, id domainshared.MessageID) (domainmail.ReadState, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range c.messages[folder] {
		if msg.ID() == id {
			return msg.Metadata().ReadState(), true, nil
		}
	}
	return 0, false, nil
}

func (c *previewSessionCache) SetMessageReadState(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.ReadState) error {
	return nil
}

func (c *previewSessionCache) SetMessageFollowUpFlagStatus(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.FollowUpFlagStatus) error {
	return nil
}

func (c *previewSessionCache) SetMessageInferenceClassification(context.Context, domainmail.FolderReference, domainshared.MessageID, domainmail.InferenceClassification) error {
	return nil
}

func (c *previewSessionCache) SetMessageCategories(context.Context, domainmail.FolderReference, domainshared.MessageID, []domainmail.CategoryName) error {
	return nil
}

func (c *previewSessionCache) ListMasterCategories(context.Context, domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.categories), nil
}

func (c *previewSessionCache) ReplaceMasterCategories(_ context.Context, _ domainshared.AccountID, categories []domainmail.MasterCategory) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.categories = slices.Clone(categories)
	return nil
}

func (c *previewSessionCache) ListContacts(context.Context, domainshared.AccountID) ([]domainmail.Contact, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.contacts), nil
}

func (c *previewSessionCache) ReplaceContacts(_ context.Context, _ domainshared.AccountID, contacts []domainmail.Contact) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.contacts = slices.Clone(contacts)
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

func (c *previewSessionCache) RemoveCachedMessage(context.Context, domainmail.FolderReference, domainshared.MessageID) error {
	return nil
}

func (c *previewSessionCache) RemoveCachedFolderMessages(context.Context, domainmail.FolderReference) error {
	return nil
}

func (c *previewSessionCache) MoveCachedMessage(context.Context, domainmail.FolderReference, domainmail.FolderReference, domainshared.MessageID, domainshared.MessageID) error {
	return nil
}

func (c *previewSessionCache) CopyCachedMessage(context.Context, domainmail.FolderReference, domainmail.FolderReference, domainshared.MessageID, domainshared.MessageID) error {
	return nil
}

func (c *previewSessionCache) StoreMessageContent(_ context.Context, _ domainmail.FolderReference, id domainshared.MessageID, content domainmail.MessageContent) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.contents == nil {
		c.contents = make(map[domainshared.MessageID]domainmail.MessageContent)
	}
	c.contents[id] = content
	return nil
}

func (c *previewSessionCache) LoadSignature(context.Context, domainshared.AccountID) (domainmail.Signature, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.signature, nil
}

func (c *previewSessionCache) SaveSignature(_ context.Context, _ domainshared.AccountID, signature domainmail.Signature) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signature = signature
	return nil
}

func (c *previewSessionCache) LoadComposerRecovery(context.Context, domainshared.AccountID) (domainmail.ComposerRecovery, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.recovery, c.hasRecovery, nil
}

func (c *previewSessionCache) SaveComposerRecovery(_ context.Context, _ domainshared.AccountID, recovery domainmail.ComposerRecovery) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recovery, c.hasRecovery = recovery, true
	return nil
}

func (c *previewSessionCache) ClearComposerRecovery(context.Context, domainshared.AccountID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recovery, c.hasRecovery = domainmail.ComposerRecovery{}, false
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

func (c *previewSessionCache) LoadPendingDraftSave(context.Context, domainshared.AccountID) (domainmail.PendingDraftSave, bool, error) {
	return domainmail.PendingDraftSave{}, false, nil
}

func (c *previewSessionCache) StagePendingDraftSave(context.Context, domainmail.PendingDraftSave) error {
	return nil
}

func (c *previewSessionCache) AdvancePendingDraftSave(context.Context, domainmail.PendingDraftSave) error {
	return nil
}

func (c *previewSessionCache) ClearPendingDraftSave(context.Context, domainshared.AccountID, domainmail.DraftOperationID) error {
	return nil
}

func (c *previewSessionCache) EnsureView(_ context.Context, view domaincalendar.ViewReference) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := viewKeyFor(view)
	if c.viewStates != nil {
		if st, ok := c.viewStates[key]; ok {
			return st, nil
		}
	}
	if !c.seededAt.IsZero() {
		return appcalendar.SnapshotSyncState(c.seededAt), nil
	}
	return appcalendar.InitialSyncState(), nil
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

func (c *previewSessionCache) CalendarWriteSyncRequiredViews(context.Context, domainshared.AccountID) ([]domaincalendar.ViewReference, error) {
	return nil, nil
}

func (c *previewSessionCache) ClearCalendarWriteSyncRequired(context.Context, domainshared.AccountID) error {
	return nil
}

func (c *previewSessionCache) CommitCalendarDeltaPage(context.Context, domaincalendar.ViewReference, domaincalendar.DeltaPage, time.Time) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) ReplaceCalendarSnapshot(
	_ context.Context,
	view domaincalendar.ViewReference,
	occurrences []domaincalendar.Occurrence,
	completedAt time.Time,
) (appcalendar.SyncState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := viewKeyFor(view)
	if c.events == nil {
		c.events = make(map[previewViewKey][]domaincalendar.Occurrence)
	}
	if c.viewStates == nil {
		c.viewStates = make(map[previewViewKey]appcalendar.SyncState)
	}
	copied := make([]domaincalendar.Occurrence, len(occurrences))
	copy(copied, occurrences)
	c.events[key] = copied
	st := appcalendar.SnapshotSyncState(completedAt.UTC())
	c.viewStates[key] = st
	return st, nil
}

func (c *previewSessionCache) BeginCalendarFullResync(context.Context, domaincalendar.ViewReference, domainshared.Option[domaincalendar.DeltaLink]) (appcalendar.SyncState, error) {
	return appcalendar.SyncState{}, nil
}

func (c *previewSessionCache) ListEvents(_ context.Context, view domaincalendar.ViewReference) ([]domaincalendar.Occurrence, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.events != nil {
		if events, ok := c.events[viewKeyFor(view)]; ok {
			out := make([]domaincalendar.Occurrence, len(events))
			copy(out, events)
			return out, nil
		}
	}
	return previewEventsOfCalendar(view, c.seededAt), nil
}

func (c *previewSessionCache) ListCalendars(context.Context, domainshared.AccountID) ([]domaincalendar.Calendar, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calendars), nil
}

// ReplaceCalendars keeps the visibility of calendars the preview already shows.
func (c *previewSessionCache) ReplaceCalendars(_ context.Context, _ domainshared.AccountID, calendars []domaincalendar.Calendar) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	shown := make(map[domaincalendar.CalendarID]bool, len(c.calendars))
	for _, existing := range c.calendars {
		shown[existing.ID()] = existing.Visible()
	}
	replaced := make([]domaincalendar.Calendar, len(calendars))
	for i, calendar := range calendars {
		if visible, known := shown[calendar.ID()]; known {
			calendar = calendar.WithVisible(visible)
		}
		replaced[i] = calendar
	}
	c.calendars = replaced
	return nil
}

func (c *previewSessionCache) SetCalendarVisible(
	_ context.Context,
	_ domainshared.AccountID,
	calendarID domaincalendar.CalendarID,
	visible bool,
) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, calendar := range c.calendars {
		if calendar.ID() == calendarID {
			c.calendars[i] = calendar.WithVisible(visible)
			return nil
		}
	}
	return appcalendar.ErrCalendarNotFound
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

func (c *previewSessionCache) CommitRecurringEventCreation(context.Context, domaincalendar.EventCreation, domaincalendar.SeriesMaster) error {
	return nil
}

func (c *previewSessionCache) CommitSeriesMasterUpdate(context.Context, domaincalendar.SeriesMasterUpdate, domaincalendar.SeriesMaster) error {
	return nil
}

func (c *previewSessionCache) CommitSeriesMasterDeletion(context.Context, domaincalendar.VersionedSeriesMaster) error {
	return nil
}

func mustPreviewFolder(
	accountID domainshared.AccountID,
	id string,
	name string,
	kind domainmail.FolderKind,
	unread uint32,
) domainmail.Folder {
	fid, err := domainshared.NewFolderID(id)
	if err != nil {
		panic(err)
	}
	ref := domainmail.NewFolderReference(accountID, fid)
	folder, err := domainmail.NewFolder(ref, domainshared.None[domainmail.FolderReference](), name)
	if err != nil {
		panic(err)
	}
	return folder.
		WithKind(domainshared.Some(kind)).
		WithUnreadCount(domainshared.Some(domainmail.UnreadCount(unread)))
}

func mustPreviewMessage(
	folder domainmail.FolderReference,
	id string,
	fromAddr string,
	fromName string,
	receivedAt time.Time,
	readState domainmail.ReadState,
	flagged bool,
	subject string,
	previewText string,
) domainmail.Message {
	mid, err := domainshared.NewMessageID(id)
	if err != nil {
		panic(err)
	}
	sender, err := domainmail.NewMailbox(fromAddr, domainshared.Some(fromName))
	if err != nil {
		panic(err)
	}
	origin := domainmail.NewMessageOrigin(domainshared.Some(sender), domainshared.Some(sender))
	meta := domainmail.NewMessageMetadata(origin, receivedAt, readState).
		WithSubject(domainshared.Some(subject))
	if preview, ok := domainmail.PreviewFromUntrusted(previewText); ok {
		meta = meta.WithPreview(domainshared.Some(preview))
	}
	if flagged {
		meta = meta.WithFollowUpFlagStatus(domainshared.Some(domainmail.FollowUpFlagged))
	}
	return domainmail.NewMessage(folder, mid, meta)
}

func withPreviewAttachments(msg domainmail.Message, hasAttachments domainshared.Option[bool]) domainmail.Message {
	return domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithHasAttachments(hasAttachments))
}

func withPreviewImportance(msg domainmail.Message, importance domainmail.Importance) domainmail.Message {
	return domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithImportance(domainshared.Some(importance)))
}

func withPreviewCategories(msg domainmail.Message, names ...string) domainmail.Message {
	categories := make([]domainmail.CategoryName, 0, len(names))
	for _, raw := range names {
		name, err := domainmail.ParseCategoryName(raw)
		if err != nil {
			panic(err)
		}
		categories = append(categories, name)
	}
	return domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithCategories(domainshared.Some(categories)))
}

func previewMasterCategories() []domainmail.MasterCategory {
	entry := func(id, name string, color domainmail.CategoryColor) domainmail.MasterCategory {
		displayName, err := domainmail.ParseCategoryName(name)
		if err != nil {
			panic(err)
		}
		category, err := domainmail.NewMasterCategory(id, displayName, color)
		if err != nil {
			panic(err)
		}
		return category
	}
	return []domainmail.MasterCategory{
		entry("preview-category-urgent", "Urgent", domainmail.CategoryColorPreset0),
		entry("preview-category-work", "Work", domainmail.CategoryColorPreset7),
		entry("preview-category-finance", "Finance", domainmail.CategoryColorPreset4),
		entry("preview-category-follow-up", "Follow up", domainmail.CategoryColorPreset8),
	}
}

// previewContacts uses only the reserved example.test domain.
func previewContacts() []domainmail.Contact {
	entry := func(id, name string, addresses ...string) domainmail.Contact {
		recipients := make([]domainmail.Recipient, 0, len(addresses))
		for _, address := range addresses {
			recipient, err := domainmail.ParseRecipient(address)
			if err != nil {
				panic(err)
			}
			recipients = append(recipients, recipient)
		}
		contact, err := domainmail.NewContact(id, name, recipients)
		if err != nil {
			panic(err)
		}
		return contact
	}
	return []domainmail.Contact{
		entry("preview-contact-claire", "Claire Example", "claire@example.test"),
		entry("preview-contact-david", "David Example", "david@example.test"),
		entry("preview-contact-elena", "Elena Example", "elena@example.test", "elena.alt@example.test"),
		entry("preview-contact-finance", "Finance Team", "finance@example.test"),
	}
}

// previewRecipients gives each seeded message the lines the reader shows: a
// short list with a Cc, a long one, one with a lookalike name, a name-only person
// and an unlisted count, and a sent message with a Bcc. The newsletter has none.
func previewRecipients(id domainshared.MessageID) domainmail.MessageRecipients {
	entry := func(name, address string) domainmail.RecipientEntry {
		return domainmail.RecipientEntry{Name: name, Address: address}
	}
	switch id.Value() {
	case "msg-inbox-1":
		return domainmail.NewMessageRecipients(
			[]domainmail.RecipientEntry{entry("Preview Account", "preview@example.test"), entry("Elena Example", "elena@example.test")},
			[]domainmail.RecipientEntry{entry("Samira Patel", "samira.patel@example.test")},
			nil,
		)
	case "msg-inbox-2":
		names := []string{
			"Ada Lin", "Elena Rostova", "Priya Nair", "Jonas Berg", "Lucia Moreno", "Tomás Silva", "Mei Tanaka",
			"Omar Haddad", "Ines Duarte", "Felix Wagner", "Hana Kim", "Noah Brooks", "Zara Ahmed", "Leo Martin",
			"Ruth Okafor", "Aiko Sato", "Ben Carter", "Chloe Dubois", "Dev Mehta", "Emil Novak", "Farah Aziz",
			"Gus Lindqvist", "Hugo Ferreira", "Ivy Chen", "Jamal Wright", "Kira Ivanova", "Liam Byrne", "Maya Cohen",
		}
		to := make([]domainmail.RecipientEntry, len(names))
		for i, name := range names {
			to[i] = entry(name, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"@example.test")
		}
		return domainmail.NewMessageRecipients(to, []domainmail.RecipientEntry{entry("Samira Patel", "samira.patel@example.test")}, nil)
	case "msg-inbox-3":
		recipients, err := domainmail.RestoreMessageRecipients(
			[]domainmail.RecipientEntry{
				entry("Preview Account", "preview@example.test"),
				entry("finance@example.test", "accounts.payable@example.test"),
				entry("Jordan Reyes", ""),
				entry("שרה כהן", "sara.cohen@example.test"),
				entry("", "no.name@example.test"),
			},
			nil,
			nil,
			2,
		)
		if err != nil {
			panic(err)
		}
		return recipients
	case "msg-sent-1":
		return domainmail.NewMessageRecipients(
			[]domainmail.RecipientEntry{entry("Claire Example", "claire@example.test")},
			nil,
			[]domainmail.RecipientEntry{entry("Priya Nair", "priya.nair@example.test")},
		)
	}
	return domainmail.MessageRecipients{}
}

func withPreviewClassification(msg domainmail.Message, classification domainmail.InferenceClassification) domainmail.Message {
	return domainmail.NewMessage(msg.Folder(), msg.ID(), msg.Metadata().WithInferenceClassification(domainshared.Some(classification)))
}

func previewSeedMail(
	accountID domainshared.AccountID,
	now time.Time,
) ([]domainmail.Folder, map[domainmail.FolderReference][]domainmail.Message, map[domainshared.MessageID]domainmail.MessageBody) {
	inbox := mustPreviewFolder(accountID, "folder-inbox", "Inbox", domainmail.FolderKindInbox, 2)
	drafts := mustPreviewFolder(accountID, "folder-drafts", "Drafts", domainmail.FolderKindDrafts, 0)
	sent := mustPreviewFolder(accountID, "folder-sent", "Sent Items", domainmail.FolderKindSentItems, 0)
	archive := mustPreviewFolder(accountID, "folder-archive", "Archive", domainmail.FolderKindArchive, 0)
	junk := mustPreviewFolder(accountID, "folder-junk", "Junk Email", domainmail.FolderKindJunkEmail, 0)
	deleted := mustPreviewFolder(accountID, "folder-deleted", "Deleted Items", domainmail.FolderKindDeletedItems, 0)
	folders := []domainmail.Folder{inbox, drafts, sent, archive, junk, deleted}

	// The messages sit on the local day they are named for, whatever the time of
	// day.
	local := now.In(time.Local)
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	elapsed := local.Sub(midnight)
	todayMorning := midnight.Add(elapsed * 3 / 4)
	todayEarlier := midnight.Add(elapsed / 2)
	yesterday := midnight.Add(-2 * time.Hour)

	m1 := mustPreviewMessage(
		inbox.Reference(),
		"msg-inbox-1",
		"claire@example.test",
		"Claire Example",
		todayMorning,
		domainmail.ReadStateUnread,
		true,
		"Q4 release checklist",
		"Please review the pure-Go Linux build checklist before Friday.",
	)
	m2 := mustPreviewMessage(
		inbox.Reference(),
		"msg-inbox-2",
		"dev@example.test",
		"Dev Team",
		todayEarlier,
		domainmail.ReadStateUnread,
		false,
		"Weekly engineering digest",
		"Desktop integration tests are ready for review.",
	)
	m3 := mustPreviewMessage(
		inbox.Reference(),
		"msg-inbox-3",
		"alex@example.test",
		"Alex Example",
		yesterday,
		domainmail.ReadStateRead,
		false,
		"Lunch notes from yesterday",
		"Following up on yesterday's design sync notes.",
	)
	m4Other := mustPreviewMessage(
		inbox.Reference(),
		"msg-inbox-4",
		"updates@example.test",
		"Product Updates",
		yesterday.Add(-30*time.Minute),
		domainmail.ReadStateRead,
		false,
		"Monthly product newsletter",
		"Release highlights and synthetic community updates.",
	)
	m4 := mustPreviewMessage(
		sent.Reference(),
		"msg-sent-1",
		"preview@example.test",
		"Einfach Mail Preview",
		yesterday.Add(-time.Hour),
		domainmail.ReadStateRead,
		false,
		"Welcome to Einfach Mail",
		"Synthetic sent message for preview validation.",
	)

	// The sent message keeps an unknown attachment value, so every state shows.
	m1 = withPreviewAttachments(m1, domainshared.Some(true))
	m2 = withPreviewAttachments(m2, domainshared.Some(false))
	m3 = withPreviewAttachments(m3, domainshared.Some(true))

	// Every importance state shows. The sent message keeps an unknown one.
	m1 = withPreviewImportance(m1, domainmail.ImportanceNormal)
	m2 = withPreviewImportance(m2, domainmail.ImportanceHigh)
	m3 = withPreviewImportance(m3, domainmail.ImportanceHigh)

	// The newsletter is the one message in Other. It is read, so the Inbox unread
	// count stays 2.
	m1 = withPreviewClassification(m1, domainmail.InferenceClassificationFocused)
	m2 = withPreviewClassification(m2, domainmail.InferenceClassificationFocused)
	m3 = withPreviewClassification(m3, domainmail.InferenceClassificationFocused)
	m4Other = withPreviewClassification(m4Other, domainmail.InferenceClassificationOther)

	m1 = withPreviewCategories(m1, "Urgent", "Work", "Follow up")
	m2 = withPreviewCategories(m2, "Finance")

	messages := map[domainmail.FolderReference][]domainmail.Message{
		inbox.Reference(): {m1, m2, m3, m4Other},
		sent.Reference():  {m4},
	}
	bodies := map[domainshared.MessageID]domainmail.MessageBody{
		m1.ID(): domainmail.NewMessageBody(
			domainmail.BodyTypeHTML,
			`<table width="640" style="min-width: 640px"><tr><td>`+
				`<div style="background-color: #0F6CBD; color: #FFFFFF; padding: 16px 20px; border-radius: 8px">`+
				`<h2 style="margin: 0; font-size: 20px">Q4 release checklist</h2>`+
				`<p style="margin: 4px 0 0 0">Desktop build · Linux</p></div>`+
				`<p>Please review the pure-Go Linux build checklist before Friday.</p>`+
				`<table width="100%" cellpadding="8" style="border-collapse: collapse; border: 1px solid #E0E0E0">`+
				`<tr bgcolor="#F5F5F5"><th align="left">Step</th><th align="left">Status</th></tr>`+
				`<tr><td>Build with <code>CGO_ENABLED=0</code></td><td style="color: #107C10">Done</td></tr>`+
				`<tr><td>Headless UI checks</td><td style="color: #107C10">Done</td></tr>`+
				`<tr><td>Desktop accessibility pass</td><td style="color: #BC4B09">In review</td></tr>`+
				`</table>`+
				`<p>Remote images stay blocked by default:</p>`+
				`<img src="https://tracker.example.test/pixel.png" alt="Blocked tracker">`+
				`<p><a href="https://example.test/checklist" style="display: inline-block; background-color: #0F6CBD; `+
				`color: #FFFFFF; padding: 8px 16px; border-radius: 4px; text-decoration: none">Open release checklist</a></p>`+
				`<script>window.__shouldNeverRun = true;</script>`+
				`</td></tr></table>`,
		),
		m2.ID(): domainmail.NewMessageBody(
			domainmail.BodyTypeText,
			"Desktop integration tests are ready for review.\n\nEverything builds cleanly with CGO_ENABLED=0.",
		),
		m3.ID(): domainmail.NewMessageBody(
			domainmail.BodyTypeText,
			"Following up on yesterday's design sync notes.",
		),
		m4Other.ID(): domainmail.NewMessageBody(
			domainmail.BodyTypeText,
			"Release highlights and synthetic community updates.\n\nThis synthetic newsletter lives in the Other view of the Inbox.",
		),
		m4.ID(): domainmail.NewMessageBody(
			domainmail.BodyTypeText,
			"Synthetic sent message for preview validation.",
		),
	}
	return folders, messages, bodies
}

func previewWeekStart(seededAt time.Time) time.Time {
	day := time.Date(seededAt.Year(), seededAt.Month(), seededAt.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

// previewCalendarEventsForView also has events in the weeks around seededAt, so
// a day, work week, week or month each has something to show.
func previewCalendarEventsForView(view domaincalendar.ViewReference, seededAt time.Time) []domaincalendar.Occurrence {
	start := previewWeekStart(seededAt)
	tueStart := start.Add(24 * time.Hour)
	wedStart := tueStart.Add(24 * time.Hour)
	thuEnd := wedStart.Add(24 * time.Hour)
	week := func(days int, hour int) time.Time {
		return start.AddDate(0, 0, days).Add(time.Duration(hour) * time.Hour)
	}

	// Tuesday holds five all-day events, past the grid's cap of three, so the
	// preview shows "+N more".
	events := []domaincalendar.Occurrence{
		mustPreviewOccurrence(
			view,
			"evt-preview-1",
			"Weekly Team Standup",
			start.Add(33*time.Hour),
			start.Add(34*time.Hour),
			false,
			domainshared.Some("Room 4A"),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-2",
			"Release Prep",
			wedStart,
			thuEnd,
			true,
			domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-4",
			"Partner Offsite",
			start.Add(9*time.Hour),
			start.Add(65*time.Hour),
			false,
			domainshared.Some("Conference Center"),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-5",
			"Company Holiday",
			tueStart,
			wedStart,
			true,
			domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-6",
			"Out of Office: Sam",
			tueStart,
			wedStart,
			true,
			domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-7",
			"Quarterly Planning",
			tueStart,
			wedStart,
			true,
			domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-8",
			"Team Retro Day",
			tueStart,
			wedStart,
			true,
			domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view,
			"evt-preview-3",
			"Design Review",
			start.Add(86*time.Hour),
			start.Add(87*time.Hour),
			false,
			domainshared.Some("https://meet.example.test/design"),
		),
		mustPreviewOccurrence(
			view, "evt-preview-9", "Sprint Kickoff",
			week(-6, 10), week(-6, 11), false, domainshared.Some("Room 2B"),
		),
		mustPreviewOccurrence(
			view, "evt-preview-10", "Training Day",
			week(-4, 0), week(-3, 0), true, domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view, "evt-preview-11", "Architecture Sync",
			week(8, 14), week(8, 15), false, domainshared.Some("Room 4A"),
		),
		mustPreviewOccurrence(
			view, "evt-preview-12", "Budget Check-in",
			week(14, 9), week(14, 10), false, domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view, "evt-preview-13", "Product Launch",
			week(15, 0), week(16, 0), true, domainshared.None[string](),
		),
		mustPreviewOccurrence(
			view, "evt-preview-14", "Quarterly Review",
			week(21, 13), week(21, 14), false, domainshared.Some("Conference Center"),
		),
		previewStandup(view, "preview-standup-mon", week(0, 8)),
		previewStandup(view, "preview-standup-wed", week(2, 8)),
		previewStandup(view, "preview-standup-fri", week(4, 8)),
		previewOrganizedMeeting(view, "evt-preview-meeting-1", "Project Kickoff", week(3, 10), week(3, 11)),
		previewInvitation(view, "evt-preview-invite-1", "Budget Review", week(3, 8), week(3, 9)),
	}
	events = slices.DeleteFunc(events, func(event domaincalendar.Occurrence) bool {
		return !event.Time().Overlaps(view.Range())
	})
	for i, event := range events {
		switch event.ID().Value() {
		case "evt-preview-1":
			events[i] = withPreviewDetails(event, 10, domaincalendar.OnlineMeetingProvider(0))
		case "evt-preview-3":
			events[i] = withPreviewDetails(event, 15, domaincalendar.OnlineMeetingProviderTeamsForBusiness)
		}
	}
	return events
}

func previewStandup(view domaincalendar.ViewReference, id string, start time.Time) domaincalendar.Occurrence {
	occurrence := mustPreviewOccurrence(view, id, "Daily Sync", start, start.Add(15*time.Minute), false, domainshared.None[string]())
	masterID, err := domainshared.NewEventID("preview-series-standup")
	if err != nil {
		panic(err)
	}
	occurrence, err = occurrence.WithSeriesMembership(domaincalendar.OccurrenceSeriesInstance, domainshared.Some(masterID))
	if err != nil {
		panic(err)
	}
	return occurrence
}

func previewParticipant(local, name string) domaincalendar.Participant {
	address, err := domainmail.ParseRecipient(local + "@example.test")
	if err != nil {
		panic(err)
	}
	return domaincalendar.NewParticipant(address, domainshared.Some(name))
}

func previewAttendee(
	local, name string,
	kind domaincalendar.AttendeeType,
	status domaincalendar.ResponseStatus,
) domaincalendar.Attendee {
	participant := previewParticipant(local, name)
	attendee, err := domaincalendar.NewAttendee(
		participant.Address(), participant.Name(), kind, domainshared.Some(status),
	)
	if err != nil {
		panic(err)
	}
	return attendee
}

func previewOrganizedMeeting(
	view domaincalendar.ViewReference,
	id, subject string,
	start, end time.Time,
) domaincalendar.Occurrence {
	occurrence := mustPreviewOccurrence(view, id, subject, start, end, false, domainshared.None[string]())
	var patch domaincalendar.OccurrencePatch
	patch.SetIsOrganizer(domainshared.Some(true))
	patch.SetOrganizer(domainshared.Some(previewParticipant("preview.user", "Preview User")))
	patch.SetAttendees([]domaincalendar.Attendee{
		previewAttendee("avery", "Avery Stone", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
		previewAttendee("blake", "Blake Rivers", domaincalendar.AttendeeRequired, domaincalendar.ResponseTentativelyAccepted),
		previewAttendee("casey", "Casey Lane", domaincalendar.AttendeeOptional, domaincalendar.ResponseNotResponded),
		previewAttendee("room-4a", "Room 4A", domaincalendar.AttendeeResource, domaincalendar.ResponseAccepted),
	})
	if err := patch.ApplyTo(&occurrence); err != nil {
		panic(err)
	}
	return occurrence
}

func previewInvitation(
	view domaincalendar.ViewReference,
	id, subject string,
	start, end time.Time,
) domaincalendar.Occurrence {
	occurrence := mustPreviewOccurrence(view, id, subject, start, end, false, domainshared.None[string]())
	var patch domaincalendar.OccurrencePatch
	patch.SetIsOrganizer(domainshared.Some(false))
	patch.SetOrganizer(domainshared.Some(previewParticipant("morgan", "Morgan Ellis")))
	patch.SetMyResponse(domainshared.Some(domaincalendar.ResponseNotResponded))
	patch.SetResponseRequested(domainshared.Some(true))
	patch.SetAttendees([]domaincalendar.Attendee{
		previewAttendee("morgan", "Morgan Ellis", domaincalendar.AttendeeRequired, domaincalendar.ResponseAccepted),
		previewAttendee("preview.user", "Preview User", domaincalendar.AttendeeRequired, domaincalendar.ResponseNotResponded),
	})
	if err := patch.ApplyTo(&occurrence); err != nil {
		panic(err)
	}
	return occurrence
}

func withPreviewDetails(event domaincalendar.Occurrence, reminderMinutes int, provider domaincalendar.OnlineMeetingProvider) domaincalendar.Occurrence {
	reminder, err := domaincalendar.NewReminder(reminderMinutes)
	if err != nil {
		panic(err)
	}
	var patch domaincalendar.OccurrencePatch
	patch.SetReminder(domainshared.Some(reminder))
	if provider.Valid() {
		patch.SetOnlineMeeting(true)
		patch.SetOnlineMeetingProvider(domainshared.Some(provider))
	}
	if err := patch.ApplyTo(&event); err != nil {
		panic(err)
	}
	return event
}

func mustPreviewOccurrence(
	view domaincalendar.ViewReference,
	id string,
	subject string,
	start, end time.Time,
	allDay bool,
	location domainshared.Option[string],
) domaincalendar.Occurrence {
	eventID, err := domainshared.NewEventID(id)
	if err != nil {
		panic(err)
	}
	var timePatch domaincalendar.OccurrenceTimePatch
	timePatch.SetStart(start)
	timePatch.SetEnd(end)
	timePatch.SetIsAllDay(allDay)
	var patch domaincalendar.OccurrencePatch
	patch.SetSubject(domainshared.Some(subject))
	patch.SetTime(timePatch)
	if location.IsSome() {
		patch.SetLocation(location)
	}
	occ, err := patch.NewOccurrence(view, eventID)
	if err != nil {
		panic(err)
	}
	return occ
}

func previewCalendars(accountID domainshared.AccountID) []domaincalendar.Calendar {
	newCalendar := func(id, name string, color domaincalendar.CalendarColor, primary, canEdit bool, order int) domaincalendar.Calendar {
		calendarID, err := domaincalendar.NewCalendarID(id)
		if err != nil {
			panic(err)
		}
		calendar, err := domaincalendar.NewCalendar(domaincalendar.CalendarInput{
			AccountID: accountID, ID: calendarID, Name: name, Color: color,
			IsPrimary: primary, CanEdit: canEdit, Visible: true, SortOrder: order,
		})
		if err != nil {
			panic(err)
		}
		return calendar
	}
	return []domaincalendar.Calendar{
		newCalendar("preview-calendar", "Calendar", domaincalendar.CalendarColorLightBlue, true, true, 0),
		newCalendar("preview-team", "Team Releases", domaincalendar.CalendarColorLightGreen, false, true, 1),
		newCalendar("preview-holidays", "Company Holidays", domaincalendar.CalendarColorLightOrange, false, false, 2),
	}
}

func previewEventsOfCalendar(view domaincalendar.ViewReference, seededAt time.Time) []domaincalendar.Occurrence {
	id, secondary := view.CalendarID().Get()
	if !secondary {
		return previewCalendarEventsForView(view, seededAt)
	}
	start := previewWeekStart(seededAt)
	var events []domaincalendar.Occurrence
	switch id.Value() {
	case "preview-team":
		events = []domaincalendar.Occurrence{
			mustPreviewOccurrence(view, "team-release-train", "Release Train",
				start.Add(2*24*time.Hour+15*time.Hour), start.Add(2*24*time.Hour+16*time.Hour),
				false, domainshared.Some("Build Room")),
			mustPreviewOccurrence(view, "team-hotfix-window", "Hotfix Window",
				start.Add(3*24*time.Hour+9*time.Hour), start.Add(3*24*time.Hour+10*time.Hour),
				false, domainshared.None[string]()),
		}
	case "preview-holidays":
		events = []domaincalendar.Occurrence{
			mustPreviewOccurrence(view, "holiday-founders-day", "Founders Day",
				start.Add(4*24*time.Hour), start.Add(5*24*time.Hour),
				true, domainshared.None[string]()),
		}
	}
	return slices.DeleteFunc(events, func(event domaincalendar.Occurrence) bool {
		return !event.Time().Overlaps(view.Range())
	})
}

func (p *previewProvider) DeleteFolder(context.Context, domainshared.AccountID, domainmail.FolderReference) error {
	return appshared.ErrUnsupportedOperation
}

func (p *previewProvider) EmptyFolderToDeletedItems(
	context.Context,
	domainmail.FolderReference,
	domainmail.FolderReference,
) (appmail.EmptyFolderReport, error) {
	return appmail.EmptyFolderReport{}, appshared.ErrUnsupportedOperation
}
