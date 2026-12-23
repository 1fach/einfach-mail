package mail

import (
	"errors"
	"fmt"
	"sort"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

var pinnedFolderOrder = []domainmail.FolderKind{
	domainmail.FolderKindInbox,
	domainmail.FolderKindDrafts,
	domainmail.FolderKindSentItems,
	domainmail.FolderKindArchive,
	domainmail.FolderKindJunkEmail,
	domainmail.FolderKindDeletedItems,
}

type folderNode struct {
	folder domainmail.Folder
	depth  int
}

func pinnedFolderRank(kind domainshared.Option[domainmail.FolderKind]) int {
	k, ok := kind.Get()
	if !ok {
		return len(pinnedFolderOrder)
	}
	for i, pinned := range pinnedFolderOrder {
		if k == pinned {
			return i
		}
	}
	return len(pinnedFolderOrder)
}

func orderedFolderTree(folders []domainmail.Folder) []folderNode {
	if len(folders) == 0 {
		return nil
	}
	byID := make(map[domainshared.FolderID]int, len(folders))
	for i, f := range folders {
		byID[f.Reference().FolderID()] = i
	}
	children := make(map[domainshared.FolderID][]int)
	var roots []int
	for i, f := range folders {
		parent, hasParent := f.Parent().Get()
		if !hasParent {
			roots = append(roots, i)
			continue
		}
		if _, exists := byID[parent.FolderID()]; !exists {
			roots = append(roots, i)
			continue
		}
		children[parent.FolderID()] = append(children[parent.FolderID()], i)
	}

	sortIndices := func(indices []int) {
		sort.SliceStable(indices, func(a, b int) bool {
			return pinnedFolderRank(folders[indices[a]].Kind()) <
				pinnedFolderRank(folders[indices[b]].Kind())
		})
	}
	sortIndices(roots)
	for parentID, ch := range children {
		sortIndices(ch)
		children[parentID] = ch
	}

	result := make([]folderNode, 0, len(folders))
	visited := make(map[domainshared.FolderID]bool, len(folders))
	var walk func(idx, depth int)
	walk = func(idx, depth int) {
		f := folders[idx]
		id := f.Reference().FolderID()
		if visited[id] {
			return
		}
		visited[id] = true
		result = append(result, folderNode{folder: f, depth: depth})
		for _, childIdx := range children[id] {
			walk(childIdx, depth+1)
		}
	}
	for _, rootIdx := range roots {
		walk(rootIdx, 0)
	}
	for i, f := range folders {
		if !visited[f.Reference().FolderID()] {
			walk(i, 0)
		}
	}
	return result
}

// BuildNavigation renders the Mail folder tree, primary compose action, and
// folder management controls for the active navigation mode.
func (v *View) BuildNavigation(mode components.NavigationMode) {
	v.captureServices()
	v.flushUpdates()

	if mode == components.NavRail {
		v.buildRailNavigation()
		return
	}
	v.buildExpandedNavigation()
}

func (v *View) buildRailNavigation() {
	ui.Column().Key("mail-rail-navigation").Style(style.Grow(1), style.Padding(theme.SpaceS, 0, theme.SpaceS, 0), style.Gap(theme.SpaceS)).Children(func() {
		if v.mailCaps().Supports(domainaccount.MailActionSend) {
			label := v.newMailLabel()
			components.PaneAction(components.PaneActionSpec{
				ID:       "new-mail-message",
				Label:    label,
				Icon:     icons.Compose,
				IconOnly: true,
				Disabled: v.syncStatus.isActive(),
				Focus:    &v.newMailFocus,
				OnClick:  v.openNewComposer,
			})
		}
		ui.Spacer()
	})
}

func (v *View) buildExpandedNavigation() {
	p := theme.Of()
	ui.Column().Key("mail-folder-navigation").
		Style(style.Grow(1), style.MinHeight(0), style.Padding(theme.SpaceS), style.Gap(theme.SpaceM)).
		Children(func() {
			if v.mailCaps().Supports(domainaccount.MailActionSend) {
				components.PaneAction(components.PaneActionSpec{
					ID:       "new-mail-message",
					Label:    v.newMailLabel(),
					Icon:     icons.Compose,
					Disabled: v.syncStatus.isActive(),
					Focus:    &v.newMailFocus,
					OnClick:  v.openNewComposer,
				})
			}
			if v.mailCaps().Supports(domainaccount.MailActionCreateFolder) {
				v.buildCreateFolderButton()
			}
			v.buildFolderListSection(p)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if v.mailCaps().IsReadOnly() && v.canReviewMailWritePermission() {
				ui.Button("Review mail permissions…").Key("mail-review-permissions-nav").
					OnClick(v.requestMailWritePermission)
			}
		})
}

func (v *View) newMailLabel() string {
	if v.pendingSend != nil {
		return "Resolve send"
	}
	return "New mail"
}

func (v *View) buildCreateFolderButton() {
	loading := v.folderCreate.status == folderMutPending
	label := "New folder…"
	if loading {
		label = "Creating folder…"
	}
	disabled := loading || !v.accountWriteAllowed(domainaccount.MailActionCreateFolder)
	btn := ui.Button(label).Key("mail-folder-create").
		Disabled(disabled).
		OnClick(v.openFolderCreateDialog)
	if disabled && !loading {
		btn.Tooltip(v.folderWriteUnavailableReason())
	}
}

func (v *View) folderWriteUnavailableReason() string {
	if v.messageUpdateInProgress() {
		return "Wait for the current mail update to finish."
	}
	if v.writeRecovery != recoveryNone || v.syncStatus != syncUpToDate {
		return "Sync mail before managing folders."
	}
	return "Folder changes are unavailable."
}

func (v *View) buildFolderListSection(p theme.Palette) {
	ui.Column().Key("mail-folders").
		Role(ui.RoleGroup).
		Label("Mail folders").
		Style(style.Grow(1), style.MinHeight(0), style.Gap(theme.SpaceXS)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Folders").
				Style(style.FontSize(theme.Caption()), style.FontWeight(style.Bold), style.TextColor(p.TextMuted), style.Padding(0, theme.SpaceS, 0, theme.SpaceS))
			ui.ScrollView().Key("mail-folder-scroll").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Key("mail-folder-list").Style(style.Gap(theme.SpaceXXS)).Children(func() {
					nodes := orderedFolderTree(v.folders)
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if len(nodes) == 0 {
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(v.emptyFoldersStatusText()).
							Role(ui.RoleStatus).
							Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted), style.Padding(theme.SpaceS, theme.SpaceM))
						return
					}
					for _, node := range nodes {
						v.buildFolderRow(node)
					}
				})
			})
		})
}

func (v *View) emptyFoldersStatusText() string {
	switch v.syncStatus {
	case syncLoadingCache, syncSyncing, syncRebuilding:
		return "Loading folders…"
	case syncFailed:
		return "Folders unavailable."
	default:
		return "No visible folders."
	}
}

func (v *View) buildFolderRow(node folderNode) {
	folder := node.folder
	ref := folder.Reference()
	idStr := ref.FolderID().Value()
	selected := v.selectedFolder != nil && *v.selectedFolder == ref
	unread := 0
	if count, ok := folder.UnreadCount().Get(); ok {
		unread = int(count)
	}
	unavailable := ""
	if v.messageUpdateInProgress() {
		unavailable = "Wait for the current mail update to finish."
	}

	actions := v.folderMenuActions(folder)
	p := theme.Of()

	row := ui.Row().Key("folder-row-"+idStr).Style(style.Align(style.Center), style.Gap(theme.SpaceXXS))
	if node.depth > 0 {
		// TODO(mygo 1.0): .PaddingLeft is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		row.PaddingLeft(float32(node.depth) * theme.SpaceM)
	}
	row.Children(func() {
		item := components.NavItem(components.NavItemSpec{
			ID:          "folder-" + idStr,
			Label:       folder.DisplayName(),
			Icon:        iconForFolder(folder.Kind()),
			IconColor:   folderHue(p, folder.Kind()),
			Destination: true,
			Selected:    selected,
			UnreadCount: unread,
			Unavailable: unavailable,
			Focus:       v.folderFocus.Handle(ref.FolderID()),
			OnClick:     func() { v.selectFolder(ref) },
		})
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Grow is an attribute now: put s.Grow(…) in the element's Style, given a signal or a function of the state
		item.Grow(1).MinWidth(0)

		if actions.any() {
			v.buildFolderOptionsButton(folder, actions)
		}
	})
	if actions.any() {
		// The menu's commands that act on the folder on screen need it picked,
		// so the right-click menu picks the folder as it opens, then lists the
		// same items as Options.
		row.PopoverMenu(func(m *ui.Menu) { v.buildPickingFolderMenu(m, folder, actions) }, components.GlassMenuOptions())
	}
}

// folderHue is the folder's icon color: a built-in folder has its own hue and a
// custom folder the neutral one.
func folderHue(p theme.Palette, kind domainshared.Option[domainmail.FolderKind]) style.Color {
	k, ok := kind.Get()
	if !ok {
		return p.Folder.Custom
	}
	switch k {
	case domainmail.FolderKindInbox:
		return p.Folder.Inbox
	case domainmail.FolderKindDrafts:
		return p.Folder.Drafts
	case domainmail.FolderKindSentItems:
		return p.Folder.Sent
	case domainmail.FolderKindArchive:
		return p.Folder.Archive
	case domainmail.FolderKindJunkEmail:
		return p.Folder.Junk
	case domainmail.FolderKindDeletedItems:
		return p.Folder.Deleted
	default:
		return p.Folder.Custom
	}
}

// folderMenuActions is what a folder's Options menu offers. The account's
// capabilities and the folder's role decide it: built-in folders keep their
// names and places and cannot be deleted, a folder inside Deleted Items is
// already deleted, and Deleted Items is emptied by its own command.
type folderMenuActions struct {
	rename, move, empty, emptyDeleted, markRead, delete bool
}

func (a folderMenuActions) any() bool {
	return a.rename || a.move || a.empty || a.emptyDeleted || a.markRead || a.delete
}

func (v *View) folderMenuActions(folder domainmail.Folder) folderMenuActions {
	caps := v.mailCaps()
	kind, wellKnown := folder.Kind().Get()
	return folderMenuActions{
		rename:       !wellKnown && caps.Supports(domainaccount.MailActionRenameFolder),
		move:         !wellKnown && caps.Supports(domainaccount.MailActionMoveFolder),
		empty:        kind != domainmail.FolderKindDeletedItems && caps.Supports(domainaccount.MailActionEmptyFolder),
		emptyDeleted: wellKnown && kind == domainmail.FolderKindDeletedItems && caps.Supports(domainaccount.MailActionEmptyDeletedItems),
		markRead:     caps.Supports(domainaccount.MailActionMarkFolderRead),
		delete:       !wellKnown && !v.folderInsideDeletedItems(folder) && caps.Supports(domainaccount.MailActionDeleteFolder),
	}
}

// folderInsideDeletedItems reports whether an ancestor of folder is Deleted
// Items. The walk is bounded so a cycle in a damaged cache cannot loop.
func (v *View) folderInsideDeletedItems(folder domainmail.Folder) bool {
	current := folder
	for range len(v.folders) {
		parent, ok := current.Parent().Get()
		if !ok {
			return false
		}
		next, found := v.folderByReference(parent)
		if !found {
			return false
		}
		if kind, ok := next.Kind().Get(); ok && kind == domainmail.FolderKindDeletedItems {
			return true
		}
		current = next
	}
	return false
}

func (v *View) folderByReference(ref domainmail.FolderReference) (domainmail.Folder, bool) {
	for _, f := range v.folders {
		if f.Reference() == ref {
			return f, true
		}
	}
	return domainmail.Folder{}, false
}

// emptyFolderAllowed reports whether a folder may be emptied now. Deleted Items
// takes the moved messages and keeps its write marker until a sync lists them,
// so another empty waits for that sync, as does an empty on the folder the
// list shows while it holds an unreconciled write. An empty that moved nothing
// leaves no marker behind, so it does not block a retry.
func (v *View) emptyFolderAllowed(folder domainmail.FolderReference) bool {
	if !v.accountWriteAllowed(domainaccount.MailActionEmptyFolder) {
		return false
	}
	if v.emptyFolder.notice.kind == writeConfirmedNeedsSync {
		return false
	}
	if v.selectedFolder == nil || !v.folderWriteSyncReq {
		return true
	}
	return *v.selectedFolder != folder && !v.selectedFolderIsDeletedItems()
}

// folderMenuState says which items of a folder's menu can run now.
type folderMenuState struct {
	rename, move, empty, emptyDeleted, markRead, delete bool
}

func (s folderMenuState) any() bool {
	return s.rename || s.move || s.empty || s.emptyDeleted || s.markRead || s.delete
}

// folderMenuState gates each item the folder offers by the account's write
// safety. Mark all as read and Empty Deleted Items act on the folder on screen,
// so they wait until the folder is picked; picked treats it as picked already.
func (v *View) folderMenuState(folder domainmail.Folder, actions folderMenuActions, picked bool) folderMenuState {
	ref := folder.Reference()
	onScreen := picked || (v.selectedFolder != nil && *v.selectedFolder == ref)
	return folderMenuState{
		rename:       actions.rename && v.accountWriteAllowed(domainaccount.MailActionRenameFolder),
		move:         actions.move && !v.folderMove.needsSync && v.accountWriteAllowed(domainaccount.MailActionMoveFolder),
		empty:        actions.empty && v.emptyFolderAllowed(ref),
		emptyDeleted: actions.emptyDeleted && onScreen && v.emptyDeletedAllowed(),
		markRead: actions.markRead && onScreen && !v.folderReadPending() &&
			v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead),
		delete: actions.delete && v.accountWriteAllowed(domainaccount.MailActionDeleteFolder),
	}
}

func (v *View) buildFolderOptionsButton(folder domainmail.Folder, actions folderMenuActions) {
	idStr := folder.Reference().FolderID().Value()
	// The button is disabled while no item could run, but a folder that is
	// not on screen still opens its menu, which picks the folder as it opens.
	disabled := v.messageUpdateInProgress() || !v.folderMenuState(folder, actions, true).any()
	btn := ui.Button("").Key("mail-folder-options-" + idStr).
		Label("Options for " + folder.DisplayName()).
		Tooltip("Options for " + folder.DisplayName()).
		Disabled(disabled).
		Style(style.Padding(0, theme.SpaceXS, 0, theme.SpaceXS)).
		Children(func() {
			ui.Icon(icons.More).Style(style.FontSize(theme.Body()))
		})
	if disabled {
		return
	}
	btn.PopoverMenuButton(func(m *ui.Menu) { v.buildPickingFolderMenu(m, folder, actions) }, components.GlassMenuButtonOptions())
}

// buildPickingFolderMenu picks the folder as its menu opens, the right-click
// menu's and the Options button's alike, because Mark all as read and Empty
// Deleted Items act on the folder on screen. Picking is a no-op while a mail
// update runs, and the items then wait, with the reason, as they always do.
func (v *View) buildPickingFolderMenu(m *ui.Menu, folder domainmail.Folder, actions folderMenuActions) {
	if ref := folder.Reference(); v.selectedFolder == nil || *v.selectedFolder != ref {
		v.selectFolder(ref)
	}
	v.buildFolderMenu(m, folder, actions)
}

// buildFolderMenu fills the menu of a folder, the Options button's and the
// right-click one. It lists only what can ever apply to the folder, in the
// order the design gives, and disables an item that cannot run right now.
func (v *View) buildFolderMenu(m *ui.Menu, folder domainmail.Folder, actions folderMenuActions) {
	allowed := v.folderMenuState(folder, actions, false)

	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if actions.rename && m.Item("Rename…").Disabled(!allowed.rename).Chosen() {
		v.openFolderRenameDialog(folder)
	}
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if actions.move && m.Item("Move…").Disabled(!allowed.move).Chosen() {
		v.openFolderMoveDialog(folder)
	}
	if actions.markRead {
		v.addMarkAllReadItem(m, allowed.markRead)
	}
	if (actions.rename || actions.move || actions.markRead) && (actions.empty || actions.emptyDeleted || actions.delete) {
		m.Separator()
	}
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if actions.empty && m.Item(emptyFolderMenuLabel).Disabled(!allowed.empty).Chosen() {
		v.openEmptyFolderDialog(folder)
	}
	if actions.emptyDeleted {
		item := m.Item(emptyDeletedMenuLabel).Danger().Disabled(!allowed.emptyDeleted)
		if !allowed.emptyDeleted {
			item.Tooltip(v.emptyDeletedUnavailableReason())
		}
		if item.Chosen() {
			v.emptyDeleted.confirmOpen = true
		}
	}
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if actions.delete && m.Item(folderDeleteMenuLabel).Danger().Disabled(!allowed.delete).Chosen() {
		v.openFolderDeleteDialog(folder)
	}
}

func (v *View) openFolderCreateDialog() {
	if !v.accountWriteAllowed(domainaccount.MailActionCreateFolder) {
		return
	}
	v.folderCreate = folderCreateDialogState{
		open:        true,
		parentIndex: 0,
		status:      folderMutReady,
		session:     v.folderCreate.session + 1,
	}
}

func (v *View) openFolderRenameDialog(folder domainmail.Folder) {
	if !v.accountWriteAllowed(domainaccount.MailActionRenameFolder) {
		return
	}
	v.folderRename = folderRenameDialogState{
		open:    true,
		folder:  folder.Reference(),
		name:    folder.DisplayName(),
		status:  folderMutReady,
		session: v.folderRename.session + 1,
	}
}

func (v *View) openFolderMoveDialog(folder domainmail.Folder) {
	if v.folderMove.needsSync || !v.accountWriteAllowed(domainaccount.MailActionMoveFolder) {
		return
	}
	source := folder.Reference()
	v.folderMove = folderMoveDialogState{
		open:        true,
		source:      source,
		selectedIdx: components.NoSelection,
		status:      folderMutLoading,
		needsSync:   v.folderMove.needsSync,
	}

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		candidates, err := workflow.ListFolderMoveDestinations(ctx, source)
		v.postUI(func() {
			if !v.folderMove.open || v.folderMove.source != source || v.folderMove.status != folderMutLoading {
				return
			}
			if err != nil {
				if errors.Is(err, appmail.ErrFolderHierarchyChanged) {
					v.folderMove.open = false
					v.folderMove.needsSync = true
					v.folderMove.status = folderMutStaleHierarchy
					v.folderFeedbackMsg = mailErrorMessage(err)
					v.folderFeedbackAlert = true
					v.folderFeedbackPerm = false
					v.folderFeedbackPersist = true
					return
				}
				v.folderMove.status = folderMutFailed
				v.folderMove.errMessage = mailErrorMessage(err)
				return
			}
			if len(candidates) == 0 {
				v.folderMove.status = folderMutEmpty
				return
			}
			v.folderMove.candidates = candidates
			v.folderMove.selectedIdx = 0
			v.folderMove.status = folderMutReady
		})
	}()
}

func (v *View) submitFolderCreate() {
	if !v.folderCreate.open || v.folderCreate.status == folderMutPending || !v.accountWriteAllowed(domainaccount.MailActionCreateFolder) {
		return
	}
	name, err := domainmail.NewFolderDisplayName(v.folderCreate.name)
	if err != nil {
		v.folderCreate.status = folderMutFailed
		if errors.Is(err, domainmail.ErrEmptyFolderDisplayName) {
			v.folderCreate.errMessage = "Enter a folder name."
		} else {
			v.folderCreate.errMessage = "Folder names cannot contain control characters."
		}
		return
	}
	var parent domainshared.Option[domainmail.FolderReference]
	if v.folderCreate.parentIndex > 0 && v.folderCreate.parentIndex <= len(v.folders) {
		parent = domainshared.Some(v.folders[v.folderCreate.parentIndex-1].Reference())
	}
	req := appmail.FolderCreateRequest{Parent: parent, DisplayName: name}
	v.folderCreate.status = folderMutPending
	v.folderCreate.errMessage = ""
	v.messageUpdateActive = true

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.CreateFolder(ctx, req)
		var refreshed []domainmail.Folder
		if err == nil && outcome.Kind() == appmail.FolderConfirmedAndSynced {
			refreshed, _ = workflow.ListCachedFolders(ctx)
		}
		v.postUI(func() {
			v.finishFolderCreate(outcome, refreshed, err)
		})
	}()
}

func (v *View) finishFolderCreate(outcome appmail.FolderMutationOutcome, refreshed []domainmail.Folder, err error) {
	v.messageUpdateActive = false
	if err != nil {
		v.folderCreate.status = folderMutFailed
		v.folderCreate.errMessage = mailErrorMessage(err)
		v.setFolderBannerFromErr(err)
		return
	}
	switch outcome.Kind() {
	case appmail.FolderConfirmedAndSynced:
		if refreshed != nil {
			v.folders = refreshed
			v.folderCreate.status = folderMutConfirmed
			v.folderCreate.open = false
			v.confirmFolderChange("Folder created.")
		} else {
			v.folderCreate.status = folderMutNeedsSync
			v.folderCreate.errMessage = folderChangeRefreshMsg
			v.writeRecovery = recoveryFolderCreateNeedsSync
		}
	case appmail.FolderConfirmedNeedsSync:
		v.folderCreate.status = folderMutNeedsSync
		v.folderCreate.errMessage = folderChangeRefreshMsg
		v.writeRecovery = recoveryFolderCreateNeedsSync
	case appmail.FolderOutcomeUnknownNeedsSync:
		v.folderCreate.status = folderMutOutcomeUnknown
		v.folderCreate.errMessage = folderCreateUnknownMsg
		v.writeRecovery = recoveryFolderCreateOutcomeUnknown
	}
}

func (v *View) submitFolderRename() {
	if !v.folderRename.open || v.folderRename.status == folderMutPending || !v.accountWriteAllowed(domainaccount.MailActionRenameFolder) {
		return
	}
	name, err := domainmail.NewFolderDisplayName(v.folderRename.name)
	if err != nil {
		v.folderRename.status = folderMutFailed
		if errors.Is(err, domainmail.ErrEmptyFolderDisplayName) {
			v.folderRename.errMessage = "Enter a folder name."
		} else {
			v.folderRename.errMessage = "Folder names cannot contain control characters."
		}
		return
	}
	req := appmail.FolderRenameRequest{Folder: v.folderRename.folder, DisplayName: name}
	v.folderRename.status = folderMutPending
	v.folderRename.errMessage = ""
	v.messageUpdateActive = true

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.RenameFolder(ctx, req)
		var refreshed []domainmail.Folder
		if err == nil && outcome.Kind() == appmail.FolderConfirmedAndSynced {
			refreshed, _ = workflow.ListCachedFolders(ctx)
		}
		v.postUI(func() {
			v.finishFolderRename(outcome, refreshed, err)
		})
	}()
}

func (v *View) finishFolderRename(outcome appmail.FolderMutationOutcome, refreshed []domainmail.Folder, err error) {
	v.messageUpdateActive = false
	if err != nil {
		v.folderRename.status = folderMutFailed
		v.folderRename.errMessage = mailErrorMessage(err)
		v.setFolderBannerFromErr(err)
		return
	}
	switch outcome.Kind() {
	case appmail.FolderConfirmedAndSynced:
		if refreshed != nil {
			v.folders = refreshed
			v.folderRename.status = folderMutConfirmed
			v.folderRename.open = false
			v.confirmFolderChange("Folder renamed.")
		} else {
			v.folderRename.status = folderMutNeedsSync
			v.folderRename.errMessage = folderChangeRefreshMsg
			v.writeRecovery = recoveryFolderRenameNeedsSync
		}
	case appmail.FolderConfirmedNeedsSync:
		v.folderRename.status = folderMutNeedsSync
		v.folderRename.errMessage = folderChangeRefreshMsg
		v.writeRecovery = recoveryFolderRenameNeedsSync
	case appmail.FolderOutcomeUnknownNeedsSync:
		v.folderRename.status = folderMutOutcomeUnknown
		v.folderRename.errMessage = folderRenameUnknownMsg
		v.writeRecovery = recoveryFolderRenameOutcomeUnknown
	}
}

func (v *View) submitFolderMove() {
	if !v.folderMove.open || v.folderMove.status != folderMutReady || v.folderMove.needsSync ||
		!v.accountWriteAllowed(domainaccount.MailActionMoveFolder) {
		return
	}
	idx := v.folderMove.selectedIdx
	if idx < 0 || idx >= len(v.folderMove.candidates) {
		return
	}
	dest := v.folderMove.candidates[idx].Reference()
	req := appmail.FolderMoveRequest{Folder: v.folderMove.source, Destination: dest}
	v.folderMove.status = folderMutPending
	v.folderMove.errMessage = ""
	v.messageUpdateActive = true

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.MoveFolder(ctx, req)
		var refreshed []domainmail.Folder
		if err == nil && outcome.Kind() == appmail.FolderConfirmedAndSynced {
			refreshed, _ = workflow.ListCachedFolders(ctx)
		}
		v.postUI(func() {
			v.finishFolderMove(outcome, refreshed, err)
		})
	}()
}

func (v *View) finishFolderMove(outcome appmail.FolderMutationOutcome, refreshed []domainmail.Folder, err error) {
	v.messageUpdateActive = false
	if err != nil {
		v.folderMove.status = folderMutFailed
		v.folderMove.errMessage = mailErrorMessage(err)
		v.setFolderBannerFromErr(err)
		return
	}
	switch outcome.Kind() {
	case appmail.FolderConfirmedAndSynced:
		if refreshed != nil {
			v.folders = refreshed
			v.folderMove.status = folderMutConfirmed
			v.folderMove.open = false
			v.confirmFolderChange("Folder moved.")
		} else {
			v.folderMove.status = folderMutNeedsSync
			v.folderMove.errMessage = folderChangeRefreshMsg
			v.writeRecovery = recoveryFolderMoveNeedsSync
		}
	case appmail.FolderConfirmedNeedsSync:
		v.folderMove.status = folderMutNeedsSync
		v.folderMove.errMessage = folderChangeRefreshMsg
		v.writeRecovery = recoveryFolderMoveNeedsSync
	case appmail.FolderOutcomeUnknownNeedsSync:
		v.folderMove.status = folderMutOutcomeUnknown
		v.folderMove.errMessage = folderMoveUnknownMsg
		v.writeRecovery = recoveryFolderMoveOutcomeUnknown
	}
}

func (v *View) setFolderBannerFromErr(err error) {
	v.folderFeedbackMsg = mailErrorMessage(err)
	v.folderFeedbackAlert = true
	v.folderFeedbackPerm = errors.Is(err, appshared.ErrAccessDenied) && v.canReviewMailWritePermission()
	v.folderFeedbackPersist = persistentFailure(err)
}

func (v *View) buildFolderDialogs() {
	v.buildFolderCreateModal()
	v.buildFolderRenameModal()
	v.buildFolderMoveModal()
	v.buildFolderDeleteDialog()
	v.buildEmptyFolderDialog()
}

// closeLabel names the button that leaves a folder dialog. While a request is
// in flight it cannot cancel it, so it says Close and the outcome appears in
// the folder feedback or the recovery notice when the request settles.
func closeLabel(pending bool) string {
	if pending {
		return "Close"
	}
	return "Cancel"
}

func (v *View) buildFolderCreateModal() {
	if !v.folderCreate.open {
		return
	}
	parentOptions := make([]string, 0, len(v.folders)+1)
	parentOptions = append(parentOptions, "Mailbox root")
	for _, f := range v.folders {
		parentOptions = append(parentOptions, f.DisplayName())
	}
	if v.folderCreate.parentIndex < 0 || v.folderCreate.parentIndex >= len(parentOptions) {
		v.folderCreate.parentIndex = 0
	}
	selectedParent := parentOptions[v.folderCreate.parentIndex]
	pending := v.folderCreate.status == folderMutPending

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep v.folderCreate.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	modal := ui.Modal(&v.folderCreate.open, func() {
		ui.Text("Create folder").Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(2)
		ui.Form(func() {
			ui.Field("Folder name", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.folderCreate.name in a *ui.Signal and pass it
				ui.TextInput(&v.folderCreate.name).
					OnSubmit(func() {
						v.submitFolderCreate()
					}).Key(fmt.Sprintf("mail-folder-create-name-%d", v.folderCreate.session)).
					Label("Folder name").
					AutoFocus().
					Disabled(pending)

			})
			ui.Field("Parent folder", func() {
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selectedParent in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Select(&selectedParent, parentOptions).Key("mail-folder-create-parent").
					Label("Parent folder").
					Disabled(pending).
					Changed() {
					for i, opt := range parentOptions {
						if opt == selectedParent {
							v.folderCreate.parentIndex = i
							break
						}
					}
				}
			})
		}).Key("mail-folder-create-form")

		v.buildFolderDialogStatus("mail-folder-create-feedback", v.folderCreate.status, v.folderCreate.errMessage, "Creating folder…")
		ui.Row().Style(style.Gap(theme.SpaceS), style.Justify(style.End)).Children(func() {
			ui.Button("Cancel").Key("mail-folder-create-cancel").
				Disabled(pending).
				OnClick(func() { v.folderCreate.open = false })
			submitLabel := "Create"
			if pending {
				submitLabel = "Creating…"
			}
			ui.PrimaryButton(submitLabel).Key("mail-folder-create-submit").
				Disabled(pending).
				OnClick(v.submitFolderCreate)
		})
	}).Key("mail-folder-create-modal")

	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if modal.Dismissed() && pending {
		v.folderCreate.open = true
	}
}

func (v *View) buildFolderRenameModal() {
	if !v.folderRename.open {
		return
	}
	pending := v.folderRename.status == folderMutPending

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep v.folderRename.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&v.folderRename.open, func() {
		ui.Text("Rename folder").Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(2)
		ui.Form(func() {
			ui.Field("Folder name", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep v.folderRename.name in a *ui.Signal and pass it
				ui.TextInput(&v.folderRename.name).
					OnSubmit(func() {
						v.submitFolderRename()
					}).Key(fmt.Sprintf("mail-folder-rename-name-%d", v.folderRename.session)).
					Label("Folder name").
					AutoFocus().
					Disabled(pending)

			})
		}).Key("mail-folder-rename-form")

		v.buildFolderDialogStatus("mail-folder-rename-feedback", v.folderRename.status, v.folderRename.errMessage,
			"Renaming folder… Closing this dialog will not cancel the request.")
		ui.Row().Style(style.Gap(theme.SpaceS), style.Justify(style.End)).Children(func() {
			ui.Button(closeLabel(pending)).Key("mail-folder-rename-cancel").
				OnClick(func() { v.folderRename.open = false })
			submitLabel := "Rename"
			if pending {
				submitLabel = "Renaming…"
			}
			ui.PrimaryButton(submitLabel).Key("mail-folder-rename-submit").
				Disabled(pending).
				OnClick(v.submitFolderRename)
		})
	}).Key("mail-folder-rename-modal")

}

func (v *View) buildFolderMoveModal() {
	if !v.folderMove.open {
		return
	}
	pending := v.folderMove.status == folderMutPending

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep v.folderMove.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&v.folderMove.open, func() {
		ui.Text("Move folder").Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(2)
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch v.folderMove.status {
		case folderMutLoading:
			components.InfoBar(components.InfoBarSpec{
				ID:      "mail-folder-move-loading",
				Tone:    theme.ToneInfo,
				Message: "Loading available folders…",
			})
		case folderMutEmpty:
			components.InfoBar(components.InfoBarSpec{
				ID:      "mail-folder-move-empty",
				Tone:    theme.ToneWarning,
				Message: "No available destination folders.",
				Alert:   true,
			})
		case folderMutReady, folderMutPending, folderMutFailed:
			if len(v.folderMove.candidates) > 0 {
				ui.Text("Destination folder").Style(style.FontWeight(style.Bold))
				ui.ScrollView().Key("mail-folder-move-scroll").Style(style.MaxHeight(240)).Children(func() {
					components.ListBox(components.ListBoxSpec{
						ID:    "mail-folder-move-destinations",
						Label: "Destination folder",
						OnNavigate: func(move components.ListNavigation) {
							if target, ok := move.Target(v.folderMove.selectedIdx, len(v.folderMove.candidates)); ok {
								v.folderMove.selectedIdx = target
								v.folderMove.destinationFocus.Focus(v.folderMove.candidates[target].Reference().FolderID())
							}
						},
					}, func() {
						for i, cand := range v.folderMove.candidates {
							idx := i
							fID := cand.Reference().FolderID()
							components.ListOption(components.ListOptionSpec{
								ID:       fID.Value(),
								Label:    cand.DisplayName(),
								Index:    idx,
								Count:    len(v.folderMove.candidates),
								Selected: idx == v.folderMove.selectedIdx,
								TabStop:  idx == v.folderMove.selectedIdx || (v.folderMove.selectedIdx == components.NoSelection && idx == 0),
								Focus:    v.folderMove.destinationFocus.Handle(fID),
								OnActivate: func() {
									v.folderMove.selectedIdx = idx
								},
							}, func() {
								ui.Text(cand.DisplayName()).Style(style.SingleLine(true))
							})
						}
					})
				})
			}
			v.buildFolderDialogStatus("mail-folder-move-feedback", v.folderMove.status, v.folderMove.errMessage,
				"Moving folder… Closing this dialog will not cancel the request.")
		default:
			v.buildFolderDialogStatus("mail-folder-move-feedback", v.folderMove.status, v.folderMove.errMessage, "")
		}
		ui.Row().Style(style.Gap(theme.SpaceS), style.Justify(style.End)).Children(func() {
			ui.Button(closeLabel(pending)).Key("mail-folder-move-cancel").
				OnClick(func() { v.folderMove.open = false })
			submitLabel := "Move"
			if pending {
				submitLabel = "Moving…"
			}
			canSubmit := v.folderMove.status == folderMutReady &&
				v.folderMove.selectedIdx >= 0 &&
				v.folderMove.selectedIdx < len(v.folderMove.candidates)
			ui.PrimaryButton(submitLabel).Key("mail-folder-move-submit").
				Disabled(!canSubmit).
				OnClick(v.submitFolderMove)
		})
	}).Key("mail-folder-move-modal")

}

func (v *View) buildFolderDialogStatus(

	id string,
	status folderMutationKind,
	errMessage, pendingMsg string,
) {
	switch status {
	case folderMutPending:
		components.InfoBar(components.InfoBarSpec{
			ID:      id,
			Tone:    theme.ToneInfo,
			Message: pendingMsg,
		})
	case folderMutFailed, folderMutNeedsSync, folderMutOutcomeUnknown, folderMutStaleHierarchy:
		if errMessage != "" {
			spec := components.InfoBarSpec{
				ID:              id,
				Tone:            theme.ToneError,
				Message:         errMessage,
				Alert:           true,
				AccessibleLabel: errMessage,
			}
			if v.folderFeedbackPerm {
				spec.ActionLabel = "Review permissions…"
				spec.OnAction = v.requestMailWritePermission
			}
			components.InfoBar(spec)
		}
	}
}
