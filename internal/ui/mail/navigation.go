package mail

import (
	"errors"
	"slices"
	"sort"

	s "github.com/egoist/mygo/style"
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

// folderDividerHeight is the row that holds the rule above the custom folders.
const folderDividerHeight float32 = 17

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

// HasPrimaryAction is true while the account can send, which is when New mail
// has a place above the account badge.
func (v *View) HasPrimaryAction() bool {
	return v.mailCaps().Supports(domainaccount.MailActionSend)
}

// BuildPrimaryAction is New mail, which the workspace puts above the account
// badge. It builds nothing while the account cannot send.
func (v *View) BuildPrimaryAction() {
	if !v.HasPrimaryAction() {
		return
	}
	components.PaneAction(components.PaneActionSpec{
		ID:       "new-mail-message",
		Label:    live(v, v.newMailLabel),
		Icon:     icons.Compose,
		Disabled: live(v, v.syncStatusActive),
		Focus:    &v.newMailFocus,
		OnClick:  v.leavingNavigation(v.openNewComposer),
	})
}

// BuildNavigation is the folder list under the account badge: 12 px from the
// sidebar's sides and 16 below the badge and above the window's edge.
func (v *View) BuildNavigation() {
	v.attach()
	ui.Column().Key("mail-folder-navigation").
		Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL, theme.SpaceM)).
		Children(v.buildFolderListSection)
}

// leavingNavigation is act for an action of the navigation that opens something
// that takes the focus. The drawer closes first: it would cover the composer,
// and a press in a dialog would close it and take the focus from the dialog.
func (v *View) leavingNavigation(open func()) func() {
	act := v.act(open)
	return func() {
		if v.opts.CloseDrawer != nil {
			v.opts.CloseDrawer()
		}
		act()
	}
}

func (v *View) syncStatusActive() bool { return v.syncStatus.isActive() }

func (v *View) newMailLabel() string {
	if v.pendingSend != nil {
		return "Resolve send"
	}
	return "New mail"
}

// addNewFolderItem is the one way to start a new folder. The folder list and
// each of its rows offer it in their menus.
func (v *View) addNewFolderItem(m *ui.Menu) {
	creating := v.folderCreatePending()
	disabled := creating || !v.accountWriteAllowed(domainaccount.MailActionCreateFolder)
	label := "New folder…"
	if creating {
		label = "Creating folder…"
	}
	item := components.MenuItem(m, components.MenuItemSpec{
		Label:    label,
		Icon:     icons.Plus,
		Disabled: disabled,
		OnClick:  v.leavingNavigation(v.openFolderCreateDialog),
	})
	if disabled && !creating {
		item.Tooltip(v.folderWriteUnavailableReason())
	}
}

// buildFolderListMenu is the menu of the folders heading and of the space
// between rows, so a folder can be made while there are no custom folders.
func (v *View) buildFolderListMenu(m *ui.Menu) {
	v.rev.Follow()
	if v.mailCaps().Supports(domainaccount.MailActionCreateFolder) {
		v.addNewFolderItem(m)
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

func (v *View) buildFolderListSection() {
	p := theme.Of()
	rows := ui.NewMemoFunc(live(v, v.folderRows), slices.Equal[[]folderRow])
	ui.ScrollView().Key("mail-folder-scroll").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		list := ui.Column().Key("mail-folders").
			Role(ui.RoleGroup).
			Label("Mail folders").
			Style(s.Gap(theme.SpaceXXS))
		list.PopoverMenu(components.GlassMenu(v.buildFolderListMenu))
		list.Children(func() {
			ui.Show(func() bool { return len(rows.Get()) == 0 }, func() {
				ui.Text(live(v, v.emptyFoldersStatusText)).
					Role(ui.RoleStatus).
					Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.Padding(theme.SpaceS, theme.SpaceM))
			})
			ui.For(rows, func(row folderRow) domainmail.FolderReference { return row.ref }, v.buildFolderRow)
		})
	})
}

// folderRow leaves what changes about its folder to bindings, so the row keeps
// the focus.
//
// The row that starts the custom folders is not a folder: divider is set, ref is
// zero, and ruled says whether well-known folders come before it.
type folderRow struct {
	ref     domainmail.FolderReference
	kind    domainshared.Option[domainmail.FolderKind]
	depth   int
	divider bool
	ruled   bool
}

// folderRows lists the well-known folders first, then a divider and the custom
// ones, each with the folders inside it. The tree keeps a folder under its
// parent, so a custom folder in the Inbox stays there.
func (v *View) folderRows() []folderRow {
	nodes := orderedFolderTree(v.folders)
	rows := make([]folderRow, 0, len(nodes)+1)
	dividerPlaced := false
	for _, node := range nodes {
		if _, wellKnown := node.folder.Kind().Get(); !wellKnown && node.depth == 0 && !dividerPlaced {
			dividerPlaced = true
			rows = append(rows, folderRow{divider: true, ruled: len(rows) > 0})
		}
		rows = append(rows, folderRow{ref: node.folder.Reference(), kind: node.folder.Kind(), depth: node.depth})
	}
	return rows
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

func (v *View) buildFolderRow(row folderRow) {
	if row.divider {
		v.buildFolderDivider(row.ruled)
		return
	}
	ref := row.ref
	idStr := ref.FolderID().Value()
	folder := v.lastFolder(ref)

	el := ui.Row().Key("folder-row-"+idStr).
		Style(s.Align(s.Center), s.Padding(0, 0, 0, float32(row.depth)*theme.SpaceM))
	el.Children(func() {
		components.NavItem(components.NavItemSpec{
			ID:          "folder-" + idStr,
			Label:       live(v, func() string { return folder().DisplayName() }),
			Icon:        iconForFolder(row.kind),
			IconColor:   folderHue(theme.Of(), row.kind),
			Destination: true,
			Selected:    live(v, func() bool { return v.selectedFolder != nil && *v.selectedFolder == ref }),
			UnreadCount: live(v, func() int {
				count, _ := folder().UnreadCount().Get()
				return int(count)
			}),
			Unavailable: live(v, func() string {
				if v.messageUpdateInProgress() {
					return "Wait for the current mail update to finish."
				}
				return ""
			}),
			Focus:   v.folderFocus.Target(ref.FolderID()),
			OnClick: v.act(func() { v.selectFolder(ref) }),
		}).Style(s.Grow(1), s.MinWidth(0))
	})
	// The menu's commands that act on the folder on screen need it picked, so
	// the right-click menu picks the folder as it opens.
	el.PopoverMenu(components.GlassMenu(v.pickingFolderMenu(folder)))
}

// buildFolderDivider is the rule and the heading above the custom folders. Both
// open the menu that makes a folder.
func (v *View) buildFolderDivider(ruled bool) {
	p := theme.Of()
	group := ui.Column().Key("folder-divider")
	group.Children(func() {
		ui.Row().Style(s.Height(theme.Length(folderDividerHeight)), s.Align(s.Center), s.Padding(0, theme.SpaceM)).
			Children(func() {
				if ruled {
					ui.Box().Style(s.Grow(1), s.Height(1), s.Background(p.Divider))
				}
			})
		ui.Row().Key("folders-heading").Style(s.Padding(theme.SpaceXS, theme.SpaceM)).Children(func() {
			ui.Text("Folders").Style(s.FontSize(theme.Caption), s.FontWeight(s.Semibold), s.TextColor(p.TextSubtle))
		})
	})
	group.PopoverMenu(components.GlassMenu(v.buildFolderListMenu))
}

// lastFolder gives the folder of ref as it is now, or as it was last while its
// row goes.
func (v *View) lastFolder(ref domainmail.FolderReference) func() domainmail.Folder {
	var last domainmail.Folder
	return func() domainmail.Folder {
		if folder, ok := v.folderByReference(ref); ok {
			last = folder
		}
		return last
	}
}

func folderHue(p theme.Palette, kind domainshared.Option[domainmail.FolderKind]) s.Color {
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

// folderMenuActions follows the account's capabilities and the folder's role:
// built-in folders keep their names and places and cannot be deleted, a folder
// inside Deleted Items is already deleted, and Deleted Items is emptied by its
// own command.
type folderMenuActions struct {
	rename, move, empty, emptyDeleted, markRead, delete, create bool
}

func (a folderMenuActions) any() bool {
	return a.rename || a.move || a.empty || a.emptyDeleted || a.markRead || a.delete || a.create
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
		create:       caps.Supports(domainaccount.MailActionCreateFolder),
	}
}

// folderInsideDeletedItems bounds its walk, so a cycle in a damaged cache
// cannot loop.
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

// emptyFolderAllowed waits for a sync after an empty, because Deleted Items
// takes the moved messages and keeps its write marker until then. The folder
// the list shows also waits while it holds an unreconciled write. An empty that
// moved nothing leaves no marker, so it does not block a retry.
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

// folderMenuState makes Mark all as read and Empty Deleted Items wait until the
// folder is picked, because they act on the folder on screen. picked treats it
// as picked already.
func (v *View) folderMenuState(folder domainmail.Folder, actions folderMenuActions, picked bool) folderMenuActions {
	ref := folder.Reference()
	onScreen := picked || (v.selectedFolder != nil && *v.selectedFolder == ref)
	return folderMenuActions{
		rename:       actions.rename && v.accountWriteAllowed(domainaccount.MailActionRenameFolder),
		move:         actions.move && !v.folderMove.needsSync && v.accountWriteAllowed(domainaccount.MailActionMoveFolder),
		empty:        actions.empty && v.emptyFolderAllowed(ref),
		emptyDeleted: actions.emptyDeleted && onScreen && v.emptyDeletedAllowed(),
		markRead: actions.markRead && onScreen && !v.folderReadPending() &&
			v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead),
		delete: actions.delete && v.accountWriteAllowed(domainaccount.MailActionDeleteFolder),
		create: actions.create && !v.folderCreatePending() && v.accountWriteAllowed(domainaccount.MailActionCreateFolder),
	}
}

// pickingFolderMenu picks the folder as its menu opens, because Mark all as
// read and Empty Deleted Items act on the folder on screen. No folder is picked
// while a mail update runs. The menu is built in a binding, so it posts the
// pick.
func (v *View) pickingFolderMenu(folder func() domainmail.Folder) func(m *ui.Menu) {
	window := ui.Current()
	return func(m *ui.Menu) {
		v.rev.Follow()
		f := folder()
		actions := v.folderMenuActions(f)
		if !actions.any() {
			return
		}
		if ref := f.Reference(); v.canPickFolder(ref) {
			window.Post(v.act(func() { v.selectFolder(ref) }))
		}
		v.buildFolderMenu(m, f, actions)
	}
}

func (v *View) canPickFolder(ref domainmail.FolderReference) bool {
	return v.workflow != nil && !v.messageUpdateInProgress() &&
		(v.selectedFolder == nil || *v.selectedFolder != ref)
}

func (v *View) buildFolderMenu(m *ui.Menu, folder domainmail.Folder, actions folderMenuActions) {
	allowed := v.folderMenuState(folder, actions, false)

	if actions.rename {
		components.MenuItem(m, components.MenuItemSpec{
			Label: "Rename…", Icon: icons.Compose, Disabled: !allowed.rename,
			OnClick: v.leavingNavigation(func() { v.openFolderRenameDialog(folder) }),
		})
	}
	if actions.move {
		components.MenuItem(m, components.MenuItemSpec{
			Label: "Move…", Icon: icons.Move, Disabled: !allowed.move,
			OnClick: v.leavingNavigation(func() { v.openFolderMoveDialog(folder) }),
		})
	}
	if actions.markRead {
		v.addMarkAllReadItem(m, folder.Reference(), allowed.markRead)
	}
	if (actions.rename || actions.move || actions.markRead) && (actions.empty || actions.emptyDeleted || actions.delete) {
		m.Separator()
	}
	if actions.empty {
		components.MenuItem(m, components.MenuItemSpec{
			Label: emptyFolderMenuLabel, Icon: icons.FolderMinus, Disabled: !allowed.empty,
			OnClick: v.leavingNavigation(func() { v.openEmptyFolderDialog(folder) }),
		})
	}
	if actions.emptyDeleted {
		item := components.MenuItem(m, components.MenuItemSpec{
			Label: emptyDeletedMenuLabel, Icon: icons.Trash, Danger: true, Disabled: !allowed.emptyDeleted,
			OnClick: v.leavingNavigation(func() {
				if v.emptyDeletedAllowed() {
					v.emptyDeleted.confirmOpen = true
				}
			}),
		})
		if !allowed.emptyDeleted {
			item.Tooltip(v.emptyDeletedUnavailableReason())
		}
	}
	if actions.delete {
		components.MenuItem(m, components.MenuItemSpec{
			Label: folderDeleteMenuLabel, Icon: icons.Trash, Danger: true, Disabled: !allowed.delete,
			OnClick: v.leavingNavigation(func() { v.openFolderDeleteDialog(folder) }),
		})
	}
	if actions.create {
		if actions.rename || actions.move || actions.markRead || actions.empty || actions.emptyDeleted || actions.delete {
			m.Separator()
		}
		v.addNewFolderItem(m)
	}
}

func (v *View) openFolderCreateDialog() {
	if !v.accountWriteAllowed(domainaccount.MailActionCreateFolder) {
		return
	}
	v.folderCreate = folderCreateDialogState{
		open:        true,
		input:       v.folderCreate.input,
		parentIndex: 0,
		status:      folderMutReady,
	}
}

func (v *View) openFolderRenameDialog(folder domainmail.Folder) {
	if !v.accountWriteAllowed(domainaccount.MailActionRenameFolder) {
		return
	}
	v.folderRename = folderRenameDialogState{
		open:   true,
		folder: folder.Reference(),
		name:   folder.DisplayName(),
		input:  v.folderRename.input,
		status: folderMutReady,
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

// closeLabel says Close while a request is in flight, since the button cannot
// cancel it. The outcome appears in the folder feedback or the recovery notice.
func closeLabel(pending bool) string {
	if pending {
		return "Close"
	}
	return "Cancel"
}

func (v *View) folderCreatePending() bool { return v.folderCreate.status == folderMutPending }

func (v *View) buildFolderCreateModal() {
	v.dialog("mail-folder-create-modal", func() bool { return v.folderCreate.open }, func() {
		// A request in flight keeps the dialog open.
		v.folderCreate.open = v.folderCreatePending()
	}, func() {
		pending := live(v, v.folderCreatePending)
		components.DialogHeading("Create folder")
		ui.Form(func() {
			v.buildFolderNameField("mail-folder-create-name", v.folderCreate.input, pending, v.submitFolderCreate, func(name string) {
				v.folderCreate.name = name
			})
			ui.Field("Parent folder", func() { v.buildFolderParentSelect(pending) })
		}).Key("mail-folder-create-form")

		v.buildFolderDialogStatus("mail-folder-create-feedback", func() folderDialogStatus {
			return folderDialogStatus{v.folderCreate.status, v.folderCreate.errMessage, "Creating folder…"}
		})
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("mail-folder-create-cancel").
				Disabled(pending).
				OnClick(v.act(func() { v.folderCreate.open = false }))
			components.DialogPrimaryButton(func() string { return pendingLabel(pending(), "Creating…", "Create") }).
				Key("mail-folder-create-submit").
				Disabled(pending).
				OnClick(v.act(v.submitFolderCreate))
		})
	})
}

func pendingLabel(pending bool, busy, idle string) string {
	if pending {
		return busy
	}
	return idle
}

func (v *View) buildFolderNameField(id string, input *ui.Signal[string], pending func() bool, submit func(), store func(string)) {
	ui.Field("Folder name", func() {
		ui.TextInput(input).
			OnChange(v.act(func() { store(input.Peek()) })).
			OnSubmit(v.act(submit)).
			Key(id).
			Label("Folder name").
			AutoFocus().
			Disabled(pending)
	})
}

// buildFolderParentSelect keeps a choice by its place in v.folders.
func (v *View) buildFolderParentSelect(pending func() bool) {
	options := func() []string {
		names := make([]string, 0, len(v.folders)+1)
		names = append(names, "Mailbox root")
		for _, f := range v.folders {
			names = append(names, f.DisplayName())
		}
		return names
	}
	current := func() string {
		names := options()
		if i := v.folderCreate.parentIndex; i >= 0 && i < len(names) {
			return names[i]
		}
		return names[0]
	}
	selected := ui.NewSignal("")
	ui.Watch(live(v, current), func(name, _ string) { selected.Set(name) })
	ui.Select(selected, live(v, options)).Key("mail-folder-create-parent").
		Label("Parent folder").
		Disabled(pending).
		OnChange(v.act(func() {
			v.folderCreate.parentIndex = max(slices.Index(options(), selected.Peek()), 0)
		}))
}

func (v *View) buildFolderRenameModal() {
	closeDialog := func() { v.folderRename.open = false }
	v.dialog("mail-folder-rename-modal", func() bool { return v.folderRename.open }, closeDialog, func() {
		pending := live(v, func() bool { return v.folderRename.status == folderMutPending })
		components.DialogHeading("Rename folder")
		ui.Form(func() {
			v.buildFolderNameField("mail-folder-rename-name", v.folderRename.input, pending, v.submitFolderRename, func(name string) {
				v.folderRename.name = name
			})
		}).Key("mail-folder-rename-form")

		v.buildFolderDialogStatus("mail-folder-rename-feedback", func() folderDialogStatus {
			return folderDialogStatus{
				v.folderRename.status, v.folderRename.errMessage,
				"Renaming folder… Closing this dialog will not cancel the request.",
			}
		})
		components.DialogButtons(func() {
			components.DialogCancelButton(func() string { return closeLabel(pending()) }).Key("mail-folder-rename-cancel").
				OnClick(v.act(closeDialog))
			components.DialogPrimaryButton(func() string { return pendingLabel(pending(), "Renaming…", "Rename") }).
				Key("mail-folder-rename-submit").
				Disabled(pending).
				OnClick(v.act(v.submitFolderRename))
		})
	})
}

func (v *View) buildFolderMoveModal() {
	closeDialog := func() { v.folderMove.open = false }
	v.dialog("mail-folder-move-modal", func() bool { return v.folderMove.open }, closeDialog, func() {
		pending := live(v, func() bool { return v.folderMove.status == folderMutPending })
		components.DialogHeading("Move folder")
		v.notice(func() (components.InfoBarSpec, bool) {
			return components.InfoBarSpec{
				ID:      "mail-folder-move-loading",
				Tone:    theme.ToneInfo,
				Message: "Loading available folders…",
			}, v.folderMove.status == folderMutLoading
		})
		v.notice(func() (components.InfoBarSpec, bool) {
			return components.InfoBarSpec{
				ID:      "mail-folder-move-empty",
				Tone:    theme.ToneWarning,
				Message: "No available destination folders.",
				Alert:   true,
			}, v.folderMove.status == folderMutEmpty
		})
		v.show(v.folderMoveCandidatesVisible, v.buildFolderMoveCandidates)
		v.buildFolderDialogStatus("mail-folder-move-feedback", func() folderDialogStatus {
			return folderDialogStatus{
				v.folderMove.status, v.folderMove.errMessage,
				"Moving folder… Closing this dialog will not cancel the request.",
			}
		})
		components.DialogButtons(func() {
			components.DialogCancelButton(func() string { return closeLabel(pending()) }).Key("mail-folder-move-cancel").
				OnClick(v.act(closeDialog))
			components.DialogPrimaryButton(func() string { return pendingLabel(pending(), "Moving…", "Move") }).
				Key("mail-folder-move-submit").
				Disabled(live(v, func() bool {
					return v.folderMove.status != folderMutReady ||
						v.folderMove.selectedIdx < 0 ||
						v.folderMove.selectedIdx >= len(v.folderMove.candidates)
				})).
				OnClick(v.act(v.submitFolderMove))
		})
	})
}

func (v *View) folderMoveCandidatesVisible() bool {
	switch v.folderMove.status {
	case folderMutReady, folderMutPending, folderMutFailed:
		return len(v.folderMove.candidates) > 0
	default:
		return false
	}
}

func (v *View) buildFolderMoveCandidates() {
	ui.Text("Destination folder").Style(s.FontWeight(s.Semibold))
	v.buildDestinationList(destinationList{
		id:    "mail-folder-move-destinations",
		label: "Destination folder",
		options: func() []folderDestination {
			dests := make([]folderDestination, len(v.folderMove.candidates))
			for i, c := range v.folderMove.candidates {
				dests[i] = folderDestination{ref: c.Reference(), label: c.DisplayName()}
			}
			return dests
		},
		selected: func() int { return v.folderMove.selectedIdx },
		choose:   func(i int) { v.folderMove.selectedIdx = i },
		focus:    func() *components.FocusGroup[domainshared.FolderID] { return &v.folderMove.destinationFocus },
	})
}

type destinationList struct {
	id, label string
	options   func() []folderDestination
	selected  func() int
	choose    func(i int)
	focus     func() *components.FocusGroup[domainshared.FolderID]
}

func (v *View) buildDestinationList(list destinationList) {
	options := ui.NewMemoFunc(live(v, list.options), slices.Equal[[]folderDestination])
	place := func(ref domainmail.FolderReference) int {
		return slices.IndexFunc(options.Get(), func(d folderDestination) bool { return d.ref == ref })
	}
	navigate := func(move components.ListNavigation) {
		dests := options.Peek()
		if target, ok := move.Target(list.selected(), len(dests)); ok {
			list.choose(target)
			list.focus().Focus(dests[target].ref.FolderID())
		}
	}
	ui.ScrollView().Key(list.id + "-scroll").Style(s.MaxHeight(240)).Children(func() {
		components.ListBox(components.ListBoxSpec{
			ID:    list.id,
			Label: list.label,
			OnNavigate: func(move components.ListNavigation) {
				v.commit(func() { navigate(move) })
			},
		}, func() {
			ui.For(options, func(d folderDestination) domainmail.FolderReference { return d.ref }, func(d folderDestination) {
				index := func() int { return place(d.ref) }
				selected := live(v, func() bool { return index() == list.selected() })
				components.ListOption(components.ListOptionSpec{
					ID:       d.ref.FolderID().Value(),
					Label:    components.Fixed(d.label),
					Index:    index,
					Count:    func() int { return len(options.Get()) },
					Selected: selected,
					TabStop: live(v, func() bool {
						return selected() || (list.selected() == components.NoSelection && index() == 0)
					}),
					Focus:      list.focus().Target(d.ref.FolderID()),
					OnActivate: v.act(func() { list.choose(place(d.ref)) }),
				}, func() {
					ui.Text(d.label).Style(s.SingleLine(true))
				})
			})
		})
	})
}

type folderDialogStatus struct {
	status                 folderMutationKind
	errMessage, pendingMsg string
}

func (v *View) buildFolderDialogStatus(id string, read func() folderDialogStatus) {
	v.notice(func() (components.InfoBarSpec, bool) {
		st := read()
		switch st.status {
		case folderMutPending:
			return components.InfoBarSpec{ID: id, Tone: theme.ToneInfo, Message: st.pendingMsg}, true
		case folderMutFailed, folderMutNeedsSync, folderMutOutcomeUnknown, folderMutStaleHierarchy:
			spec := components.InfoBarSpec{
				ID:              id,
				Tone:            theme.ToneError,
				Message:         st.errMessage,
				Alert:           true,
				AccessibleLabel: st.errMessage,
			}
			if v.folderFeedbackPerm {
				spec.Icon = icons.ShieldWarning
				spec.ActionLabel = "Review permissions…"
				spec.OnAction = v.requestMailWritePermission
			}
			return spec, st.errMessage != ""
		default:
			return components.InfoBarSpec{}, false
		}
	})
}
