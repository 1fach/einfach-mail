package mail

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const (
	messageListMinWidth     float32 = 288
	messageListDefaultWidth float32 = 352
	messageListMaxWidth     float32 = 480
	messageReaderMinWidth   float32 = 480
	splitHandleReserve      float32 = 16
)

// Options configures a Mail View.
type Options struct {
	Account           appaccount.ConnectedAccount
	Workflow          *appmail.MailWorkflow
	RequestPermission func(appaccount.PermissionRequest)
	PostUI            func(func())
	Clock             *components.LocalClock
	SkipInitialLoad   bool
	// HTMLRenderer renders sanitized HTML when the user opts in per
	// message. Nil leaves every HTML message in the text-first view.
	HTMLRenderer HTMLRenderer
	// SearchDebounce is the pause after the last keystroke before the search
	// runs. Zero means the default.
	SearchDebounce time.Duration
	// Notifier shows a desktop notification when a sync adds new Inbox mail.
	// Nil shows none.
	Notifier DesktopNotifier
	// NotificationMode returns how much a notification may show, read at
	// each notification so a Settings change applies at once. Nil means
	// appmail.NotificationPrivate.
	NotificationMode func() appmail.NotificationDetail
	// AttachmentFiles bridges native file dialogs, safe reads, atomic saves,
	// and reveal/open actions. Nil disables attachment file operations.
	AttachmentFiles AttachmentFiles
}

type compactMailPane int

const (
	compactPaneList compactMailPane = iota
	compactPaneReader
)

type syncStatusKind int

const (
	syncIdle syncStatusKind = iota
	syncLoadingCache
	syncSyncing
	syncRebuilding
	syncUpToDate
	syncFailed
)

func (s syncStatusKind) isActive() bool {
	return s == syncLoadingCache || s == syncSyncing || s == syncRebuilding
}

type messageListState int

const (
	listReady messageListState = iota
	listLoading
	listFailed
)

type messageDetailKind int

const (
	detailEmpty messageDetailKind = iota
	detailLoading
	detailOpened
	detailMoveCompleted
	detailDeleteCompleted
	detailPermanentDeleteCompleted
	detailClassificationCompleted
	detailFailed
)

// htmlViewState is the opt-in rendered HTML view of an opened message.
type htmlViewState int

const (
	htmlViewText htmlViewState = iota
	htmlViewLoading
	htmlViewLoaded
	htmlViewFailed
)

type messageDetailState struct {
	kind      messageDetailKind
	messageID domainshared.MessageID
	opened    appmail.OpenedMessage
	// serverHit is the search result an opened message came from when the
	// cache lacks it. The opt-in HTML view fetches the body through it.
	serverHit        *appmail.SearchHit
	err              error
	destination      domainmail.FolderReference
	destinationLabel string
	openActionLabel  string
	// completionText, completionAlert and completionPerm describe a finished
	// Focused or Other move: what to say, whether it is a warning, and whether
	// to offer the permission review.
	completionText  string
	completionAlert bool
	completionPerm  bool

	htmlState htmlViewState
	richHTML  *appmail.SanitizedRichHTML
	htmlDark  bool
	htmlErr   string

	attachState       attachmentListState
	attachments       []domainmail.Attachment
	attachErr         string
	attachSaveActive  bool
	attachSaveID      string
	savedAttachments  map[string]savedAttachmentInfo
	attachNotice      string
	attachNoticeAlert bool
}

type writeRecoveryReason int

const (
	recoveryNone writeRecoveryReason = iota
	recoveryInitialSyncRequired
	recoveryMoveOutcomeUnknown
	recoveryCopyOutcomeUnknown
	recoveryMoveCacheNeedsSync
	recoveryPermanentDeleteOutcomeUnknown
	recoveryPermanentDeleteCacheNeedsSync
	recoveryCopyCacheNeedsSync
	recoveryFolderCreateNeedsSync
	recoveryFolderCreateOutcomeUnknown
	recoveryFolderRenameNeedsSync
	recoveryFolderRenameOutcomeUnknown
	recoveryFolderMoveNeedsSync
	recoveryFolderMoveOutcomeUnknown
	recoveryFolderDeleteNeedsSync
	recoveryFolderDeleteOutcomeUnknown
)

type writeFeedbackKind int

const (
	writeIdle writeFeedbackKind = iota
	writePending
	writeConfirmed
	writeConfirmedNeedsSync
	writeFailed
)

type messageWriteStatus struct {
	kind       writeFeedbackKind
	messageID  domainshared.MessageID
	message    string
	isAlert    bool
	allowPerm  bool
	actionKind string
}

type folderReadState struct {
	kind    writeFeedbackKind
	folder  domainmail.FolderReference
	message string
	isAlert bool
	err     error
	// syncGen is the latest sync generation when the outcome arrived. Only a
	// later sync can reconcile the folder and retire a non-alert notice.
	syncGen uint64
}

type folderMutationKind int

const (
	folderMutIdle folderMutationKind = iota
	folderMutLoading
	folderMutReady
	folderMutEmpty
	folderMutPending
	folderMutConfirmed
	folderMutStaleHierarchy
	folderMutNeedsSync
	folderMutOutcomeUnknown
	folderMutFailed
)

type folderCreateDialogState struct {
	open        bool
	name        string
	parentIndex int
	status      folderMutationKind
	errMessage  string
	session     uint64
}

type folderRenameDialogState struct {
	open       bool
	folder     domainmail.FolderReference
	name       string
	status     folderMutationKind
	errMessage string
	session    uint64
}

// folderDeleteDialogState is the confirmation for deleting one folder. The
// request itself shows no dialog: its outcome appears in the folder feedback
// or the write recovery notice.
type folderDeleteDialogState struct {
	open   bool
	folder domainmail.FolderReference
	name   string
}

// emptyFolderState holds the confirmation for emptying one folder to Deleted
// Items and the notice about the last empty.
type emptyFolderState struct {
	confirmOpen bool
	folder      domainmail.FolderReference
	name        string
	notice      emptyDeletedNotice
}

type folderMoveDialogState struct {
	open             bool
	source           domainmail.FolderReference
	candidates       []domainmail.Folder
	selectedIdx      int
	status           folderMutationKind
	errMessage       string
	needsSync        bool
	destinationFocus components.FocusGroup[domainshared.FolderID]
}

type messagePickerDialogState struct {
	open        bool
	isCopy      bool
	messageID   domainshared.MessageID
	source      domainmail.FolderReference
	selectedIdx int
	focus       components.FocusGroup[domainshared.FolderID]
}

// View renders the Mail navigation sidebar, responsive list/reader panes,
// folder management dialogs, and composer, satisfying workspace.FeaturePane.
type View struct {
	opts           Options
	account        appaccount.ConnectedAccount
	workflow       *appmail.MailWorkflow
	clock          components.LocalClock
	hasCustomClock bool

	rootCtx    context.Context
	rootCancel context.CancelFunc

	folders        []domainmail.Folder
	selectedFolder *domainmail.FolderReference
	messages       []domainmail.Message
	search         searchState
	syncState      *appmail.SyncState
	syncStatus     syncStatusKind
	syncErr        error
	syncTaskActive bool
	syncGen        uint64

	pendingSendLoaded bool
	pendingSend       *domainmail.PendingSend
	pendingSendErr    error

	// pendingDraft is the unresolved draft creation marker: a save that may
	// have created a draft. draftNotice is the last draft outcome that has no
	// composer to show it; draftBusy covers a draft read or recovery.
	pendingDraft *domainmail.PendingDraftCreation
	draftNotice  draftNotice
	draftBusy    bool

	// signature is the account's signature once signatureLoaded; a failed
	// load settles as loaded with the empty signature.
	signature       domainmail.Signature
	signatureLoaded bool

	listState           messageListState
	listErr             error
	listWidth           float32
	compactPane         compactMailPane
	folderWriteSyncReq  bool
	writeRecovery       writeRecoveryReason
	detail              messageDetailState
	openMessageGen      uint64
	openHTMLGen         uint64
	openAttachGen       uint64
	confirmOpenAttach     bool
	confirmOpenAttachPath string
	messageUpdateActive bool

	readStateFeedback      messageWriteStatus
	flagFeedback           messageWriteStatus
	classificationFeedback messageWriteStatus
	categoryFeedback       messageWriteStatus
	inboxTab               inboxTab
	junkFeedback           messageWriteStatus
	moveFeedback           messageWriteStatus
	copyFeedback           messageWriteStatus
	wellKnownFeedback      messageWriteStatus
	permanentFeedback      messageWriteStatus
	permanentDelete        permanentDeleteState
	emptyDeleted           emptyDeletedState
	folderRead             folderReadState
	confirmFolderRead      bool
	folderCreate           folderCreateDialogState
	folderRename           folderRenameDialogState
	folderMove             folderMoveDialogState
	folderDelete           folderDeleteDialogState
	emptyFolder            emptyFolderState
	folderFeedbackMsg      string
	folderFeedbackAlert    bool
	folderFeedbackPerm     bool
	messagePicker          messagePickerDialogState
	categoryPicker         categoryPickerState
	categories             []domainmail.MasterCategory
	categoriesNotice       categoriesNoticeKind
	contactSuggestions     []components.RecipientSuggestion
	contactsAccessDenied   bool
	composer               *composerState

	folderFocus  components.FocusGroup[domainshared.FolderID]
	messageFocus components.FocusGroup[domainshared.MessageID]
	listFocus    ui.Handle
	newMailFocus ui.Handle
	backFocus    ui.Handle

	mu             sync.Mutex
	closed         bool
	servicesReady  bool
	uiServices     ui.Services
	pendingUpdates []func()
}

// NewView constructs a Mail view for opts and starts initial cache load + sync
// unless SkipInitialLoad is set.
func NewView(opts Options) *View {
	clock := components.SystemClock()
	hasCustomClock := opts.Clock != nil
	if hasCustomClock {
		clock = *opts.Clock
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	v := &View{
		opts:               opts,
		account:            opts.Account,
		workflow:           opts.Workflow,
		clock:              clock,
		hasCustomClock:     hasCustomClock,
		rootCtx:            rootCtx,
		rootCancel:         rootCancel,
		listWidth:          messageListDefaultWidth,
		compactPane:        compactPaneList,
		listState:          listLoading,
		syncStatus:         syncLoadingCache,
		writeRecovery:      recoveryInitialSyncRequired,
		folderWriteSyncReq: true,
	}
	if opts.Workflow != nil {
		v.loadSignature()
	}
	if opts.SkipInitialLoad || opts.Workflow == nil {
		v.syncStatus = syncIdle
		v.listState = listReady
		v.writeRecovery = recoveryNone
		v.folderWriteSyncReq = false
	} else {
		v.loadCacheAndSync()
	}
	return v
}

// CanNavigateAway reports whether leaving the Mail view is safe right now.
// It returns false while any message/folder mutation, draft read/recovery, or composer operation is in flight.
func (v *View) CanNavigateAway() bool {
	if v.messageUpdateActive {
		return false
	}
	if v.draftBusy {
		return false
	}
	if v.detail.attachSaveActive {
		return false
	}
	if v.composer != nil && v.composer.inFlight {
		return false
	}
	return true
}

// Close cancels all active background contexts and ignores future async results.
func (v *View) Close() {
	v.mu.Lock()
	v.closed = true
	v.pendingUpdates = nil
	v.mu.Unlock()

	v.syncGen++
	v.openMessageGen++
	v.openHTMLGen++
	v.openAttachGen++
	v.confirmOpenAttach = false
	v.confirmOpenAttachPath = ""
	v.clearHTMLRenderer()
	v.search.reset()
	v.rootCancel()
}

// resetDetail replaces the reader detail and drops any rendered HTML and
// attachment list/save state so neither outlives the message it belongs to.
func (v *View) resetDetail(next messageDetailState) {
	v.openHTMLGen++
	v.openAttachGen++
	v.confirmOpenAttach = false
	v.confirmOpenAttachPath = ""
	v.clearHTMLRenderer()
	v.detail = next
}

func (v *View) clearHTMLRenderer() {
	if v.opts.HTMLRenderer != nil {
		v.opts.HTMLRenderer.Clear()
	}
}

func (v *View) setSelectedFolder(folder *domainmail.FolderReference) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if folder == nil {
		v.selectedFolder = nil
		return
	}
	fCopy := *folder
	v.selectedFolder = &fCopy
}

func (v *View) currentSelectedFolder() *domainmail.FolderReference {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.selectedFolder == nil {
		return nil
	}
	fCopy := *v.selectedFolder
	return &fCopy
}

func (v *View) isClosed() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed
}

func (v *View) frameClock(c *ui.Context) components.LocalClock {
	if v.hasCustomClock {
		return v.clock
	}
	clock := components.ClockOf(c, time.Local)
	c.After(clock.UntilNextDay())
	return clock
}

func (v *View) captureServices(c *ui.Context) {
	svc := c.Services()
	v.mu.Lock()
	v.uiServices = svc
	v.servicesReady = true
	v.mu.Unlock()
}

func (v *View) flushUpdates() {
	v.mu.Lock()
	if len(v.pendingUpdates) == 0 {
		v.mu.Unlock()
		return
	}
	updates := v.pendingUpdates
	v.pendingUpdates = nil
	v.mu.Unlock()

	for _, fn := range updates {
		fn()
	}
}

func (v *View) postUI(fn func()) {
	wrapped := func() {
		if v.isClosed() {
			return
		}
		fn()
	}
	if v.opts.PostUI != nil {
		v.opts.PostUI(wrapped)
		return
	}
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
	v.pendingUpdates = append(v.pendingUpdates, wrapped)
	ready := v.servicesReady
	svc := v.uiServices
	v.mu.Unlock()
	if ready {
		svc.Invalidate()
	}
}

func (v *View) mailCaps() domainaccount.MailCapabilities {
	return v.account.Profile.Capabilities().Mail()
}

func (v *View) canReviewMailWritePermission() bool {
	return v.account.Profile.Capabilities().CanReviewWritePermission() && v.opts.RequestPermission != nil
}

func (v *View) requestMailWritePermission() {
	if v.opts.RequestPermission != nil {
		v.opts.RequestPermission(appaccount.PermissionMailReadWrite)
	}
}

func (v *View) requestSendPermission() {
	if v.opts.RequestPermission != nil {
		v.opts.RequestPermission(appaccount.PermissionSendMail)
	}
}

func (v *View) selectedMessageID() (domainshared.MessageID, bool) {
	switch v.detail.kind {
	case detailLoading, detailFailed:
		return v.detail.messageID, true
	case detailOpened:
		return v.detail.opened.Message().ID(), true
	default:
		return domainshared.MessageID{}, false
	}
}

func (v *View) selectedFolderName() string {
	if v.selectedFolder == nil {
		return "Mail"
	}
	return v.folderName(*v.selectedFolder)
}

func (v *View) folderName(ref domainmail.FolderReference) string {
	for _, f := range v.folders {
		if f.Reference() == ref {
			return f.DisplayName()
		}
	}
	return "Mail"
}

func (v *View) messageUpdateInProgress() bool {
	return v.messageUpdateActive || (v.composer != nil && v.composer.inFlight)
}

func (v *View) accountWriteAllowed(action domainaccount.MailAction) bool {
	return v.workflow != nil &&
		v.mailCaps().Supports(action) &&
		v.syncStatus == syncUpToDate &&
		!v.messageUpdateInProgress() &&
		v.writeRecovery == recoveryNone
}

func (v *View) mailWriteAllowed(action domainaccount.MailAction) bool {
	return v.accountWriteAllowed(action) && !v.folderWriteSyncReq
}

func (v *View) canUpdateMessageIn(folder domainmail.FolderReference, action domainaccount.MailAction) bool {
	return v.selectedFolder != nil &&
		*v.selectedFolder == folder &&
		v.mailWriteAllowed(action)
}

func (v *View) selectedMessageIsCached(id domainshared.MessageID) bool {
	if v.selectedFolder == nil {
		return false
	}
	for _, msg := range v.messages {
		if msg.ID() == id && msg.Folder() == *v.selectedFolder {
			return true
		}
	}
	return false
}

func (v *View) clearActionFeedback() {
	v.readStateFeedback = messageWriteStatus{}
	v.flagFeedback = messageWriteStatus{}
	v.classificationFeedback = messageWriteStatus{}
	v.categoryFeedback = messageWriteStatus{}
	v.junkFeedback = messageWriteStatus{}
	v.moveFeedback = messageWriteStatus{}
	v.copyFeedback = messageWriteStatus{}
	v.wellKnownFeedback = messageWriteStatus{}
	v.permanentFeedback = messageWriteStatus{}
	v.draftNotice = draftNotice{}
	// A picker opened on the old message list must not apply to the new one.
	v.categoryPicker = categoryPickerState{}
}
