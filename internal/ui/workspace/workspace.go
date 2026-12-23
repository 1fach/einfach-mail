package workspace

import (
	"context"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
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

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
// Workspace is the root view of Einfach Mail, coordinating destination
// navigation, settings, account setup, and the single shared AccountSession.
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

	opening            bool
	openingTarget      Destination
	openGen            uint64
	drawerOpen         bool
	restoreToggleFocus bool
	sidebarCollapsed   bool
	// mode is the navigation mode the last build chose.
	mode components.NavigationMode

	navFocus          components.FocusGroup[Destination]
	drawerToggleFocus ui.Handle

	mu             sync.Mutex
	servicesReady  bool
	uiServices     ui.Services
	pendingUpdates []func()
	postUIFn       func(func())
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
	if w.activePane != nil {
		w.destination = w.pageDest
		return
	}
	w.NavigateTo(DestinationMail)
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
	if w.mode == components.NavRail {
		if w.drawerOpen {
			w.closeDrawer()
			return
		}
		w.drawerOpen = true
		return
	}
	w.sidebarCollapsed = !w.sidebarCollapsed
}

// SetUnread shows or hides the unread dot on dest's rail item.
func (w *Workspace) SetUnread(dest Destination, has bool) {
	if w.unread == nil {
		w.unread = map[Destination]bool{}
	}
	w.unread[dest] = has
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
		w.postUI(func() {
			w.finishOpenContent(gen, target, acc, session, err)
		})
	}()
}

// ensureSettingsSession opens the connected account's session while Settings
// is showing, so the signature editor has its cache without opening Mail. It
// mounts no pane and starts no sync. It does nothing while a session is open
// or opening, after a failed open (Mail or Calendar retry it), or while a
// sign-out cache error is on screen.
func (w *Workspace) ensureSettingsSession() {
	acc, ok := w.accountView.ConnectedAccount()
	if !ok || w.destination != DestinationSettings || w.opening || w.sessionFactory == nil ||
		w.sessionOpenErr != nil || w.accountView.CacheRemovalError() != nil {
		return
	}
	if w.session != nil && w.session.AccountID() == acc.Profile.ID() {
		return
	}
	w.releaseSession()
	w.beginSessionOpen(DestinationSettings, acc)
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
		SidebarCollapsed: func() bool { return w.mode != components.NavExpanded },
		ToggleSidebar:    w.ToggleSidebar,
		BuildSidebarToggle: func() {
			w.buildSidebarToggle(w.mode)
		},
		SetUnread:  func(has bool) { w.SetUnread(target, has) },
		PopoutHost: w.popoutHost,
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
	w.closeActivePane()
	w.showAccountsSection()
	w.accountView.SetWorkspaceOpening(false)
	w.accountView.PreparePermissionReview(req)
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
	w.clearShownNotifications()
	w.closeActivePane()
	w.releaseSession()
	w.sessionOpenErr = nil
}

func (w *Workspace) onSignOutRequested() {
	if w.opening {
		return
	}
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
}

func (w *Workspace) onSignOutFinished(disposition uiaccount.SignOutDisposition) {
	if disposition == uiaccount.SignOutRelease {
		w.releaseSession()
	}
}

// releaseSession closes the retained session's cache handle and forgets it.
// Every place that drops or replaces w.session goes through it, so a handle
// never outlives its session and blocks a later cache removal with
// ErrCacheInUse. Closing deletes nothing, and it is harmless after sign-out
// removed the cache through the session.
func (w *Workspace) releaseSession() {
	// The unread dots describe the account being dropped.
	clear(w.unread)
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
// and the session's cache handle. An open that finishes later is discarded
// and closed. Call it on the UI thread after the window has closed.
func (w *Workspace) Close() {
	w.clearShownNotifications()
	w.closeActivePane()
	w.releaseSession()
	w.opening = false
	w.openGen++
}

// Build renders the root Workspace shell: the title bar, the app rail, the
// sidebar and the active pane, the compact-mode drawer, the Settings dialog
// and the status toasts.
func (w *Workspace) Build() {
	c := ui.Current()
	w.captureServices()
	w.flushUpdates()
	// Draw every popup menu of the window, including toolbar overflow and
	// text-input editing menus, in-window with the app theme.
	c.SetMenuPresentation(ui.PopoverMenus)
	w.settingsView.State().Apply()
	w.bindShortcuts()
	w.ensureSettingsSession()

	if w.restoreToggleFocus {
		w.restoreToggleFocus = false
		w.drawerToggleFocus.Focus()
	}

	translucent := w.settingsView.State().Settings().TranslucentNav
	spec := components.ShellSpec{
		TranslucentNav:   translucent,
		SidebarCollapsed: w.sidebarCollapsed,
		TitleBar:         func(mode components.NavigationMode) { w.buildTitleBar(mode) },
		Rail:             func() { w.buildRail() },
		Content: func(m components.NavigationMode) {
			w.buildContent(m)
		},
	}
	if w.hasSidebar() {
		spec.Navigation = func(components.NavigationMode) { w.buildSidebar(components.NavExpanded) }
	}
	w.mode = components.Shell(spec)

	if w.mode != components.NavRail && w.drawerOpen {
		w.drawerOpen = false
	}
	if w.mode == components.NavRail && w.drawerOpen && w.hasSidebar() {
		w.buildDrawerOverlay(translucent)
	}
	if w.destination == DestinationSettings {
		w.settingsView.BuildDialog(uisettings.DialogSpec{
			CanClose:  w.canCloseSettings(),
			OnClose:   w.CloseSettings,
			Shortcuts: w.shortcuts(),
			TopInset:  theme.Scaled(theme.TitleBarHeight),
		})
	}
	components.FeedbackHost()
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
	c := ui.Current()
	for _, sc := range w.shortcuts() {
		// TODO(mygo 1.0): c.OnWindowShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown
		c.OnWindowShortcut(sc.Mods, sc.Key, sc.Run)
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
// sidebar, the destination title and the caption buttons.
func (w *Workspace) buildTitleBar(mode components.NavigationMode) {
	spec := components.TitleBarSpec{
		ID:         "workspace-title-bar",
		Title:      w.windowTitle(mode),
		OnMinimize: w.controls.Minimize,
		OnMaximize: w.controls.ToggleMaximize,
		OnRestore:  w.controls.ToggleMaximize,
		OnClose:    w.controls.Close,
	}
	if w.controls.IsMaximized != nil {
		spec.Maximized = w.controls.IsMaximized()
	}
	// The title bar stays reachable over the Settings dialog, but the sidebar
	// toggle would change the pane behind it, so it waits until Settings closes.
	if w.hasSidebar() && w.destination != DestinationSettings && !w.paneOwnsSidebarToggle() {
		spec.Leading = func() { w.buildSidebarToggle(mode) }
	}
	components.TitleBar(spec)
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
func (w *Workspace) buildSidebarToggle(mode components.NavigationMode) {
	action := components.GlassPillAction{
		ID:      "sidebar-toggle",
		Label:   "Hide sidebar",
		Icon:    icons.SidebarCollapse,
		Focus:   &w.drawerToggleFocus,
		OnClick: w.ToggleSidebar,
	}
	switch mode {
	case components.NavCollapsed:
		action.Label, action.Icon = "Show sidebar", icons.SidebarExpand
	case components.NavRail:
		action.Label, action.Icon = "Open navigation", icons.Menu
	}
	components.GlassIconButton(action)
}

// buildRail builds the app rail: Mail and Calendar at the top and Settings at
// the bottom, lit while the Settings dialog is open.
func (w *Workspace) buildRail() {
	components.AppRail(components.AppRailSpec{
		ID:     "workspace-rail",
		Label:  "Destinations",
		Top:    []components.AppRailItem{w.railItem(DestinationMail), w.railItem(DestinationCalendar)},
		Bottom: []components.AppRailItem{w.railItem(DestinationSettings)},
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
		Focus:       w.navFocus.Handle(dest),
		OnClick:     func() { w.NavigateTo(dest) },
	}
}

// buildSidebar builds the sidebar: the active account and the pane's own
// navigation.
func (w *Workspace) buildSidebar(mode components.NavigationMode) {
	w.buildAccountIdentityHeader()
	if w.activePane != nil {
		w.activePane.BuildNavigation(mode)
	}
}

func (w *Workspace) buildDrawerOverlay(translucent bool) {
	p := theme.Of()
	navFill := p.Navigation
	if theme.Translucent(translucent) {
		navFill = p.NavigationTint()
	}
	ui.Overlay(func() {
		// TODO(mygo 1.0): .Background(p.Overlay) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		backdrop := ui.Row().Key("workspace-nav-backdrop").
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(p.Overlay)).
			Modal()
		backdrop.Children(func() {
			panel := w.buildDrawerPanel(navFill, p.Divider)
			// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
			if panel.PressedOutside() || backdrop.OverlayShortcut(0, ui.KeyEscape) {
				w.closeDrawer()
			}
		})
	})
}

// buildDrawerPanel slides the sidebar over the content, beside the rail.
func (w *Workspace) buildDrawerPanel(navFill, divider s.Color) ui.Element {
	return ui.Column().Key("workspace-nav-drawer").
		Style(s.MarginStart(theme.Scaled(components.RailWidth)), s.Width(components.ExpandedPaneWidth), s.Height(s.Fill), s.Background(navFill), s.BorderColor(divider), s.BorderWidth(0, 1, 0, 0)).
		Role(ui.RoleNavigation).
		Label("Expanded navigation").
		Children(func() {
			ui.Row().Style(s.Padding(theme.SpaceS)).Children(func() {
				components.NavItem(components.NavItemSpec{
					ID:       "nav-pane-close",
					Label:    "Close navigation",
					Icon:     icons.Menu,
					IconOnly: true,
					OnClick:  w.closeDrawer,
				}).AutoFocus()
			})
			w.buildSidebar(components.NavExpanded)
		})
}

func (w *Workspace) closeDrawer() {
	w.drawerOpen = false
	w.restoreToggleFocus = true
}

func (w *Workspace) buildAccountIdentityHeader() {
	profile, ok := w.accountView.NavigationProfile()
	if !ok {
		return
	}
	p := theme.Of()
	label := profile.Label()
	ui.Row().Key("active-account-identity").
		Role(ui.RoleGroup).
		Label("Active account: "+label).
		Style(s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceM), s.Align(s.Center)).
		Children(func() {
			ui.Avatar(label, nil)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(label).Style(s.FontWeight(s.Bold), s.SingleLine(true))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if mailbox, hasMailbox := profile.Mailbox().Get(); hasMailbox && mailbox.Address() != label {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(mailbox.Address()).
						Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true))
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
func (w *Workspace) buildContent(mode components.NavigationMode) {
	if w.activePane != nil {
		w.activePane.BuildContent(mode)
	}
}

// buildAccountsSectionBody renders the Settings > Accounts body: the session
// open error and opening status above the account content.
func (w *Workspace) buildAccountsSectionBody() {
	if w.sessionOpenErr != nil {
		msg := uiaccount.CacheOpenErrorMessage(w.sessionOpenErr)
		components.InfoBar(components.InfoBarSpec{
			ID:              "account-cache-error",
			Tone:            theme.ToneError,
			Message:         msg,
			Alert:           true,
			AccessibleLabel: msg,
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if w.opening {
		label := "Opening mail…"
		switch w.openingTarget {
		case DestinationCalendar:
			label = "Opening calendar…"
		case DestinationSettings:
			label = "Opening account…"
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
	w.accountView.BuildBody()
	w.buildSignatureSection()
}

// buildSignatureSection renders the signature editor of the open session's
// account below the account card. The signature lives in that session's
// encrypted cache, which ensureSettingsSession opens, so while it opens or
// fails to open there is nothing to edit and the error state says why.
func (w *Workspace) buildSignatureSection() {
	acc, connected := w.accountView.ConnectedAccount()
	if !connected || w.opening {
		w.closeSignatureEditor()
		return
	}
	if w.session == nil || w.session.AccountID() != acc.Profile.ID() {
		w.closeSignatureEditor()
		return
	}
	if w.signatureEditor == nil || w.signatureOwner != w.session {
		w.closeSignatureEditor()
		w.signatureOwner = w.session
		w.signatureEditor = uimail.NewSignatureEditor(uimail.SignatureEditorOptions{
			Workflow: w.session.Mail(),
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

func (w *Workspace) captureServices() {
	c := ui.Current()
	// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	svc := c.Services()
	w.mu.Lock()
	w.uiServices = svc
	w.servicesReady = true
	w.mu.Unlock()
}

func (w *Workspace) flushUpdates() {
	w.mu.Lock()
	if len(w.pendingUpdates) == 0 {
		w.mu.Unlock()
		return
	}
	updates := w.pendingUpdates
	w.pendingUpdates = nil
	w.mu.Unlock()

	for _, fn := range updates {
		fn()
	}
}

func (w *Workspace) postUI(fn func()) {
	if w.postUIFn != nil {
		w.postUIFn(fn)
		return
	}
	w.mu.Lock()
	w.pendingUpdates = append(w.pendingUpdates, fn)
	ready := w.servicesReady
	svc := w.uiServices
	w.mu.Unlock()
	if ready {
		svc.Invalidate()
	}
}
