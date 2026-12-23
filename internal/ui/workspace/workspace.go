package workspace

import (
	"context"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
)

var allDestinations = []Destination{
	DestinationMail,
	DestinationCalendar,
	DestinationSettings,
}

// Workspace is the root view of Einfach Mail, coordinating destination
// navigation, settings, account setup, and the single shared AccountSession.
//
// The state is plain fields, changed only on the main thread and only through
// commit. Bindings read it through live or derive.
type Workspace struct {
	accountView     *uiaccount.View
	settingsView    *uisettings.View
	sessionFactory  SessionOpener
	session         *appaccount.AccountSession
	sessionOpenErr  error
	signatureEditor *uimail.SignatureEditor
	signatureOwner  *appaccount.AccountSession
	destination     Destination
	activePane      FeaturePane
	mailFactory     MailViewFactory
	calendarFactory CalendarViewFactory
	// clearNotifications removes shown desktop notifications; nil does nothing.
	clearNotifications func()

	// pageDest is the destination of activePane, which stays mounted under
	// the Settings dialog.
	pageDest Destination
	// controls run the title bar's caption buttons.
	controls WindowControls
	// popoutHost opens the Mail pane's pop-out windows.
	popoutHost uimail.PopoutWindowHost
	// unread marks the destinations whose rail item shows the unread dot.
	unread map[Destination]bool

	opening          bool
	openingTarget    Destination
	openGen          uint64
	drawerOpen       bool
	sidebarCollapsed bool
	// shellMode is the navigation mode the shell chose, tracked. Nil until the
	// shell is built.
	shellMode func() components.NavigationMode

	navFocus          components.FocusGroup[Destination]
	drawerToggleFocus components.FocusTarget

	rev components.Revision

	postUIFn func(func())
	// mu guards what background work shares with the workspace: the results
	// that wait, the window they are posted to, and whether Close ran.
	mu      sync.Mutex
	results []result
	window  *ui.Context
	closed  bool
}

// NewWorkspace constructs a Workspace with its Account, Settings, and session
// lifecycle wired together.
func NewWorkspace(opts Options) *Workspace {
	settingsState := uisettings.NewState(opts.SettingsStore)
	settingsState.SetSection(uisettings.SectionAccounts)
	if opts.OnVibrancyChange != nil {
		settingsState.SetVibrancyHandler(opts.OnVibrancyChange)
	}

	w := &Workspace{
		settingsView:    uisettings.NewView(settingsState),
		sessionFactory:  opts.SessionFactory,
		destination:     DestinationSettings,
		mailFactory:     opts.MailViewFactory,
		calendarFactory: opts.CalendarViewFactory,
		postUIFn:        opts.PostUI,
		controls:        opts.WindowControls,
		popoutHost:      opts.PopoutHost,

		clearNotifications: opts.OnClearNotifications,
	}

	w.accountView = uiaccount.NewView(uiaccount.Options{
		Services: uiaccount.Services{
			Workflow:               opts.Workflow,
			SessionFactory:         opts.SessionFactory,
			Microsoft365SetupIssue: opts.Microsoft365SetupIssue,
		},
		Hooks: uiaccount.Hooks{
			OnRestoreStarted:  w.onRestoreStarted,
			OnSignOutRequest:  w.onSignOutRequested,
			OnSignOutFinished: w.onSignOutFinished,
			PostUI:            w.postUI,
		},
		SkipInitialRestore: opts.SkipInitialRestore,
	})
	w.settingsView.SetAccountsSection(uisettings.AccountsSection{BuildBody: w.buildAccountsSectionBody})
	return w
}

// Account returns the underlying Accounts view, shown as the Settings > Accounts section.
func (w *Workspace) Account() *uiaccount.View { return w.accountView }

// Settings returns the underlying Settings view.
func (w *Workspace) Settings() *uisettings.View { return w.settingsView }

// Destination returns the currently active destination.
func (w *Workspace) Destination() Destination { return w.destination }

// Session returns the retained AccountSession, if one has been opened.
func (w *Workspace) Session() *appaccount.AccountSession { return w.session }

// SessionOpenError returns any error encountered opening the AccountSession.
func (w *Workspace) SessionOpenError() error { return w.sessionOpenErr }

// NavigationDisabledReason returns a non-empty reason if dest cannot be opened right now.
func (w *Workspace) NavigationDisabledReason(dest Destination) string {
	if w.opening {
		return "Wait for the current section to finish opening."
	}
	if w.activePane != nil && !w.activePane.CanNavigateAway() {
		return "Wait for the current update to finish before switching sections."
	}
	if dest == DestinationSettings {
		return ""
	}
	if reason := w.accountView.NavigationDisabledReason(); reason != "" {
		return reason
	}
	if dest == DestinationCalendar && !w.accountView.CalendarIsAvailable() {
		return "Calendar is unavailable for this account."
	}
	return ""
}

// NavigateTo switches to dest when enabled, keeping the shared AccountSession
// alive across Mail, Calendar, and Settings. Settings opens as a dialog over
// the mounted pane, which stays as it is; choosing the destination that pane
// shows closes the dialog without reloading it.
func (w *Workspace) NavigateTo(dest Destination) {
	w.commit(func() { w.navigateTo(dest) })
}

func (w *Workspace) navigateTo(dest Destination) {
	if w.isClosed() {
		return
	}
	if w.destination == dest && !w.opening {
		return
	}
	if w.NavigationDisabledReason(dest) != "" {
		return
	}
	w.drawerOpen = false
	switch dest {
	case DestinationSettings:
		w.destination = dest
	case DestinationMail, DestinationCalendar:
		if w.activePane != nil && w.pageDest == dest && !w.opening {
			w.destination = dest
			return
		}
		w.closeActivePane()
		w.openAccountContent(dest)
	}
}

// CloseSettings closes the Settings dialog. It shows the pane under the
// dialog as it was, or Mail when nothing is under it. It does nothing while
// the dialog cannot close, so a user with no account, or one whose account is
// busy, is never left on a blank screen.
func (w *Workspace) CloseSettings() {
	if w.destination != DestinationSettings || !w.canCloseSettings() {
		return
	}
	w.commit(func() {
		if w.activePane != nil {
			w.destination = w.pageDest
			return
		}
		w.navigateTo(DestinationMail)
	})
}

// canCloseSettings reports whether the Settings dialog may close: something is
// under it, or the connected account can open Mail.
func (w *Workspace) canCloseSettings() bool {
	if w.opening {
		return false
	}
	return w.activePane != nil || w.accountView.NavigationDisabledReason() == ""
}

// toggleSettings opens the Settings dialog, or closes it when it is open.
func (w *Workspace) toggleSettings() {
	if w.destination == DestinationSettings {
		w.CloseSettings()
		return
	}
	w.NavigateTo(DestinationSettings)
}

// SidebarCollapsed reports whether the user collapsed the sidebar.
func (w *Workspace) SidebarCollapsed() bool { return w.sidebarCollapsed }

// ToggleSidebar collapses or expands the sidebar in a wide window, and opens
// or closes its drawer in a narrow one.
func (w *Workspace) ToggleSidebar() {
	if w.destination == DestinationSettings {
		return
	}
	if w.mode() != components.NavRail {
		w.commit(func() { w.sidebarCollapsed = !w.sidebarCollapsed })
		return
	}
	if w.drawerOpen {
		w.closeDrawer()
		return
	}
	w.commit(func() { w.drawerOpen = true })
}

// mode returns the navigation mode of the shell, tracked.
func (w *Workspace) mode() components.NavigationMode {
	if w.shellMode == nil {
		return components.NavExpanded
	}
	return w.shellMode()
}

// SetUnread shows or hides the unread dot on dest's rail item.
func (w *Workspace) SetUnread(dest Destination, has bool) {
	if w.unread[dest] == has {
		return
	}
	w.commit(func() {
		if w.unread == nil {
			w.unread = map[Destination]bool{}
		}
		w.unread[dest] = has
	})
}

// showAccountsSection switches to Settings > Accounts, where account status,
// permission review, and cache errors are surfaced.
func (w *Workspace) showAccountsSection() {
	w.destination = DestinationSettings
	w.settingsView.State().SetSection(uisettings.SectionAccounts)
}

func (w *Workspace) closeActivePane() {
	if w.activePane != nil {
		w.activePane.Close()
		w.activePane = nil
		w.pageDest = 0
	}
}

func (w *Workspace) openAccountContent(target Destination) {
	acc, ok := w.accountView.ConnectedAccount()
	if !ok {
		return
	}
	if w.session != nil && w.session.AccountID() == acc.Profile.ID() {
		w.sessionOpenErr = nil
		w.mountAccountPane(target, acc, w.session)
		w.destination = target
		return
	}
	w.releaseSession()
	if w.sessionFactory == nil {
		return
	}

	w.showAccountsSection()
	w.beginSessionOpen(target, acc)
}

// beginSessionOpen opens acc's session off the UI thread. It is the one place
// that calls OpenSession, so Mail, Calendar and Settings share one session per
// account, and w.opening keeps a second open from starting while it runs.
func (w *Workspace) beginSessionOpen(target Destination, acc appaccount.ConnectedAccount) {
	w.opening = true
	w.openingTarget = target
	w.openGen++
	gen := w.openGen
	w.sessionOpenErr = nil
	w.accountView.SetWorkspaceOpening(true)
	w.accountView.ClearCacheRemovalError()

	factory := w.sessionFactory
	accountID := acc.Profile.ID()
	go func() {
		session, err := factory.OpenSession(context.Background(), accountID)
		w.post(result{
			run:     func() { w.finishOpenContent(gen, target, acc, session, err) },
			discard: func() { closeDiscardedSession(session) },
		})
	}()
}

// followSettingsSession calls ensureSettingsSession when the window is made and
// each time the account or the workspace changes so that a session is missing.
func (w *Workspace) followSettingsSession() {
	ui.Watch(live(w, func() domainshared.AccountID {
		acc, _ := w.missingSettingsSession()
		return acc.Profile.ID()
	}), func(_, _ domainshared.AccountID) { w.ensureSettingsSession() })
}

// ensureSettingsSession opens the connected account's session while Settings
// is showing, so the signature editor has its cache without opening Mail. It
// mounts no pane and starts no sync.
func (w *Workspace) ensureSettingsSession() {
	acc, missing := w.missingSettingsSession()
	if !missing {
		return
	}
	w.commit(func() {
		w.releaseSession()
		w.beginSessionOpen(DestinationSettings, acc)
	})
}

// missingSettingsSession returns the connected account when Settings is showing
// without its session. None is missing while one is opening, after a failed
// open (Mail or Calendar retry it), while a sign-out cache error is on screen,
// or once the workspace is closed.
func (w *Workspace) missingSettingsSession() (appaccount.ConnectedAccount, bool) {
	acc, ok := w.accountView.ConnectedAccount()
	if !ok || w.destination != DestinationSettings || w.opening || w.sessionFactory == nil ||
		w.sessionOpenErr != nil || w.accountView.CacheRemovalError() != nil || w.isClosed() {
		return appaccount.ConnectedAccount{}, false
	}
	if w.session != nil && w.session.AccountID() == acc.Profile.ID() {
		return appaccount.ConnectedAccount{}, false
	}
	return acc, true
}

func (w *Workspace) finishOpenContent(
	gen uint64,
	target Destination,
	acc appaccount.ConnectedAccount,
	session *appaccount.AccountSession,
	err error,
) {
	if gen != w.openGen || !w.opening || w.openingTarget != target || !w.accountView.IsConnectedTo(acc.Profile.ID()) {
		closeDiscardedSession(session)
		return
	}
	w.commit(func() {
		w.opening = false
		w.accountView.SetWorkspaceOpening(false)
		if err != nil {
			w.sessionOpenErr = err
			w.showAccountsSection()
			return
		}
		w.session = session
		if target == DestinationSettings {
			return
		}
		w.mountAccountPane(target, acc, session)
		w.destination = target
	})
}

func (w *Workspace) mountAccountPane(
	target Destination,
	acc appaccount.ConnectedAccount,
	session *appaccount.AccountSession,
) {
	args := FeatureViewArgs{
		Account: acc,
		Session: session,
		RequestPermission: func(req appaccount.PermissionRequest) {
			w.reviewPermission(req)
		},
		PostUI:           w.postUI,
		NotificationMode: w.notificationDetail,
		SidebarCollapsed: func() bool { return w.mode() != components.NavExpanded },
		ToggleSidebar:    w.ToggleSidebar,
		CloseDrawer:      w.dismissDrawer,
		Covered:          w.paneCovered,

		BuildSidebarToggle: w.buildSidebarToggle,
		SetUnread:          func(has bool) { w.SetUnread(target, has) },
		PopoutHost:         w.popoutHost,
	}
	w.pageDest = target
	switch target {
	case DestinationMail:
		if w.mailFactory != nil {
			w.activePane = w.mailFactory(args)
			return
		}
	case DestinationCalendar:
		if w.calendarFactory != nil {
			w.activePane = w.calendarFactory(args)
			return
		}
	}
	w.activePane = &placeholderPane{kind: target, account: acc}
}

func (w *Workspace) reviewPermission(req appaccount.PermissionRequest) {
	w.commit(func() {
		w.closeActivePane()
		w.showAccountsSection()
		w.accountView.SetWorkspaceOpening(false)
		w.accountView.PreparePermissionReview(req)
	})
}

// notificationDetail maps the Settings choice to what a notification may show.
func (w *Workspace) notificationDetail() appmail.NotificationDetail {
	switch w.settingsView.State().NotificationPreference() {
	case uisettings.NotificationSenderAndSubject:
		return appmail.NotificationSenderAndSubject
	case uisettings.NotificationOff:
		return appmail.NotificationOff
	default:
		return appmail.NotificationPrivate
	}
}

// clearShownNotifications removes notifications that name an account the
// app is about to disconnect or stop showing.
func (w *Workspace) clearShownNotifications() {
	if w.clearNotifications != nil {
		w.clearNotifications()
	}
}

func (w *Workspace) onRestoreStarted() {
	w.commit(func() {
		w.clearShownNotifications()
		w.closeActivePane()
		w.releaseSession()
		w.sessionOpenErr = nil
	})
}

func (w *Workspace) onSignOutRequested() {
	if w.opening {
		return
	}
	w.commit(func() {
		w.clearShownNotifications()
		w.closeActivePane()
		w.showAccountsSection()
		w.sessionOpenErr = nil
		w.accountView.SetWorkspaceOpening(false)
		var remover appaccount.AccountCacheRemover
		if w.session != nil {
			remover = w.session
		}
		w.accountView.SignOut(remover)
	})
}

func (w *Workspace) onSignOutFinished(disposition uiaccount.SignOutDisposition) {
	if disposition == uiaccount.SignOutRelease {
		w.commit(w.releaseSession)
	}
}

// releaseSession closes the retained session's cache handle and forgets it.
// Every place that drops or replaces w.session goes through it, so a handle
// never outlives its session and blocks a later cache removal with
// ErrCacheInUse. Closing deletes nothing, and it is harmless after sign-out
// removed the cache through the session.
func (w *Workspace) releaseSession() {
	// The unread dots and the signature are those of the account being dropped.
	clear(w.unread)
	w.closeSignatureEditor()
	if w.session == nil {
		return
	}
	_ = w.session.Close()
	w.session = nil
}

// closeDiscardedSession releases a session that finished opening after the
// workspace stopped waiting for it.
func closeDiscardedSession(session *appaccount.AccountSession) {
	if session != nil {
		_ = session.Close()
	}
}

// Close releases the application's resources when it quits: the mounted pane
// and the session's cache handle. An open that finishes later, or whose result
// still waits, is closed instead of used. Call it on the UI thread after the
// window has closed.
func (w *Workspace) Close() {
	w.commit(func() {
		w.discardResults()
		w.clearShownNotifications()
		w.closeActivePane()
		w.releaseSession()
		w.opening = false
		w.openGen++
	})
}

// Build builds the root Workspace shell: the title bar, the app rail, the
// sidebar and the active pane, the compact-mode drawer, the Settings dialog
// and the status toasts.
func (w *Workspace) Build() {
	w.attach()
	// Draw every popup menu of the window, including toolbar overflow and
	// text-input editing menus, in-window with the app theme.
	ui.Current().SetMenuPresentation(ui.PopoverMenus)
	w.settingsView.State().Install()
	w.bindShortcuts()

	components.Shell(components.ShellSpec{
		TranslucentNav:   w.settingsView.State().TranslucentNav,
		SidebarCollapsed: live(w, func() bool { return w.sidebarCollapsed }),
		TitleBar: func(mode func() components.NavigationMode) {
			// The title bar builds first, so everything after it follows mode.
			w.shellMode = mode
			w.buildTitleBar(w.buildSidebarToggle)
		},
		Rail:       w.buildRail,
		Navigation: w.buildSidebar,
		// The drawer goes before the sidebar comes, as the window widens: they
		// hold the same controls.
		HideNavigation: live(w, func() bool { return !w.hasSidebar() || w.drawerOpen }),
		Content:        w.buildContent,
	})
	w.closeDrawerInWideWindow()
	ui.Show(derive(w, w.drawerShows), w.buildDrawerOverlay)
	ui.Show(derive(w, w.settingsShows), w.buildSettingsDialog)
	w.followSettingsSession()
	components.FeedbackHost()
}

func (w *Workspace) settingsShows() bool { return w.destination == DestinationSettings }

func (w *Workspace) buildSettingsDialog() {
	w.settingsView.BuildDialog(uisettings.DialogSpec{
		CanClose:  live(w, w.canCloseSettings),
		OnClose:   w.CloseSettings,
		Shortcuts: w.shortcuts(),
		TopInset:  theme.Length(theme.TitleBarHeight),
		TitleBar:  func() { w.buildTitleBar(nil) },
	})
}

// shortcuts are the window's destination shortcuts: Cmd+1 Mail, Cmd+2
// Calendar, Cmd+3 Settings and Cmd+, to open or close Settings.
func (w *Workspace) shortcuts() []uisettings.DialogShortcut {
	return []uisettings.DialogShortcut{
		{Mods: ui.Cmd, Key: ui.Key1, Run: func() { w.NavigateTo(DestinationMail) }},
		{Mods: ui.Cmd, Key: ui.Key2, Run: func() { w.NavigateTo(DestinationCalendar) }},
		{Mods: ui.Cmd, Key: ui.Key3, Run: func() { w.NavigateTo(DestinationSettings) }},
		{Mods: ui.Cmd, Key: ui.KeyComma, Run: w.toggleSettings},
	}
}

func (w *Workspace) bindShortcuts() {
	for _, sc := range w.shortcuts() {
		ui.Shortcut(sc.Mods, sc.Key, sc.Run)
	}
}

// paneOwnsSidebarToggle reports whether the mounted pane builds the sidebar
// toggle in its own header strip, so the title bar must not show a second one.
func (w *Workspace) paneOwnsSidebarToggle() bool {
	owner, ok := w.activePane.(SidebarToggleOwner)
	return ok && owner.OwnsSidebarToggle()
}

// hasSidebar reports whether the mounted pane has a sidebar to show.
func (w *Workspace) hasSidebar() bool { return w.activePane != nil }

// buildTitleBar builds the title bar: the sidebar toggle when the pane has a
// sidebar, the destination title and the caption buttons. The Settings dialog
// builds a second one over the first, with a nil toggle.
func (w *Workspace) buildTitleBar(toggle func()) {
	components.TitleBar(components.TitleBarSpec{
		ID:          "workspace-title-bar",
		Title:       live(w, func() string { return w.windowTitle(w.mode()) }),
		Leading:     toggle,
		HideLeading: live(w, func() bool { return !w.titleBarHasToggle() }),
		Maximized:   w.controls.IsMaximized,
		OnMinimize:  w.controls.Minimize,
		OnMaximize:  w.controls.ToggleMaximize,
		OnRestore:   w.controls.ToggleMaximize,
		OnClose:     w.controls.Close,
	})
}

// titleBarHasToggle reports whether the title bar shows the sidebar toggle. It
// would change the pane behind the Settings dialog, so it waits until that
// closes.
func (w *Workspace) titleBarHasToggle() bool {
	return w.hasSidebar() && w.destination != DestinationSettings && !w.paneOwnsSidebarToggle()
}

// windowTitle names the destination in the title bar. While the sidebar that
// would name the open folder is hidden, the title carries the folder as well.
func (w *Workspace) windowTitle(mode components.NavigationMode) string {
	if w.destination == DestinationSettings {
		return DestinationSettings.String()
	}
	title := w.destination.String()
	if titler, ok := w.activePane.(FolderTitler); ok && mode != components.NavExpanded {
		if folder := titler.FolderTitle(); folder != "" {
			title += " · " + folder
		}
	}
	return title
}

// buildSidebarToggle builds the button that hides or shows the sidebar in a
// wide window and opens its drawer in a narrow one.
func (w *Workspace) buildSidebarToggle() {
	components.GlassIconButton(func() components.GlassPillAction {
		action := components.GlassPillAction{
			ID:      "sidebar-toggle",
			Label:   "Hide sidebar",
			Icon:    icons.SidebarCollapse,
			Focus:   &w.drawerToggleFocus,
			OnClick: w.ToggleSidebar,
		}
		switch w.mode() {
		case components.NavCollapsed:
			action.Label, action.Icon = "Show sidebar", icons.SidebarExpand
		case components.NavRail:
			action.Label, action.Icon = "Open navigation", icons.Menu
		}
		return action
	})
}

// buildRail builds the app rail: Mail and Calendar at the top and Settings at
// the bottom, lit while the Settings dialog is open.
func (w *Workspace) buildRail() {
	items := func(dests ...Destination) func() []components.AppRailItem {
		return live(w, func() []components.AppRailItem {
			rail := make([]components.AppRailItem, len(dests))
			for i, dest := range dests {
				rail[i] = w.railItem(dest)
			}
			return rail
		})
	}
	components.AppRail(components.AppRailSpec{
		ID:     "workspace-rail",
		Label:  "Destinations",
		Top:    items(DestinationMail, DestinationCalendar),
		Bottom: items(DestinationSettings),
	})
}

func (w *Workspace) railItem(dest Destination) components.AppRailItem {
	return components.AppRailItem{
		ID:          dest.navID(),
		Label:       dest.String(),
		Icon:        destinationIcon(dest),
		Selected:    w.selectedDestination() == dest,
		HasUnread:   w.unread[dest],
		Unavailable: w.NavigationDisabledReason(dest),
		Focus:       w.navFocus.Target(dest),
		OnClick:     func() { w.NavigateTo(dest) },
	}
}

// buildSidebar builds the sidebar: the active account and the pane's own
// navigation.
func (w *Workspace) buildSidebar() {
	ui.DynamicOn(derive(w, w.accountIdentity).Get, buildAccountIdentity)
	w.eachPane(FeaturePane.BuildNavigation)
}

// eachPane builds the mounted pane's part, and builds it anew when another pane
// takes its place.
func (w *Workspace) eachPane(build func(FeaturePane)) {
	ui.DynamicOn(derive(w, func() FeaturePane { return w.activePane }).Get, func(pane FeaturePane) {
		if pane != nil {
			build(pane)
		}
	})
}

// closeDrawerInWideWindow closes a drawer left open when the window gets wide
// enough to show the sidebar.
func (w *Workspace) closeDrawerInWideWindow() {
	ui.Watch(w.mode, func(mode, _ components.NavigationMode) {
		if mode != components.NavRail && w.drawerOpen {
			w.dismissDrawer()
		}
	})
}

func (w *Workspace) paneCovered() bool { return w.settingsShows() || w.drawerShows() }

func (w *Workspace) drawerShows() bool {
	return w.mode() == components.NavRail && w.drawerOpen && w.hasSidebar()
}

func (w *Workspace) buildDrawerOverlay() {
	ui.Overlay(func() {
		ui.Row().Key("workspace-nav-backdrop").
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(theme.Of().Overlay)).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, w.closeDrawer).
			Children(func() { w.buildDrawerPanel().OnPressOutside(w.closeDrawer) })
	})
}

// buildDrawerPanel slides the sidebar over the content, beside the rail.
func (w *Workspace) buildDrawerPanel() ui.Element {
	p := theme.Of()
	fill := func() s.Color {
		if theme.Translucent(w.settingsView.State().TranslucentNav()) {
			return p.NavigationTint()
		}
		return p.Navigation
	}
	return ui.Column().Key("workspace-nav-drawer").
		Style(
			s.MarginStart(theme.Length(components.RailWidth)), s.Width(components.ExpandedPaneWidth), s.Height(s.Fill),
			s.Background(fill), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0),
		).
		Role(ui.RoleNavigation).
		Label("Expanded navigation").
		Children(func() {
			ui.Row().Style(s.Padding(theme.SpaceS)).Children(func() {
				components.NavItem(components.NavItemSpec{
					ID:       "nav-pane-close",
					Label:    components.Fixed("Close navigation"),
					Icon:     icons.Menu,
					IconOnly: true,
					OnClick:  w.closeDrawer,
				}).AutoFocus()
			})
			w.buildSidebar()
		})
}

// closeDrawer closes the drawer and returns the focus to the button that opens
// it.
func (w *Workspace) closeDrawer() {
	w.dismissDrawer()
	w.drawerToggleFocus.Focus()
}

// dismissDrawer closes the drawer and leaves the focus to the caller.
func (w *Workspace) dismissDrawer() {
	w.commit(func() { w.drawerOpen = false })
}

// accountIdentity is what the sidebar says of the active account. The zero
// value means there is none.
type accountIdentity struct {
	label string
	// mailbox is the address, when it is not the label already.
	mailbox string
}

func (w *Workspace) accountIdentity() accountIdentity {
	profile, ok := w.accountView.NavigationProfile()
	if !ok {
		return accountIdentity{}
	}
	id := accountIdentity{label: profile.Label()}
	if mailbox, ok := profile.Mailbox().Get(); ok && mailbox.Address() != id.label {
		id.mailbox = mailbox.Address()
	}
	return id
}

func buildAccountIdentity(id accountIdentity) {
	if id == (accountIdentity{}) {
		return
	}
	ui.Row().Key("active-account-identity").
		Role(ui.RoleGroup).
		Label("Active account: "+id.label).
		Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceM), s.Align(s.Center)).
		Children(func() {
			ui.Avatar(id.label, nil)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(id.label).Style(s.FontWeight(s.Bold), s.SingleLine(true))
				if id.mailbox != "" {
					ui.Text(id.mailbox).
						Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted), s.SingleLine(true))
				}
			})
		})
}

func (w *Workspace) selectedDestination() Destination {
	if w.opening {
		return w.openingTarget
	}
	return w.destination
}

// buildContent builds the mounted pane, which stays under the Settings dialog.
// With no pane there is nothing under the dialog to show.
func (w *Workspace) buildContent(mode func() components.NavigationMode) {
	w.eachPane(func(pane FeaturePane) { pane.BuildContent(mode) })
}

// buildAccountsSectionBody builds the Settings > Accounts body: the session
// open error and opening status above the account content.
func (w *Workspace) buildAccountsSectionBody() {
	ui.Show(derive(w, func() bool { return w.sessionOpenErr != nil }), func() {
		components.InfoBar(live(w, func() components.InfoBarSpec {
			message := uiaccount.CacheOpenErrorMessage(w.sessionOpenErr)
			return components.InfoBarSpec{
				ID:              "account-cache-error",
				Tone:            theme.ToneError,
				Message:         message,
				Alert:           true,
				AccessibleLabel: message,
			}
		}))
	})
	ui.DynamicOn(derive(w, w.openingLabel).Get, buildOpeningStatus)
	w.accountView.BuildBody()
	ui.DynamicOn(derive(w, w.signatureSession).Get, w.buildSignatureSection)
}

// openingLabel says what is opening, or "" when nothing is.
func (w *Workspace) openingLabel() string {
	switch {
	case !w.opening:
		return ""
	case w.openingTarget == DestinationCalendar:
		return "Opening calendar…"
	case w.openingTarget == DestinationSettings:
		return "Opening account…"
	default:
		return "Opening mail…"
	}
}

func buildOpeningStatus(label string) {
	if label == "" {
		return
	}
	ui.Row().Key("workspace-opening-status").
		Style(s.Gap(theme.SpaceS), s.Align(s.Center)).
		Role(ui.RoleStatus).
		Label(label).
		Children(func() {
			ui.Spinner().Label(label)
			ui.Text(label)
		})
}

// signatureSession is the open session of the connected account, whose
// encrypted cache holds the signature, or nil. While the session opens or fails
// to open there is nothing to edit, and the error state says why.
func (w *Workspace) signatureSession() *appaccount.AccountSession {
	acc, connected := w.accountView.ConnectedAccount()
	if !connected || w.opening || w.session == nil || w.session.AccountID() != acc.Profile.ID() {
		return nil
	}
	return w.session
}

// buildSignatureSection builds the signature editor of session below the
// account card. The editor outlives the section, so a draft is kept while the
// dialog is closed.
func (w *Workspace) buildSignatureSection(session *appaccount.AccountSession) {
	if session == nil {
		w.closeSignatureEditor()
		return
	}
	if w.signatureEditor == nil || w.signatureOwner != session {
		w.closeSignatureEditor()
		w.signatureOwner = session
		w.signatureEditor = uimail.NewSignatureEditor(uimail.SignatureEditorOptions{
			Workflow: session.Mail(),
			PostUI:   w.postUI,
		})
	}
	w.signatureEditor.Build()
}

func (w *Workspace) closeSignatureEditor() {
	if w.signatureEditor != nil {
		w.signatureEditor.Close()
	}
	w.signatureEditor, w.signatureOwner = nil, nil
}

func destinationIcon(dest Destination) *ui.SVG {
	switch dest {
	case DestinationMail:
		return icons.Envelope
	case DestinationCalendar:
		return icons.Calendar
	default:
		return icons.Settings
	}
}
