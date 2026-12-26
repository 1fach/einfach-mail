package mail

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	messageListMinWidth     float32 = 288
	messageListDefaultWidth         = theme.ListWidth
	messageListMaxWidth     float32 = 480
	messageReaderMinWidth   float32 = 480
	splitHandleReserve      float32 = 16
)

type Options struct {
	Account           appaccount.ConnectedAccount
	Workflow          *appmail.MailWorkflow
	RequestPermission func(appaccount.PermissionRequest)
	PostUI            func(func())
	Clock             *components.LocalClock
	SkipInitialLoad   bool
	// InitialComposeTo opens a new message to this address once the first load
	// and sync have settled. It does nothing where the account cannot send.
	InitialComposeTo string
	// HTMLRenderer, when nil, leaves every HTML message in the text view.
	HTMLRenderer HTMLRenderer
	// SearchDebounce is the pause after the last keystroke. Zero means the
	// default.
	SearchDebounce time.Duration
	// RecoveryDelay is the pause after the last edit before the message being
	// written is kept in the cache. Zero means the default.
	RecoveryDelay time.Duration
	// Notifier, when nil, shows no desktop notifications.
	Notifier DesktopNotifier
	// NotificationMode is read at each notification, so a Settings change
	// applies at once. Nil means appmail.NotificationPrivate.
	NotificationMode func() appmail.NotificationDetail
	// AttachmentFiles, when nil, disables attachment file operations.
	AttachmentFiles AttachmentFiles
	// BuildSidebarToggle's button sits in the message list's header. Nil leaves
	// the header without one.
	BuildSidebarToggle func()
	// CloseDrawer closes the drawer that may hold the navigation, before an
	// action there opens something that takes the focus. Nil does nothing.
	CloseDrawer func()
	// Covered reports whether a dialog or drawer of the host covers the view in
	// its main window. Nil means never.
	Covered func() bool
	// SetUnread tells the workspace whether the Inbox holds unread mail. Nil
	// does nothing.
	SetUnread func(has bool)
	// PopoutHost, when nil, leaves the composer and the open message in the
	// main window, without Pop out.
	PopoutHost PopoutWindowHost
	// ModalTitleBar builds the main window's title bar again over a modal's
	// scrim, which starts below it. Nil means the window has none.
	ModalTitleBar func()
	// ModalShortcuts are the main window's shortcuts, which a modal there
	// passes on while it keeps the keyboard.
	ModalShortcuts []components.ModalShortcut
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
	detailClassificationCompleted
	detailFailed
)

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
	destinationLabel string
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

	attachState      attachmentListState
	attachments      []domainmail.Attachment
	attachErr        string
	attachSaveActive bool
	attachSaveID     string
	failure          readerFailure
	savedAttachments map[string]savedAttachmentInfo
}

type readerFailure struct {
	message string
	signIn  bool
	// A save from a separate attachment window has its own notice there.
	viewer PopoutWindow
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
	reader     *readerPane
	// persist keeps a failure in its inline notice, not a status toast: its
	// outcome may be unknown, or the user must sign in or review permissions.
	// announced is set once a result went to the status toast.
	persist   bool
	announced bool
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
	open bool
	name string
	// input is what the name field edits. It follows name.
	input       *ui.Signal[string]
	parentIndex int
	status      folderMutationKind
	errMessage  string
}

type folderRenameDialogState struct {
	open       bool
	folder     domainmail.FolderReference
	name       string
	input      *ui.Signal[string]
	status     folderMutationKind
	errMessage string
}

// folderDeleteDialogState is only a confirmation. The request's outcome appears
// in the folder feedback or the write recovery notice.
type folderDeleteDialogState struct {
	open   bool
	folder domainmail.FolderReference
	name   string
}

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

type View struct {
	// mainReader is the reading pane. It is never swapped. popped is the
	// reader window, nil when none is open. dialogPane is the pane whose window
	// shows the message dialogs while one is open.
	mainReader *readerPane
	popped     *readerPane
	dialogPane *readerPane
	// previewMismatches are the attachments whose bytes the viewer found not
	// to match their type, in either window. Saving one never offers Open….
	previewMismatches map[previewMismatchKey]bool

	// rev tells bindings that the state changed. committing counts the commits
	// on the stack. See commit.
	rev        components.Revision
	committing int

	// composerWindow is nil while the composer sits in the reading pane.
	// composerPopGen is the open message generation at pop-out: the pane shows
	// its placeholder until another message is opened.
	composerWindow   PopoutWindow
	onComposerDocked func()
	composerPopGen   uint64
	// dockRestore is the message a reader window docks back to once the folder
	// it belongs to has loaded, when the main window had moved to another.
	dockRestore *messageDetailState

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
	// syncDue is set by Show, and kept until the sync it owes starts.
	syncDue bool
	// hidden is set from Hide to Show. Only windows are left to act, so what
	// they open or move goes where the person can see it.
	hidden bool

	pendingSendLoaded bool
	pendingSend       *domainmail.PendingSend
	pendingSendErr    error

	// pendingDraft marks a save that may have created a draft. draftBusy covers
	// a draft read or recovery.
	pendingDraft    *domainmail.PendingDraftSave
	pendingDraftErr error
	draftNotice     draftNotice
	draftBusy       bool

	// recovery keeps the message being written in the cache.
	recovery recoveryState

	// signature is valid once signatureLoaded. A failed load settles as loaded
	// with the empty signature.
	signature       domainmail.Signature
	signatureLoaded bool

	listState           messageListState
	listErr             error
	listWidth           *ui.Signal[float32]
	compactPane         compactMailPane
	folderWriteSyncReq  bool
	writeRecovery       writeRecoveryReason
	openMessageGen      uint64
	messageUpdateActive bool
	// attachSavesInFlight counts the attachment save goroutines still running.
	// A reader window that closed or docked back mid-save does not end the
	// save, so the count is the view's, not a pane's. It tracks saves for a
	// live view, because postUI drops the decrement after Close.
	attachSavesInFlight int

	readStateFeedback      messageWriteStatus
	flagFeedback           messageWriteStatus
	classificationFeedback messageWriteStatus
	categoryFeedback       messageWriteStatus
	inboxTab               inboxTab
	inboxTabIndex          *ui.Signal[int]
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
	// folderFeedbackPersist keeps the folder notice inline: a sign-in problem,
	// a denied change or a folder list that needs a sync before the next write.
	folderFeedbackPersist bool
	messagePicker         messagePickerDialogState
	categoryPicker        categoryPickerState
	categories            []domainmail.MasterCategory
	categoriesNotice      categoriesNoticeKind
	contactSuggestions    []components.RecipientSuggestion
	contactsAccessDenied  bool
	composer              *composerState
	// pendingComposeTo waits for the first load and sync to settle.
	pendingComposeTo string

	folderFocus  components.FocusGroup[domainshared.FolderID]
	messageFocus components.FocusGroup[domainshared.MessageID]
	listFocus    components.FocusTarget
	newMailFocus components.FocusTarget
	backFocus    components.FocusTarget
	// messageFocusWanted's row is built by the list even when out of view.
	messageFocusWanted domainshared.MessageID
	// messageFocusAsked counts the requests, so that asking for the same row
	// again scrolls back to it.
	messageFocusAsked uint64

	toastShowing bool

	// unreadPublished is the Inbox unread state the workspace was last told.
	unreadPublished *bool
	pendingToast    *components.StatusToastSpec

	mu     sync.Mutex
	closed bool
	// results wait to run on the main thread. windows are where the view shows
	// now.
	results []func()
	windows []*attachedWindow
}

func NewView(opts Options) *View {
	clock := components.SystemClock()
	hasCustomClock := opts.Clock != nil
	if hasCustomClock {
		clock = *opts.Clock
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	mainReader := newReaderPane(opts.HTMLRenderer, false)
	v := &View{
		mainReader:         mainReader,
		dialogPane:         mainReader,
		opts:               opts,
		account:            opts.Account,
		workflow:           opts.Workflow,
		clock:              clock,
		hasCustomClock:     hasCustomClock,
		rootCtx:            rootCtx,
		rootCancel:         rootCancel,
		listWidth:          ui.NewSignal(messageListDefaultWidth),
		compactPane:        compactPaneList,
		listState:          listLoading,
		syncStatus:         syncLoadingCache,
		writeRecovery:      recoveryInitialSyncRequired,
		folderWriteSyncReq: true,
		inboxTabIndex:      ui.NewSignal(int(inboxTabFocused)),
	}
	v.search.input = ui.NewSignal("")
	v.folderCreate.input = ui.NewSignal("")
	v.folderRename.input = ui.NewSignal("")
	v.pendingComposeTo = opts.InitialComposeTo
	if opts.Workflow != nil {
		v.loadSignature()
		v.loadRecoveryOffer()
	}
	if opts.SkipInitialLoad || opts.Workflow == nil {
		v.syncStatus = syncIdle
		v.listState = listReady
		v.writeRecovery = recoveryNone
		v.folderWriteSyncReq = false
	} else {
		v.loadCacheAndSync()
	}
	v.openPendingComposeTo()
	return v
}

// FolderTitle is empty until a folder is selected.
func (v *View) FolderTitle() string {
	if v.selectedFolder == nil {
		return ""
	}
	return v.selectedFolderName()
}

// OwnsSidebarToggle reports that the list header builds the sidebar toggle, so
// the title bar leaves it out.
func (v *View) OwnsSidebarToggle() bool { return v.opts.BuildSidebarToggle != nil }

func (v *View) publishUnread() {
	if v.opts.SetUnread == nil {
		return
	}
	has := false
	for _, f := range v.folders {
		if kind, ok := f.Kind().Get(); ok && kind == domainmail.FolderKindInbox {
			if count, known := f.UnreadCount().Get(); known && count > 0 {
				has = true
			}
		}
	}
	if v.unreadPublished != nil && *v.unreadPublished == has {
		return
	}
	v.unreadPublished = &has
	v.opts.SetUnread(has)
}

// CanNavigateAway is false while a message or folder change, a draft read or
// recovery, an attachment save, or a composer operation is in flight.
func (v *View) CanNavigateAway() bool {
	if v.messageUpdateActive {
		return false
	}
	if v.draftBusy {
		return false
	}
	if v.attachSavesInFlight > 0 {
		return false
	}
	if v.composer != nil && v.composer.inFlight {
		return false
	}
	return true
}

// Hide is for a view the workspace keeps out of sight, while another destination
// shows. Nothing of it is built then, so it draws nothing and holds no web view.
// A search that waited on its pause waits for Show, and a sync, an open or a
// write that already runs carries on and commits to the state as usual. So do
// the windows the view opened, and the attachment viewer in one of them. What
// the user was writing, the folder and the open message stay.
func (v *View) Hide() {
	v.commit(func() {
		main := v.mainReader
		main.showText()
		if main.viewer.window == nil {
			main.viewer.close()
		}
		v.search.pause()
		v.syncDue = false
		v.hidden = true
		if cs := v.composer; cs != nil {
			// A return that no frame has served yet still owes its field.
			cs.hiddenFocus = cs.lastFocus
			if cs.refocus != fieldNone {
				cs.hiddenFocus = cs.refocus
			}
		}
	})
}

// Show is for the view that comes back after Hide, to its first screen. It syncs
// once, unless a sync runs, as a view made anew does. A search that waited
// starts, and the message being written takes the focus where it was. A new
// message to composeTo opens once the sync settles, unless one is open: the
// open one is shown, and the address is not applied.
func (v *View) Show(composeTo string) {
	v.commit(func() {
		v.hidden = false
		v.search.resume(v.runSearch)
		if cs := v.composer; cs != nil {
			if cs.open && v.composerWindow == nil {
				cs.refocus = cs.hiddenFocus
				if cs.refocus == fieldNone {
					cs.refocus = fieldElsewhere
				}
			}
			cs.hiddenFocus = fieldNone
		}
		v.pendingComposeTo = composeTo
		v.syncDue = true
		v.startDueSync()
		v.openPendingComposeTo()
	})
}

// startDueSync runs the sync a return owes. A message that is being fetched
// holds its folder, and a write holds the account, so the sync would be
// refused: it starts when they end.
func (v *View) startDueSync() {
	if v.syncDue && v.mainReader.detail.kind != detailLoading && !v.messageUpdateInProgress() {
		v.syncDue = false
		v.Refresh()
	}
}

// Close cancels background work and ignores later results.
func (v *View) Close() {
	v.flushRecovery()
	v.mu.Lock()
	v.closed = true
	v.results = nil
	v.mu.Unlock()

	v.commit(func() {
		v.pendingComposeTo = ""
		v.closePopouts()
		v.mainReader.viewer.close()
		v.syncGen++
		v.openMessageGen++
		main := v.mainReader
		main.openHTMLGen++
		main.openAttachGen++
		main.confirmOpenAttach = false
		main.confirmOpenAttachPath = ""
		main.clearRenderer()
		v.search.reset()
	})
	v.rootCancel()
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

// viewClock's function follows the change of day.
func (v *View) viewClock() func() components.LocalClock {
	if v.hasCustomClock {
		return components.Fixed(v.clock)
	}
	return components.ClockOf(time.Local)
}

func (v *View) mailCaps() domainaccount.MailCapabilities {
	return v.account.Profile.Capabilities().Mail()
}

// SetAccount gives the view the same account with the capabilities a permission
// review changed, so everything it holds stays open, the message being written
// included. A message that stopped for the missing send permission is ready to
// send again, and so is every notice that offered the review. A sync brings the
// lists up to date, unless the view is hidden, where Show does. An account with
// another identifier is not taken.
func (v *View) SetAccount(account appaccount.ConnectedAccount) {
	v.commit(func() {
		if v.isClosed() || account.Profile.ID() != v.account.Profile.ID() {
			return
		}
		v.account = account
		if cs := v.composer; cs != nil && cs.status == composerPermissionRequired {
			cs.status, cs.statusErr = composerEditing, nil
		}
		v.clearReviewOffers()
		if !v.hidden {
			v.syncDue = true
			v.startDueSync()
		}
	})
}

// clearReviewOffers drops the notices that say a change was denied and offer the
// permission review. A finished review answers them, and the account it ends
// with is the same as before, so nothing else would clear them. A change that is
// denied again sets its notice anew.
func (v *View) clearReviewOffers() {
	if v.folderFeedbackPerm {
		v.clearFolderFeedback()
	}
	for _, status := range v.writeStatuses() {
		if status.allowPerm {
			*status = messageWriteStatus{}
		}
	}
	if errors.Is(v.folderRead.err, appshared.ErrAccessDenied) {
		v.folderRead = folderReadState{}
	}
	if v.emptyFolder.notice.canReview {
		v.emptyFolder.notice = emptyDeletedNotice{}
	}
	if v.categoriesNotice == categoriesNoticeDenied {
		v.categoriesNotice = categoriesNoticeNone
	}
	if main := v.mainReader; main.detail.kind == detailClassificationCompleted && main.detail.completionPerm {
		main.reset(messageDetailState{kind: detailEmpty})
	}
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
	for _, st := range v.writeStatuses() {
		*st = messageWriteStatus{}
	}
	v.draftNotice = draftNotice{}
	// A picker opened on the old message list must not apply to the new one.
	v.categoryPicker = categoryPickerState{}
}
