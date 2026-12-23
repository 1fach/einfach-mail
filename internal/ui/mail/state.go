package mail

import (
	"context"
	"slices"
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
	// BuildSidebarToggle builds the button that hides or shows the sidebar. The
	// message list's header strip hosts it. Nil leaves the strip without one.
	BuildSidebarToggle func()
	// CloseDrawer closes the drawer that may hold the navigation, before an
	// action there opens something that takes the focus. Nil does nothing.
	CloseDrawer func()
	// Covered reports whether a dialog or drawer of the host covers the view in
	// its main window. Nil means never.
	Covered func() bool
	// SetUnread tells the workspace whether the Inbox holds unread mail, so the
	// app rail can show its quiet dot. Nil does nothing.
	SetUnread func(has bool)
	// PopoutHost opens the composer and the open message in windows of their
	// own. Nil leaves both in the main window, without Pop out.
	PopoutHost PopoutWindowHost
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
	// attachSignInMsg is the notice that stays until the message changes, for a
	// download refused because the account must sign in again.
	attachSignInMsg  string
	savedAttachments map[string]savedAttachmentInfo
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
	// persist keeps a failure in its inline notice: its outcome may be unknown or
	// it needs the user to sign in or review permissions, so it is not a status
	// toast. announced is set once a result went to the status toast.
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
	open   bool
	folder domainmail.FolderReference
	name   string
	// input is what the name field edits. It follows name.
	input      *ui.Signal[string]
	status     folderMutationKind
	errMessage string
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

// readerSurface is the state of one place that reads a message: the reading
// pane, or a pop-out reader window. The View points at the surface that is
// building or acting, so the reader code reads and writes it through the View
// and a popped-out reader keeps its own message, rendered HTML and link menu.
type readerSurface struct {
	detail messageDetailState
	// openHTMLGen and openAttachGen guard the results of HTML and attachment
	// work for the message the surface shows. confirmOpenAttach is the
	// confirmation of opening a saved attachment, and confirmOpenAttachPath
	// the file it would open.
	openHTMLGen           uint64
	openAttachGen         uint64
	confirmOpenAttach     bool
	confirmOpenAttachPath string
	// linksOpen is whether the Links menu shows. previewedLinks are the
	// destinations of the body links under the pointer and with the keyboard
	// focus, the last one reached last. Both end with the body they belong to.
	linksOpen      *ui.Signal[bool]
	previewedLinks []string
}

func newReaderSurface() readerSurface { return readerSurface{linksOpen: ui.NewSignal(false)} }

// View renders the Mail navigation sidebar, responsive list/reader panes,
// folder management dialogs, and composer, satisfying workspace.FeaturePane.
type View struct {
	*readerSurface
	// mainSurface is the surface of the reading pane.
	mainSurface *readerSurface

	// rev tells the bindings of every window that the state changed, and
	// committing how many commits are on the stack. See commit.
	rev        components.Revision
	committing int

	// composerWindow is the window the composer is popped out into, and nil
	// while it sits in the reading pane. composerPopGen is the open message
	// generation when it was popped out: the reading pane shows its
	// placeholder until another message is opened.
	composerWindow PopoutWindow
	composerPopGen uint64
	// popped is the reader window, and surface the surface that is building or
	// acting for it, nil for the reading pane. dialogSurface is the surface whose
	// window shows the open message dialogs, nil for the main window.
	popped        *poppedReaderState
	surface       *poppedReaderState
	dialogSurface *poppedReaderState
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
	listWidth           *ui.Signal[float32]
	compactPane         compactMailPane
	folderWriteSyncReq  bool
	writeRecovery       writeRecoveryReason
	openMessageGen      uint64
	messageUpdateActive bool

	readStateFeedback      messageWriteStatus
	flagFeedback           messageWriteStatus
	classificationFeedback messageWriteStatus
	categoryFeedback       messageWriteStatus
	inboxTab               inboxTab
	// inboxTabIndex is what the Inbox tabs edit. It follows inboxTab.
	inboxTabIndex       *ui.Signal[int]
	junkFeedback        messageWriteStatus
	moveFeedback        messageWriteStatus
	copyFeedback        messageWriteStatus
	wellKnownFeedback   messageWriteStatus
	permanentFeedback   messageWriteStatus
	permanentDelete     permanentDeleteState
	emptyDeleted        emptyDeletedState
	folderRead          folderReadState
	confirmFolderRead   bool
	folderCreate        folderCreateDialogState
	folderRename        folderRenameDialogState
	folderMove          folderMoveDialogState
	folderDelete        folderDeleteDialogState
	emptyFolder         emptyFolderState
	folderFeedbackMsg   string
	folderFeedbackAlert bool
	folderFeedbackPerm  bool
	// folderFeedbackPersist keeps the folder notice inline: a sign-in problem, a
	// denied change or a folder list that needs a sync before the next write.
	folderFeedbackPersist bool
	messagePicker         messagePickerDialogState
	categoryPicker        categoryPickerState
	categories            []domainmail.MasterCategory
	categoriesNotice      categoriesNoticeKind
	contactSuggestions    []components.RecipientSuggestion
	contactsAccessDenied  bool
	composer              *composerState

	folderFocus  components.FocusGroup[domainshared.FolderID]
	messageFocus components.FocusGroup[domainshared.MessageID]
	listFocus    components.FocusTarget
	newMailFocus components.FocusTarget
	backFocus    components.FocusTarget
	// messageFocusWanted is the message whose row was last asked to take the
	// focus. The list builds that row even out of view.
	messageFocusWanted domainshared.MessageID
	// messageFocusAsked counts the requests, so that asking for the same row
	// again scrolls back to it.
	messageFocusAsked uint64

	// toastShowing is whether a status toast is on screen.
	toastShowing bool

	// unreadPublished is the Inbox unread state the workspace was last told.
	unreadPublished *bool
	// pendingToast is the status toast the main window shows next.
	pendingToast *components.StatusToastSpec

	mu     sync.Mutex
	closed bool
	// results are the background results that wait to run on the main thread, and
	// windows where the view shows now.
	results []func()
	windows []*attachedWindow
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
	mainSurface := newReaderSurface()
	v := &View{
		readerSurface:      &mainSurface,
		mainSurface:        &mainSurface,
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

// FolderTitle names the open folder, for the window title while the sidebar
// that would show it is hidden. It is empty until a folder is selected.
func (v *View) FolderTitle() string {
	if v.selectedFolder == nil {
		return ""
	}
	return v.selectedFolderName()
}

// OwnsSidebarToggle reports that the message list's header strip builds the
// sidebar toggle, so the title bar leaves it out.
func (v *View) OwnsSidebarToggle() bool { return v.opts.BuildSidebarToggle != nil }

// publishUnread tells the workspace whether the Inbox holds unread mail. It
// reports a change only, so an unchanged Inbox costs nothing.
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

// CanNavigateAway reports whether leaving the Mail view is safe right now.
// It returns false while any message/folder mutation, draft read/recovery, or composer operation is in flight.
func (v *View) CanNavigateAway() bool {
	if v.messageUpdateActive {
		return false
	}
	if v.draftBusy {
		return false
	}
	if v.detail.attachSaveActive || (v.popped != nil && v.popped.detail.attachSaveActive) {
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
	v.results = nil
	v.mu.Unlock()

	v.commit(func() {
		// No pop-out window, and none of the message it holds, outlives the view.
		v.closePopouts()
		v.syncGen++
		v.openMessageGen++
		v.openHTMLGen++
		v.openAttachGen++
		v.confirmOpenAttach = false
		v.confirmOpenAttachPath = ""
		v.clearHTMLRenderer()
		v.search.reset()
	})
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
	v.forgetLinks()
	v.detail = next
}

// forgetLinks closes the Links menu and drops the link preview, for a body that
// goes away.
func (v *View) forgetLinks() {
	v.previewedLinks = nil
	v.linksOpen.Set(false)
}

// previewedLink is the destination the reading pane names, or "".
func (v *View) previewedLink() string {
	if len(v.previewedLinks) == 0 {
		return ""
	}
	return v.previewedLinks[len(v.previewedLinks)-1]
}

func (v *View) stopPreviewing(href string) {
	if i := slices.Index(v.previewedLinks, href); i >= 0 {
		v.previewedLinks = slices.Delete(v.previewedLinks, i, i+1)
	}
}

func (v *View) clearHTMLRenderer() {
	if renderer := v.htmlRenderer(); renderer != nil {
		renderer.Clear()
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

// viewClock is the clock of the view being built, to read in bindings. It
// follows the change of day.
func (v *View) viewClock() func() components.LocalClock {
	if v.hasCustomClock {
		return components.Fixed(v.clock)
	}
	return components.ClockOf(time.Local)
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
