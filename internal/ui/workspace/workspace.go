package workspace

import (
	"context"
	"sync"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
)

var (
	mailNavIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/>` +
			`</svg>`,
	))
	calendarNavIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<rect width="18" height="18" x="3" y="4" rx="2" ry="2"/><line x1="16" x2="16" y1="2" y2="6"/><line x1="8" x2="8" y1="2" y2="6"/><line x1="3" x2="21" y1="10" y2="10"/>` +
			`</svg>`,
	))
	settingsNavIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<circle cx="12" cy="12" r="3"/>` +
			`<path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1 0 2.83 2 2 0 0 1-2.83 0l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-2 2 2 2 0 0 1-2-2v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83 0 2 2 0 0 1 0-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1-2-2 2 2 0 0 1 2-2h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 0-2.83 2 2 0 0 1 2.83 0l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 2-2 2 2 0 0 1 2 2v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 0 2 2 0 0 1 0 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 2 2 2 2 0 0 1-2 2h-.09a1.65 1.65 0 0 0-1.51 1z"/>` +
			`</svg>`,
	))
	menuNavIcon = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">` +
			`<line x1="4" x2="20" y1="12" y2="12"/><line x1="4" x2="20" y1="6" y2="6"/><line x1="4" x2="20" y1="18" y2="18"/>` +
			`</svg>`,
	))
)

var allDestinations = []Destination{
	DestinationMail,
	DestinationCalendar,
	DestinationSettings,
}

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

	opening            bool
	openingTarget      Destination
	openGen            uint64
	drawerOpen         bool
	restoreToggleFocus bool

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
	w.settingsView.SetAccountsSection(uisettings.AccountsSection{
		Description: w.accountView.HeaderDescription,
		BuildBody:   w.buildAccountsSectionBody,
	})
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
// alive across Mail, Calendar, and Settings.
func (w *Workspace) NavigateTo(dest Destination) {
	if w.destination == dest && !w.opening {
		return
	}
	if w.NavigationDisabledReason(dest) != "" {
		return
	}
	w.closeActivePane()
	w.drawerOpen = false
	switch dest {
	case DestinationSettings:
		w.destination = dest
	case DestinationMail, DestinationCalendar:
		w.openAccountContent(dest)
	}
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
	}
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

// Build renders the root Workspace shell, navigation landmarks, active view,
// and compact-mode navigation overlay.
func (w *Workspace) Build(c *ui.Context) {
	w.captureServices(c)
	w.flushUpdates()
	// Draw every popup menu of the window, including toolbar overflow and
	// text-input editing menus, in-window with the app theme.
	c.SetMenuPresentation(ui.PopoverMenus)
	w.settingsView.State().Apply(c)
	w.bindShortcuts(c)
	w.ensureSettingsSession()

	if w.restoreToggleFocus {
		w.restoreToggleFocus = false
		w.drawerToggleFocus.Focus(c)
	}

	translucent := w.settingsView.State().Settings().TranslucentNav
	mode := components.Shell(c, components.ShellSpec{
		TranslucentNav: translucent,
		Navigation: func(m components.NavigationMode) {
			if m == components.NavExpanded {
				w.buildExpandedNavigation(c)
				return
			}
			w.buildRailNavigation(c)
		},
		Content: func(m components.NavigationMode) {
			w.buildContent(c, m)
		},
	})

	if mode == components.NavExpanded && w.drawerOpen {
		w.drawerOpen = false
	}
	if mode == components.NavRail && w.drawerOpen {
		w.buildDrawerOverlay(c, translucent)
	}
}

func (w *Workspace) bindShortcuts(c *ui.Context) {
	c.OnWindowShortcut(ui.Cmd, ui.Key1, func() { w.NavigateTo(DestinationMail) })
	c.OnWindowShortcut(ui.Cmd, ui.Key2, func() { w.NavigateTo(DestinationCalendar) })
	c.OnWindowShortcut(ui.Cmd, ui.Key3, func() { w.NavigateTo(DestinationSettings) })
}

func (w *Workspace) buildExpandedNavigation(c *ui.Context) {
	w.buildAccountIdentityHeader(c)
	w.buildContextualNavigation(c, components.NavExpanded, nil)
	w.buildDestinationRow(c, "workspace-destination-switcher")
}

func (w *Workspace) buildDestinationRow(c *ui.Context, key string) {
	p := theme.Of(c)
	ui.Row(c.Key(key)).
		Role(ui.RoleGroup).
		Label("Destinations").
		Padding(theme.SpaceS).
		Gap(theme.SpaceXS).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Divider).
		Children(func() {
			for _, dest := range allDestinations {
				item := w.buildDestinationItem(c, dest)
				item.Grow(1).MinWidth(0)
			}
		})
}

func (w *Workspace) buildRailNavigation(c *ui.Context) {
	if w.drawerOpen {
		// While the drawer overlay covers the rail, keep only the rail footprint
		// so toggle and destination controls are not built twice.
		ui.Spacer(c)
		return
	}
	p := theme.Of(c)
	ui.Column(c.Key("workspace-rail")).
		Grow(1).
		PaddingY(theme.SpaceS).
		Gap(theme.SpaceS).
		Children(func() {
			components.NavItem(c, components.NavItemSpec{
				ID:       "nav-pane-toggle",
				Label:    "Open navigation",
				Icon:     menuNavIcon,
				IconOnly: true,
				Focus:    &w.drawerToggleFocus,
				OnClick:  func() { w.drawerOpen = true },
			})
			ui.Spacer(c)
			ui.Column(c.Key("workspace-destination-switcher")).
				Role(ui.RoleGroup).
				Label("Destinations").
				Gap(theme.SpaceXS).
				PaddingTop(theme.SpaceS).
				BorderWidth(1, 0, 0, 0).
				BorderColor(p.Divider).
				Children(func() {
					for _, dest := range allDestinations {
						w.buildDestinationItem(c, dest)
					}
				})
		})
}

func (w *Workspace) buildDrawerOverlay(c *ui.Context, translucent bool) {
	p := theme.Of(c)
	navFill := p.Navigation
	if theme.Translucent(c, translucent) {
		navFill = p.NavigationTint()
	}
	ui.Overlay(c, func() {
		backdrop := ui.Row(c.Key("workspace-nav-backdrop")).
			Absolute().
			Top(0).Left(0).Right(0).Bottom(0).
			Background(p.Overlay).
			Modal()
		backdrop.Children(func() {
			panel := w.buildDrawerPanel(c, navFill, p.Divider)
			if panel.PressedOutside() || backdrop.OverlayShortcut(0, ui.KeyEscape) {
				w.closeDrawer()
			}
		})
	})
}

func (w *Workspace) buildDrawerPanel(c *ui.Context, navFill, divider ui.Color) ui.Element {
	return ui.Column(c.Key("workspace-nav-drawer")).
		Width(theme.Scaled(c, components.ExpandedPaneWidth)).
		FillHeight().
		Background(navFill).
		BorderWidth(0, 1, 0, 0).
		BorderColor(divider).
		Role(ui.RoleNavigation).
		Label("Expanded navigation").
		Children(func() {
			ui.Row(c).Padding(theme.SpaceS).Children(func() {
				components.NavItem(c, components.NavItemSpec{
					ID:       "nav-pane-close",
					Label:    "Close navigation",
					Icon:     menuNavIcon,
					IconOnly: true,
					OnClick:  w.closeDrawer,
				}).AutoFocus()
			})
			w.buildAccountIdentityHeader(c)
			w.buildContextualNavigation(c, components.NavExpanded, w.closeDrawer)
			w.buildDestinationRow(c, "workspace-drawer-destinations")
		})
}

func (w *Workspace) closeDrawer() {
	w.drawerOpen = false
	w.restoreToggleFocus = true
}

func (w *Workspace) buildAccountIdentityHeader(c *ui.Context) {
	profile, ok := w.accountView.NavigationProfile()
	if !ok {
		return
	}
	p := theme.Of(c)
	label := profile.Label()
	ui.Row(c.Key("active-account-identity")).
		Role(ui.RoleGroup).
		Label("Active account: "+label).
		Padding(theme.SpaceM, theme.SpaceL).
		Gap(theme.SpaceM).
		AlignItems(ui.Center).
		Children(func() {
			ui.Avatar(c, label, nil)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.SpaceXXS).Children(func() {
				ui.Text(c, label).Bold().SingleLine()
				if mailbox, hasMailbox := profile.Mailbox().Get(); hasMailbox && mailbox.Address() != label {
					ui.Text(c, mailbox.Address()).
						FontSize(theme.Caption(c)).
						TextColor(p.TextMuted).
						SingleLine()
				}
			})
		})
}

func (w *Workspace) buildContextualNavigation(
	c *ui.Context,
	mode components.NavigationMode,
	onChoose func(),
) {
	switch w.destination {
	case DestinationSettings:
		w.settingsView.BuildSidebar(c, onChoose)
	case DestinationMail, DestinationCalendar:
		if w.activePane != nil {
			w.activePane.BuildNavigation(c, mode)
			return
		}
		ui.Spacer(c)
	default:
		ui.Spacer(c)
	}
}

func (w *Workspace) buildDestinationItem(c *ui.Context, dest Destination) ui.Element {
	selected := w.selectedDestination() == dest
	return components.NavItem(c, components.NavItemSpec{
		ID:          dest.navID(),
		Label:       dest.String(),
		Icon:        destinationIcon(dest),
		IconOnly:    true,
		Destination: true,
		Selected:    selected,
		Unavailable: w.NavigationDisabledReason(dest),
		Focus:       w.navFocus.Handle(dest),
		OnClick:     func() { w.NavigateTo(dest) },
	})
}

func (w *Workspace) selectedDestination() Destination {
	if w.opening {
		return w.openingTarget
	}
	return w.destination
}

func (w *Workspace) buildContent(c *ui.Context, mode components.NavigationMode) {
	if w.activePane != nil && (w.destination == DestinationMail || w.destination == DestinationCalendar) {
		w.activePane.BuildContent(c, mode)
		return
	}
	w.settingsView.Build(c, mode)
}

// buildAccountsSectionBody renders the Settings > Accounts body: the session
// open error and opening status above the account content.
func (w *Workspace) buildAccountsSectionBody(c *ui.Context) {
	if w.sessionOpenErr != nil {
		msg := uiaccount.CacheOpenErrorMessage(w.sessionOpenErr)
		components.InfoBar(c, components.InfoBarSpec{
			ID:              "account-cache-error",
			Tone:            theme.ToneError,
			Message:         msg,
			Alert:           true,
			AccessibleLabel: msg,
		})
	}
	if w.opening {
		label := "Opening mail…"
		switch w.openingTarget {
		case DestinationCalendar:
			label = "Opening calendar…"
		case DestinationSettings:
			label = "Opening account…"
		}
		ui.Row(c.Key("workspace-opening-status")).
			Gap(theme.SpaceS).
			AlignItems(ui.Center).
			Role(ui.RoleStatus).
			Label(label).
			Children(func() {
				ui.Spinner(c).Label(label)
				ui.Text(c, label)
			})
	}
	w.accountView.BuildBody(c)
	w.buildSignatureSection(c)
}

// buildSignatureSection renders the signature editor of the open session's
// account below the account card. The signature lives in that session's
// encrypted cache, which ensureSettingsSession opens, so while it opens or
// fails to open there is nothing to edit and the error state says why.
func (w *Workspace) buildSignatureSection(c *ui.Context) {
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
	w.signatureEditor.Build(c)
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
		return mailNavIcon
	case DestinationCalendar:
		return calendarNavIcon
	default:
		return settingsNavIcon
	}
}

func (w *Workspace) captureServices(c *ui.Context) {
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
