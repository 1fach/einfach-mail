package mail

import (
	"context"
	"errors"
	"strings"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

type folderSnapshot struct {
	messages           []domainmail.Message
	syncState          *appmail.SyncState
	folderWriteSyncReq bool
}

type mailSnapshot struct {
	folders            []domainmail.Folder
	selectedFolder     *domainmail.FolderReference
	messages           []domainmail.Message
	syncState          *appmail.SyncState
	folderWriteSyncReq bool
	pendingSend        *domainmail.PendingSend
	pendingSendErr     error
	// pendingDraft is the unresolved draft creation marker; pendingDraftErr is
	// why it could not be read.
	pendingDraft    *domainmail.PendingDraftCreation
	pendingDraftErr error
	// categories is the cached category catalog, valid when categoriesLoaded.
	categories       []domainmail.MasterCategory
	categoriesLoaded bool
	// contacts are the cached contacts, valid when contactsLoaded.
	contacts       []domainmail.Contact
	contactsLoaded bool
}

func (v *View) loadCacheAndSync() {
	if v.workflow == nil || v.syncTaskActive {
		return
	}
	v.syncGen++
	gen := v.syncGen
	v.syncTaskActive = true
	v.syncStatus = syncLoadingCache
	v.syncErr = nil
	v.listState = listLoading
	v.listErr = nil
	workflow := v.workflow
	ctx := v.rootCtx

	go func() {
		initial, err := loadMailSnapshot(ctx, workflow, nil)
		if err != nil {
			v.postUI(func() {
				if gen != v.syncGen {
					return
				}
				v.syncTaskActive = false
				v.syncStatus = syncFailed
				v.syncErr = err
				v.listState = listFailed
				v.listErr = err
			})
			return
		}
		v.postUI(func() {
			if gen != v.syncGen {
				return
			}
			v.applySnapshot(initial)
			v.syncStatus = syncSyncing
		})
		v.runSynchronization(ctx, gen, workflow)
	}()
}

// Refresh starts an account-wide mail synchronization if no sync or write is active.
func (v *View) Refresh() {
	if v.workflow == nil || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	workflow := v.workflow
	ctx := v.rootCtx
	var gen uint64
	v.commit(func() {
		v.syncGen++
		gen = v.syncGen
		v.syncTaskActive = true
		v.syncStatus = syncSyncing
		v.syncErr = nil
	})

	go func() {
		v.runSynchronization(ctx, gen, workflow)
	}()
}

func (v *View) runSynchronization(ctx context.Context, gen uint64, workflow *appmail.MailWorkflow) {
	report, syncErr := workflow.SynchronizeAccount(ctx, time.Now(), func(progress appmail.SyncProgress) {
		if progress == appmail.SyncRebuilding {
			v.postUI(func() {
				if gen != v.syncGen {
					return
				}
				v.syncStatus = syncRebuilding
			})
		}
	})

	pref := v.currentSelectedFolder()
	snapshot, snapErr := loadMailSnapshot(ctx, workflow, pref)
	v.postUI(func() {
		if gen != v.syncGen {
			return
		}
		v.syncTaskActive = false
		v.notifyNewMail(report)
		v.applyCategoriesReport(report, syncErr)
		v.applyContactsReport(report, syncErr, snapshot)
		reopenID := v.finishSync(gen, syncErr, snapshot, snapErr, pref)
		if reopenID != nil {
			v.openMessage(*reopenID)
		}
	})
}

// notifyTimeout bounds one desktop notification attempt.
const notifyTimeout = 5 * time.Second

// notifyNewMail shows a desktop notification for the Inbox mail a sync
// reported, in the mode the user has set now. The notifier runs off the UI
// thread, and its failure is dropped: a notification the desktop cannot show
// is not a mail problem. It also covers a failed sync that committed Inbox
// mail before it failed.
func (v *View) notifyNewMail(report appmail.SyncReport) {
	if len(report.NewInboxMessages) == 0 || v.opts.Notifier == nil {
		return
	}
	mode := appmail.NotificationPrivate
	if v.opts.NotificationMode != nil {
		mode = v.opts.NotificationMode()
	}
	notification, ok := appmail.BuildNewMailNotification(v.account.Profile.ID(), mode, report.NewInboxMessages)
	if !ok {
		return
	}
	notifier, parent := v.opts.Notifier, v.rootCtx
	go func() {
		ctx, cancel := context.WithTimeout(parent, notifyTimeout)
		defer cancel()
		_ = notifier.Notify(ctx, notification)
	}()
}

func (v *View) finishSync(
	gen uint64,
	syncErr error,
	snapshot mailSnapshot,
	snapErr error,
	requestedFolder *domainmail.FolderReference,
) *domainshared.MessageID {
	fullSyncSucceeded := syncErr == nil
	syncReconciled := fullSyncSucceeded && snapErr == nil
	switch {
	case snapErr != nil:
		v.syncStatus = syncFailed
		v.syncErr = snapErr
	case syncErr != nil:
		v.syncStatus = syncFailed
		v.syncErr = syncErr
	default:
		v.syncStatus = syncUpToDate
		v.syncErr = nil
	}

	var reopenID *domainshared.MessageID
	if snapErr == nil && foldersEqual(v.selectedFolder, requestedFolder) {
		if selectedID, ok := v.selectedMessageID(); ok {
			for _, msg := range snapshot.messages {
				if msg.ID() == selectedID {
					idCopy := selectedID
					reopenID = &idCopy
					break
				}
			}
		}
		v.applySnapshot(snapshot)
		if reopenID != nil {
			v.resetDetail(messageDetailState{kind: detailLoading, messageID: *reopenID})
		}
	}

	if syncReconciled {
		v.writeRecovery = recoveryNone
		v.reconcilePermanentDelete()
		v.retireEmptyDeletedNotice(gen)
		v.retireEmptyFolderNotice(gen)
		v.moveFeedback = messageWriteStatus{}
		v.wellKnownFeedback = messageWriteStatus{}
		v.junkFeedback = messageWriteStatus{}
		v.classificationFeedback = messageWriteStatus{}
		v.categoryFeedback = messageWriteStatus{}
		if v.folderRead.kind == writeConfirmed && !v.folderRead.isAlert && gen > v.folderRead.syncGen {
			v.folderRead = folderReadState{}
		}
	}
	if fullSyncSucceeded && v.folderMove.needsSync {
		v.folderMove.needsSync = false
		if v.folderMove.status == folderMutStaleHierarchy {
			v.folderMove.status = folderMutIdle
		}
	}
	return reopenID
}

func (v *View) applySnapshot(s mailSnapshot) {
	folderChanged := v.selectedFolder == nil || s.selectedFolder == nil || *v.selectedFolder != *s.selectedFolder
	v.folders = s.folders
	v.setSelectedFolder(s.selectedFolder)
	v.messages = s.messages
	v.syncState = s.syncState
	v.folderWriteSyncReq = s.folderWriteSyncReq
	v.pendingSendLoaded = true
	v.pendingSend = s.pendingSend
	v.pendingSendErr = s.pendingSendErr
	v.applyPendingDraft(s.pendingDraft, s.pendingDraftErr)
	if s.categoriesLoaded {
		v.categories = s.categories
	}
	if s.contactsLoaded {
		v.setContacts(s.contacts)
	}
	v.listState = listReady
	v.listErr = nil
	v.openMessageGen++
	v.resetDetail(messageDetailState{kind: detailEmpty})
	v.clearActionFeedback()
	v.refreshSearch(folderChanged)
}

func (v *View) selectFolder(folder domainmail.FolderReference) {
	if v.messageUpdateInProgress() || v.workflow == nil {
		return
	}
	v.compactPane = compactPaneList
	if v.selectedFolder != nil && *v.selectedFolder == folder {
		return
	}
	v.dockRestore = nil
	v.moveFeedback = messageWriteStatus{}
	v.wellKnownFeedback = messageWriteStatus{}
	v.inboxTab = inboxTabFocused
	v.clearActionFeedback()
	if kept := v.permanentDelete.kept; kept != nil && kept.folder == folder {
		v.permanentDelete.kept = nil
	}
	v.clearSearch()
	fCopy := folder
	v.setSelectedFolder(&fCopy)
	v.folderWriteSyncReq = true
	v.syncState = nil
	v.listState = listLoading
	v.listErr = nil
	v.messages = nil
	v.openMessageGen++
	v.resetDetail(messageDetailState{kind: detailEmpty})

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		snap, err := loadFolderSnapshot(ctx, workflow, folder)
		v.postUI(func() {
			if v.selectedFolder == nil || *v.selectedFolder != folder {
				return
			}
			restore := v.dockRestore
			v.dockRestore = nil
			if err != nil {
				v.listState = listFailed
				v.listErr = err
				return
			}
			v.messages = snap.messages
			v.syncState = snap.syncState
			v.folderWriteSyncReq = snap.folderWriteSyncReq
			v.listState = listReady
			v.listErr = nil
			next := messageDetailState{kind: detailEmpty}
			if restore != nil {
				next = *restore
			}
			v.resetDetail(next)
		})
	}()
}

func loadMailSnapshot(
	ctx context.Context,
	workflow *appmail.MailWorkflow,
	preferred *domainmail.FolderReference,
) (mailSnapshot, error) {
	folders, err := workflow.ListCachedFolders(ctx)
	if err != nil {
		return mailSnapshot{}, err
	}
	var pendingPtr *domainmail.PendingSend
	pending, found, pendingErr := workflow.LoadPendingSend(ctx)
	if pendingErr == nil && found {
		pCopy := pending
		pendingPtr = &pCopy
	}

	pendingDraftPtr, pendingDraftErr := loadPendingDraft(ctx, workflow)

	// The catalog only colors chips, so a cache read that fails keeps the
	// catalog already on screen instead of failing the snapshot.
	categories, categoriesErr := workflow.ListMasterCategories(ctx)
	// Contacts only suggest recipients, so they are treated the same way.
	contacts, contactsErr := workflow.ListContacts(ctx)

	snapshot := mailSnapshot{
		folders:          folders,
		pendingSend:      pendingPtr,
		pendingSendErr:   pendingErr,
		pendingDraft:     pendingDraftPtr,
		pendingDraftErr:  pendingDraftErr,
		categories:       categories,
		categoriesLoaded: categoriesErr == nil,
		contacts:         contacts,
		contactsLoaded:   contactsErr == nil,
	}
	selected := resolveSelectedFolder(folders, preferred)
	if selected == nil {
		return snapshot, nil
	}
	folder, err := loadFolderSnapshot(ctx, workflow, *selected)
	if err != nil {
		return mailSnapshot{}, err
	}
	snapshot.selectedFolder = selected
	snapshot.messages = folder.messages
	snapshot.syncState = folder.syncState
	snapshot.folderWriteSyncReq = folder.folderWriteSyncReq
	return snapshot, nil
}

func loadFolderSnapshot(
	ctx context.Context,
	workflow *appmail.MailWorkflow,
	folder domainmail.FolderReference,
) (folderSnapshot, error) {
	messages, err := workflow.ListCachedMessages(ctx, folder)
	if err != nil {
		return folderSnapshot{}, err
	}
	state, found, err := workflow.CachedSyncState(ctx, folder)
	if err != nil {
		return folderSnapshot{}, err
	}
	var statePtr *appmail.SyncState
	if found {
		statePtr = &state
	}
	writeReq, err := workflow.FolderWriteSyncRequired(ctx, folder)
	if err != nil {
		return folderSnapshot{}, err
	}
	return folderSnapshot{
		messages:           messages,
		syncState:          statePtr,
		folderWriteSyncReq: writeReq,
	}, nil
}

func resolveSelectedFolder(folders []domainmail.Folder, preferred *domainmail.FolderReference) *domainmail.FolderReference {
	if preferred != nil {
		for _, f := range folders {
			if f.Reference() == *preferred {
				ref := f.Reference()
				return &ref
			}
		}
	}
	for _, f := range folders {
		if k, ok := f.Kind().Get(); ok && k == domainmail.FolderKindInbox {
			ref := f.Reference()
			return &ref
		}
	}
	for _, f := range folders {
		if strings.EqualFold(f.DisplayName(), "inbox") {
			ref := f.Reference()
			return &ref
		}
	}
	if len(folders) > 0 {
		ref := folders[0].Reference()
		return &ref
	}
	return nil
}

func foldersEqual(a, b *domainmail.FolderReference) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (v *View) syncStatusText(now time.Time) string {
	switch v.syncStatus {
	case syncIdle:
		return "Mail is ready to sync"
	case syncLoadingCache:
		return "Opening encrypted cache…"
	case syncSyncing:
		prefix := "Syncing"
		if v.syncState != nil && v.syncState.IsRebuilding() {
			prefix = "Rebuilding mail"
		}
		return v.syncAgeText(prefix, now)
	case syncRebuilding:
		return v.syncAgeText("Rebuilding mail", now)
	case syncUpToDate:
		return v.syncAgeText("Up to date", now)
	case syncFailed:
		return "Sync failed"
	default:
		return ""
	}
}

// syncFailureMessage is the full text of the sync failure notice: the failure,
// how old the cached mail is, and what the account cannot do until a sync
// succeeds.
func (v *View) syncFailureMessage(now time.Time) string {
	msg := mailErrorMessage(v.syncErr)
	if v.syncState != nil {
		if lastSync, ok := v.syncState.LastSynchronizedAt().Get(); ok {
			msg += " Cached mail from " + components.RelativeAge(now, lastSync) + "."
		}
		if v.syncState.IsRebuilding() && !errors.Is(v.syncErr, appshared.ErrRepeatedDeltaReset) {
			msg += " The saved mail rebuild is incomplete. Choose Sync to resume it."
		}
	}
	if actions := syncGatedActions(v.mailCaps()); actions != "" {
		return msg + " Sync mail before " + actions + "."
	}
	return msg + " Mail needs a successful sync. Sync mail retries it."
}

// syncFailureNotice says a sync failed, above the panes it affects, with the
// action that retries it.
func (v *View) syncFailureNotice(now time.Time) (components.InfoBarSpec, bool) {
	if v.syncStatus != syncFailed {
		return components.InfoBarSpec{}, false
	}
	msg := v.syncFailureMessage(now)
	spec := components.InfoBarSpec{
		ID:              "mail-sync-failure",
		Tone:            theme.ToneWarning,
		Message:         msg,
		Alert:           true,
		AccessibleLabel: msg,
	}
	v.addSyncAction(&spec)
	return spec, true
}

// addSyncAction adds the Sync mail action when a sync can start, as the header
// Sync button is enabled.
func (v *View) addSyncAction(spec *components.InfoBarSpec) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return
	}
	spec.ActionLabel = "Sync mail"
	spec.OnAction = v.Refresh
}

func (v *View) syncAgeText(prefix string, now time.Time) string {
	if v.syncState != nil {
		if lastSync, ok := v.syncState.LastSynchronizedAt().Get(); ok {
			return prefix + " · " + components.RelativeAge(now, lastSync)
		}
	}
	return prefix
}
