package workspace

import (
	"context"
	"slices"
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
	uiupdates "einfach-mail/internal/ui/updates"
)

var allDestinations = []Destination{
	DestinationMail,
	DestinationCalendar,
	DestinationAddressBook,
	DestinationSettings,
}

// Workspace is the root view. Its plain fields change only on the main thread
// through commit, and bindings read them through live or derive.
type Workspace struct {
	accountView        *uiaccount.View
	settingsView       *uisettings.View
	updates            *uiupdates.Controller
	sessionFactory     SessionOpener
	session            *appaccount.AccountSession
	sessionOpenErr     error
	signatureEditor    *uimail.SignatureEditor
	signatureOwner     *appaccount.AccountSession
	destination        Destination
	activePane         FeaturePane
	mailFactory        MailViewFactory
	calendarFactory    CalendarViewFactory
	contactsFactory    ContactsViewFactory
	clearNotifications func()

	// paneAccount is the account activePane shows: the one it was made for, or
	// the one a permission review handed it since. kept holds the panes that wait
	// hidden with the message or form they hold, one for each destination that can
	// hide. They belong to the same session, and close before the session does.
	paneAccount appaccount.ConnectedAccount
	kept        map[Destination]*keptPane

	// sessionGen and paneGen change whenever session and activePane do. The
	// views that follow them key on these counters, because a key is printed by
	// the Tester and the developer tools, and printing a pointer copies the
	// pane or session its goroutines are still using.
	sessionGen uint64
	paneGen    uint64

	// pendingComposeTo is the address the Address Book asked Mail to open a
	// new message for. Mounting Mail takes it, and sign-out, a restore and
	// Close drop it.
	pendingComposeTo string

	// pageDest is the destination of activePane, which stays mounted under
	// the Settings dialog.
	pageDest   Destination
	controls   WindowControls
	popoutHost uimail.PopoutWindowHost
	unread     map[Destination]bool

	opening              bool
	openingTarget        Destination
	openGen              uint64
	drawerOpen           bool
	sidebarCollapsed     bool
	dockedToastShowing   bool
	windowClosePrompt    bool
	windowCloseConfirmed bool
	windowCloseOpen      *ui.Signal[bool]
	// shellMode is tracked, and nil until the shell is built.
	shellMode func() components.NavigationMode

	navFocus          components.FocusGroup[Destination]
	drawerToggleFocus components.FocusTarget

	rev components.Revision

	postUIFn func(func())
	// mu guards what background work shares with the workspace: the waiting
	// results, the window they are posted to and whether Close ran.
	mu      sync.Mutex
	results []result
	window  *ui.Context
	closed  bool
}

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
		kept:            map[Destination]*keptPane{},
		mailFactory:     opts.MailViewFactory,
		calendarFactory: opts.CalendarViewFactory,
		contactsFactory: opts.ContactsViewFactory,
		postUIFn:        opts.PostUI,
		controls:        opts.WindowControls,
		popoutHost:      opts.PopoutHost,
		windowCloseOpen: ui.NewSignal(false),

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
			OnAccountUpdated:  w.onAccountUpdated,
			SignOutBlock:      w.signOutBlock,
			UnsavedInput:      live(w, w.hasUnsavedInput),
			UnsavedNotice:     live(w, w.unsavedNotice),
			CacheOpenError:    live(w, func() error { return w.sessionOpenErr }),
			OpeningLabel:      live(w, w.openingLabel),
			PostUI:            w.postUI,
		},
		SkipInitialRestore: opts.SkipInitialRestore,
	})
	w.settingsView.SetAccountsSection(uisettings.AccountsSection{BuildBody: w.buildAccountsSectionBody})
	return w
}

// keptPane is a hidden pane that outlives its destination's screen.
type keptPane struct {
	pane    HideablePane
	account appaccount.ConnectedAccount
}

func (w *Workspace) Account() *uiaccount.View { return w.accountView }

func (w *Workspace) Settings() *uisettings.View { return w.settingsView }

func (w *Workspace) Destination() Destination { return w.destination }

func (w *Workspace) Session() *appaccount.AccountSession { return w.session }

func (w *Workspace) SessionOpenError() error { return w.sessionOpenErr }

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

// ComposeTo opens Mail with a new message to address. It is the Address Book's
// New mail, and does nothing while Mail cannot be opened.
func (w *Workspace) ComposeTo(address string) {
	w.commit(func() {
		if w.isClosed() || w.pageDest == DestinationMail || w.NavigationDisabledReason(DestinationMail) != "" {
			return
		}
		w.pendingComposeTo = address
		w.navigateTo(DestinationMail)
	})
}

// NavigateTo keeps the shared AccountSession across destinations. Settings
// opens as a dialog over the mounted pane, and choosing that pane's
// destination closes it without reloading.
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
	case DestinationMail, DestinationCalendar, DestinationAddressBook:
		if dest == DestinationMail {
			w.dismissDockedComposerNotice()
		}
		if w.activePane != nil && w.pageDest == dest && !w.opening {
			w.destination = dest
			return
		}
		w.leaveActivePane()
		w.openAccountContent(dest)
	}
}

// CloseSettings shows the pane under the dialog, or Mail when there is none. It
// does nothing while the dialog cannot close, so a user with no account, or
// with a busy one, is never left on a blank screen.
func (w *Workspace) CloseSettings() {
	if w.destination != DestinationSettings || !w.canCloseSettings() {
		return
	}
	w.commit(func() {
		if w.activePane != nil {
			w.destination = w.pageDest
			if w.destination == DestinationMail {
				w.dismissDockedComposerNotice()
			}
			return
		}
		w.navigateTo(DestinationMail)
	})
}

func (w *Workspace) canCloseSettings() bool {
	if w.opening {
		return false
	}
	return w.activePane != nil || w.accountView.NavigationDisabledReason() == ""
}

func (w *Workspace) toggleSettings() {
	if w.destination == DestinationSettings {
		w.CloseSettings()
		return
	}
	w.NavigateTo(DestinationSettings)
}

func (w *Workspace) SidebarCollapsed() bool { return w.sidebarCollapsed }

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

func (w *Workspace) mode() components.NavigationMode {
	if w.shellMode == nil {
		return components.NavExpanded
	}
	return w.shellMode()
}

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

func (w *Workspace) showAccountsSection() {
	w.destination = DestinationSettings
	w.settingsView.State().SetSection(uisettings.SectionAccounts)
}

func (w *Workspace) closeActivePane() {
	if w.activePane != nil {
		w.activePane.Close()
		w.setActivePane(nil)
		w.pageDest = 0
	}
}

// forgetRecovery tells the mounted pane and every hidden one to remove the
// message they keep for the next start. Only a sign-out calls it, before the
// panes close.
func (w *Workspace) forgetRecovery() {
	forget := func(pane FeaturePane) {
		if forgetter, ok := pane.(RecoveryForgetter); ok {
			forgetter.ForgetComposerRecovery()
		}
	}
	forget(w.activePane)
	w.eachKept(func(_ Destination, kept *keptPane) { forget(kept.pane) })
}

// closePanes closes the mounted pane and the hidden ones. Every path that ends
// the panes of a session, rather than moving between destinations, goes through
// it.
func (w *Workspace) closePanes() {
	w.windowClosePrompt = false
	w.dismissDockedComposerNotice()
	w.closeActivePane()
	w.eachKept(func(_ Destination, kept *keptPane) { kept.pane.Close() })
	clear(w.kept)
}

// hiddenPane is the pane of dest that waits hidden, or nil.
func (w *Workspace) hiddenPane(dest Destination) HideablePane {
	if kept := w.kept[dest]; kept != nil {
		return kept.pane
	}
	return nil
}

// eachKept calls fn for each hidden pane, in destination order.
func (w *Workspace) eachKept(fn func(Destination, *keptPane)) {
	for _, dest := range allDestinations {
		if kept := w.kept[dest]; kept != nil {
			fn(dest, kept)
		}
	}
}

// leaveActivePane takes the pane off the screen for another destination. A pane
// that can wait is hidden and kept in the slot of its destination. A pane that
// cannot wait, or whose destination already has one kept, closes.
func (w *Workspace) leaveActivePane() {
	pane, canWait := w.activePane.(HideablePane)
	if !canWait || w.kept[w.pageDest] != nil {
		w.closeActivePane()
		return
	}
	pane.Hide()
	w.kept[w.pageDest] = &keptPane{pane: pane, account: w.paneAccount}
	w.setActivePane(nil)
	w.pageDest = 0
}

// restoreKeptPane puts the hidden pane of target back, and is false when there is
// none that is still current. A pane made for an account that has since changed
// is closed, so it never shows its old permissions, unless it holds a message
// that is not saved: that comes back as it is. A permission review hands the
// hidden pane its new account at once, in onAccountUpdated, so this covers only a
// change nothing handed it.
func (w *Workspace) restoreKeptPane(target Destination, acc appaccount.ConnectedAccount) bool {
	kept := w.kept[target]
	if kept == nil {
		return false
	}
	delete(w.kept, target)
	if !sameAccount(kept.account, acc) && !holdsUnsavedInput(kept.pane) {
		kept.pane.Close()
		return false
	}
	composeTo := w.pendingComposeTo
	w.pendingComposeTo = ""
	// The pane keeps the account it was made for, so the first return without
	// unsaved input builds it again.
	w.pageDest, w.paneAccount = target, kept.account
	w.setActivePane(kept.pane)
	kept.pane.Show(composeTo)
	return true
}

func (w *Workspace) openAccountContent(target Destination) {
	acc, ok := w.accountView.ConnectedAccount()
	if !ok {
		w.pendingComposeTo = ""
		return
	}
	if w.session != nil && w.session.AccountID() == acc.Profile.ID() {
		w.sessionOpenErr = nil
		if !w.restoreKeptPane(target, acc) {
			w.mountAccountPane(target, acc, w.session)
		}
		w.destination = target
		return
	}
	w.releaseSession()
	if w.sessionFactory == nil {
		w.pendingComposeTo = ""
		return
	}

	w.showAccountsSection()
	w.beginSessionOpen(target, acc)
}

// beginSessionOpen is the one place that calls OpenSession, so Mail, Calendar
// and Settings share one session per account. w.opening keeps a second open
// from starting.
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

func (w *Workspace) followSettingsSession() {
	ui.Watch(live(w, func() domainshared.AccountID {
		acc, _ := w.missingSettingsSession()
		return acc.Profile.ID()
	}), func(_, _ domainshared.AccountID) { w.ensureSettingsSession() })
}

// ensureSettingsSession gives the signature editor its cache without opening
// Mail. It mounts no pane and starts no sync.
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

// missingSettingsSession leaves a failed open for Mail or Calendar to retry.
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
			w.pendingComposeTo = ""
			w.showAccountsSection()
			return
		}
		w.setSession(session)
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
		ComposeTo:          w.ComposeTo,
		SetUnread:          func(has bool) { w.SetUnread(target, has) },
		PopoutHost:         w.popoutHost,
		ModalTitleBar:      func() { w.buildTitleBar(nil) },
		ModalShortcuts:     w.shortcuts(),
	}
	initialComposeTo := w.pendingComposeTo
	w.pendingComposeTo = ""
	w.pageDest, w.paneAccount = target, acc
	switch target {
	case DestinationMail:
		args.InitialComposeTo = initialComposeTo
		if w.mailFactory != nil {
			pane := w.mailFactory(args)
			if mail, ok := pane.(*uimail.View); ok {
				mail.SetComposerDockedHandler(func() { w.showDockedComposerNotice(mail) })
			}
			w.setActivePane(pane)
			return
		}
	case DestinationCalendar:
		if w.calendarFactory != nil {
			w.setActivePane(w.calendarFactory(args))
			return
		}
	case DestinationAddressBook:
		if w.contactsFactory != nil {
			w.setActivePane(w.contactsFactory(args))
			return
		}
	}
	w.setActivePane(&placeholderPane{kind: target, account: acc})
}

func (w *Workspace) showDockedComposerNotice(mail *uimail.View) {
	if w.destination == DestinationMail {
		return
	}
	w.mu.Lock()
	window := w.window
	w.mu.Unlock()
	if window == nil {
		return
	}
	stillAway := func() bool {
		return !w.isClosed() && w.destination != DestinationMail &&
			(w.activePane == mail || w.hiddenPane(DestinationMail) == mail) && mail.HasUnsavedComposer()
	}
	window.Post(func() {
		if stillAway() {
			w.dockedToastShowing = true
			components.ShowStatusToast(components.StatusToastSpec{
				Kind: components.StatusSuccess, Message: "Your message is back in Mail.",
				ActionLabel: "Open Mail",
				OnAction: func() {
					if stillAway() {
						w.NavigateTo(DestinationMail)
					}
				},
				OnClose: func() { w.dockedToastShowing = false },
			})
		}
	})
}

func (w *Workspace) dismissDockedComposerNotice() {
	if !w.dockedToastShowing {
		return
	}
	w.dockedToastShowing = false
	w.mu.Lock()
	window := w.window
	w.mu.Unlock()
	if window != nil {
		window.Post(components.DismissStatusToast)
	}
}

// reviewPermission opens the review in Settings over the panes, which stay open
// with the message they hold. A finished review hands them the account again, in
// onAccountUpdated. It brings the main window forward, because the request may
// come from a window of its own, which no longer closes to do it.
func (w *Workspace) reviewPermission(req appaccount.PermissionRequest) {
	w.commit(func() {
		w.showAccountsSection()
		w.accountView.SetWorkspaceOpening(false)
		w.accountView.PreparePermissionReview(req)
	})
	if w.controls.Focus != nil {
		w.controls.Focus()
	}
}

// onAccountUpdated hands the open pane and the hidden one the account a
// permission review changed, so neither closes and a message being written stays.
// A review keeps the account, so an update for any other one releases the session
// with its panes, as every change of account does, and nothing shows or holds
// another account's data.
func (w *Workspace) onAccountUpdated(acc appaccount.ConnectedAccount) {
	w.commit(func() {
		if w.session == nil || w.session.AccountID() != acc.Profile.ID() {
			w.releaseSession()
			return
		}
		if w.activePane != nil {
			w.paneAccount = acc
			w.activePane.SetAccount(acc)
		}
		w.eachKept(func(_ Destination, kept *keptPane) {
			kept.account = acc
			kept.pane.SetAccount(acc)
		})
	})
}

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
		w.pendingComposeTo = ""
		w.clearShownNotifications()
		w.releaseSession()
		w.sessionOpenErr = nil
	})
}

func (w *Workspace) onSignOutRequested() {
	if w.opening {
		return
	}
	w.commit(func() {
		w.pendingComposeTo = ""
		w.clearShownNotifications()
		w.forgetRecovery()
		w.closePanes()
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

// signOutBlock lets the account view say that an unresolved send or calendar
// creation blocks signing out before it closes anything. It only reads the
// markers. A read that fails says nothing, and the removal decides. The removal
// refuses by the same rule under the cache's own lock, so a write that becomes
// unresolved after this check still blocks it.
func (w *Workspace) signOutBlock() func(context.Context) error {
	if w.session == nil {
		return nil
	}
	mail, calendar := w.session.Mail(), w.session.Calendar()
	return func(ctx context.Context) error {
		if _, found, err := mail.LoadPendingSend(ctx); err == nil && found {
			return appaccount.ErrPendingMailSend
		}
		if unresolved, err := calendar.HasUnresolvedCreation(ctx); err == nil && unresolved {
			return appaccount.ErrPendingCalendarEventCreation
		}
		return nil
	}
}

// unsavedDestinations lists the destinations whose open or hidden pane holds
// input that signing out or closing would lose. Read it in a binding.
func (w *Workspace) unsavedDestinations() []Destination {
	var unsaved []Destination
	if w.activePane != nil && holdsUnsavedInput(w.activePane) {
		unsaved = append(unsaved, w.pageDest)
	}
	w.eachKept(func(dest Destination, kept *keptPane) {
		if holdsUnsavedInput(kept.pane) {
			unsaved = append(unsaved, dest)
		}
	})
	return unsaved
}

// hasUnsavedInput is true while the open pane, or a hidden one, holds a message or
// an event that signing out or closing would lose. Read it in a binding.
func (w *Workspace) hasUnsavedInput() bool {
	return len(w.unsavedDestinations()) > 0
}

// windowCloseNotice names what closing the window does to the unsaved input. A
// quit keeps a message only where its pane says it keeps it, and closes an event
// without saving it. Sign-out has its own notice, because it forgets the kept
// message. Read it in a binding.
func (w *Workspace) windowCloseNotice() string {
	var mailUnsaved, mailKept, calendarUnsaved bool
	note := func(dest Destination, pane FeaturePane) {
		if !holdsUnsavedInput(pane) {
			return
		}
		switch dest {
		case DestinationMail:
			mailUnsaved = true
			reporter, ok := pane.(KeptInputReporter)
			mailKept = ok && reporter.KeepsUnsavedComposer()
		case DestinationCalendar:
			calendarUnsaved = true
		}
	}
	note(w.pageDest, w.activePane)
	w.eachKept(func(dest Destination, kept *keptPane) { note(dest, kept.pane) })
	switch {
	case mailUnsaved && calendarUnsaved && mailKept:
		return components.KeptMailAndUnsavedEventNotice
	case mailUnsaved && calendarUnsaved:
		return components.UnsavedMailAndEventNotice
	case calendarUnsaved:
		return components.UnsavedEventNotice
	case mailUnsaved && mailKept:
		return components.KeptMessageNotice
	default:
		return components.UnsavedMessageNotice
	}
}

// unsavedNotice names what closing would lose: a message, an event or both. Read
// it in a binding.
func (w *Workspace) unsavedNotice() string {
	dests := w.unsavedDestinations()
	mail, calendar := slices.Contains(dests, DestinationMail), slices.Contains(dests, DestinationCalendar)
	switch {
	case mail && calendar:
		return components.UnsavedMailAndEventNotice
	case calendar:
		return components.UnsavedEventNotice
	default:
		return components.UnsavedMessageNotice
	}
}

// HasUnsavedComposer includes the kept mail pane and its popped-out composer.
func (w *Workspace) HasUnsavedComposer() bool {
	return !w.isClosed() && w.hasUnsavedInput()
}

// UnsavedComposerEdits captures the input a restart confirmation would discard.
func (w *Workspace) UnsavedComposerEdits() []uimail.ComposerEdit {
	if w.isClosed() {
		return nil
	}
	edits := appendComposerEdit(nil, w.activePane)
	w.eachKept(func(_ Destination, kept *keptPane) { edits = appendComposerEdit(edits, kept.pane) })
	return edits
}

func appendComposerEdit(edits []uimail.ComposerEdit, pane FeaturePane) []uimail.ComposerEdit {
	if reporter, ok := pane.(interface {
		UnsavedComposerEdit() (uimail.ComposerEdit, bool)
	}); ok {
		if edit, unsaved := reporter.UnsavedComposerEdit(); unsaved {
			return append(edits, edit)
		}
	}
	return edits
}

// ShouldConfirmWindowClose reports whether closing the main window must ask
// the user first: the workspace is open, close has not been confirmed, and an
// active or hidden pane holds an unsaved message.
func (w *Workspace) ShouldConfirmWindowClose() bool {
	return !w.windowCloseConfirmed && w.HasUnsavedComposer()
}

// AskWindowClose opens the confirmation before closing the main window. It
// does nothing when there is nothing unsaved or close was already confirmed.
func (w *Workspace) AskWindowClose() {
	if !w.ShouldConfirmWindowClose() {
		return
	}
	w.commit(func() { w.windowClosePrompt = true })
}

// confirmWindowClose marks the close allowed, closes the confirmation, and
// closes the window once.
func (w *Workspace) confirmWindowClose() {
	if !w.windowClosePrompt {
		return
	}
	w.commit(func() {
		w.windowClosePrompt = false
		w.windowCloseConfirmed = true
	})
	if w.controls.Close != nil {
		w.controls.Close()
	}
}

// declineWindowClose closes the confirmation and keeps the window and every
// open message intact.
func (w *Workspace) declineWindowClose() {
	if !w.windowClosePrompt {
		return
	}
	w.commit(func() { w.windowClosePrompt = false })
}

// windowCloseNotice tells what closing the window does to the message being
// written. A quit keeps it for the next start only where the pane says it keeps
// it, so anything else is closed and not saved. Sign-out forgets the message, so
// its question never says kept.
func (w *Workspace) windowCloseNotice() string {
	panes := []FeaturePane{w.activePane}
	if w.kept != nil {
		panes = append(panes, w.kept.pane)
	}
	for _, pane := range panes {
		if !holdsUnsavedInput(pane) {
			continue
		}
		if reporter, ok := pane.(KeptInputReporter); !ok || !reporter.KeepsUnsavedComposer() {
			return components.UnsavedMessageNotice
		}
	}
	return components.KeptMessageNotice
}

func holdsUnsavedInput(pane FeaturePane) bool {
	reporter, ok := pane.(UnsavedInputReporter)
	return ok && reporter.HasUnsavedComposer()
}

func (w *Workspace) onSignOutFinished(disposition uiaccount.SignOutDisposition) {
	if disposition == uiaccount.SignOutRelease {
		w.commit(w.releaseSession)
	}
}

// releaseSession closes the panes, then the retained session's cache handle, and
// forgets it. Every place that drops or replaces w.session goes through it, so a
// pane never outlives its session, and a handle never outlives its session and
// blocks a later cache removal with ErrCacheInUse. Closing deletes nothing, and
// it is harmless after sign-out removed the cache through the session.
func (w *Workspace) releaseSession() {
	w.closePanes()
	// The unread dots and the signature are those of the account being dropped.
	clear(w.unread)
	w.closeSignatureEditor()
	if w.session == nil {
		return
	}
	_ = w.session.Close()
	w.setSession(nil)
}

func (w *Workspace) setSession(session *appaccount.AccountSession) {
	w.session = session
	w.sessionGen++
}

func (w *Workspace) setActivePane(pane FeaturePane) {
	w.activePane = pane
	w.paneGen++
}

func closeDiscardedSession(session *appaccount.AccountSession) {
	if session != nil {
		_ = session.Close()
	}
}

// Close releases the application's resources when it quits: the panes and the
// session's cache handle. An open that finishes later, or whose result
// still waits, is closed instead of used. Call it on the UI thread after the
// window has closed.
func (w *Workspace) Close() {
	w.commit(func() {
		w.pendingComposeTo = ""
		w.discardResults()
		w.clearShownNotifications()
		w.releaseSession()
		w.opening = false
		w.openGen++
	})
}

func (w *Workspace) SetUpdates(controller *uiupdates.Controller) {
	w.updates = controller
	w.settingsView.SetUpdates(controller)
}

func (w *Workspace) Build() {
	w.attach()
	if w.updates != nil {
		w.updates.Attach()
	}
	// Popup menus, including toolbar overflow and text-editing menus, are drawn in
	// the window with the app theme.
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
	w.buildWindowCloseDialog()
	components.FeedbackHost()
}

const windowCloseHeading = "Close Einfach Mail?"

// buildWindowCloseDialog asks before closing the main window while a message
// being written would be lost. Cancel has the focus, and Escape or a press
// outside declines.
func (w *Workspace) buildWindowCloseDialog() {
	ui.Dialog(w.windowCloseOpen, func(panel ui.Element) {
		components.ConfirmPanel(panel).Key("window-close-confirm-modal").
			Role(ui.RoleAlertDialog).
			Label(windowCloseHeading).
			Description(live(w, w.windowCloseNotice))
		components.DialogHeading(windowCloseHeading)
		components.DialogBody(live(w, w.windowCloseNotice))
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("cancel-window-close").
				AutoFocus().
				OnClick(w.declineWindowClose)
			components.DialogDangerButton("Close").Key("confirm-window-close").
				OnClick(w.confirmWindowClose)
		})
	})
	ui.Watch(w.windowCloseOpen.Get, func(shown, _ bool) {
		if !shown {
			w.declineWindowClose()
		}
	})
	ui.Watch(derive(w, w.hasUnsavedInput).Get, func(unsaved, _ bool) {
		if !unsaved && w.windowClosePrompt {
			w.declineWindowClose()
		}
	})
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

func (w *Workspace) shortcuts() []components.ModalShortcut {
	return []components.ModalShortcut{
		{Mods: ui.Cmd, Key: ui.Key1, Run: func() { w.NavigateTo(DestinationMail) }},
		{Mods: ui.Cmd, Key: ui.Key2, Run: func() { w.NavigateTo(DestinationCalendar) }},
		{Mods: ui.Cmd, Key: ui.Key3, Run: func() { w.NavigateTo(DestinationAddressBook) }},
		{Mods: ui.Cmd, Key: ui.Key4, Run: func() { w.NavigateTo(DestinationSettings) }},
		{Mods: ui.Cmd, Key: ui.KeyComma, Run: w.toggleSettings},
	}
}

func (w *Workspace) bindShortcuts() {
	for _, sc := range w.shortcuts() {
		ui.Shortcut(sc.Mods, sc.Key, sc.Run)
	}
}

func (w *Workspace) paneOwnsSidebarToggle() bool {
	owner, ok := w.activePane.(SidebarToggleOwner)
	return ok && owner.OwnsSidebarToggle()
}

func (w *Workspace) hasSidebar() bool { return w.activePane != nil }

// buildTitleBar also builds the Settings dialog's second title bar, with a nil
// toggle.
func (w *Workspace) buildTitleBar(toggle func()) {
	components.TitleBar(components.TitleBarSpec{
		ID:          "workspace-title-bar",
		Title:       live(w, func() string { return w.windowTitle(w.mode()) }),
		Leading:     toggle,
		HideLeading: live(w, func() bool { return !w.titleBarHasToggle() }),
		Maximized:   w.controls.IsMaximized,
		Buttons:     w.controls.Buttons,
		OnMinimize:  w.controls.Minimize,
		OnMaximize:  w.controls.ToggleMaximize,
		OnRestore:   w.controls.ToggleMaximize,
		OnClose:     w.controls.Close,
	})
}

// titleBarHasToggle is false behind the Settings dialog, as the toggle would
// change the pane under it.
func (w *Workspace) titleBarHasToggle() bool {
	return w.hasSidebar() && w.destination != DestinationSettings && !w.paneOwnsSidebarToggle()
}

// windowTitle names the destination in the title bar. The Settings dialog
// covers a pane that stays mounted, so the title keeps naming that pane.
func (w *Workspace) windowTitle(mode components.NavigationMode) string {
	dest := w.destination
	if dest == DestinationSettings && w.activePane != nil && w.pageDest != 0 {
		dest = w.pageDest
	}
	title := dest.String()
	if dest == DestinationSettings {
		return title
	}
	if titler, ok := w.activePane.(FolderTitler); ok && mode != components.NavExpanded {
		if folder := titler.FolderTitle(); folder != "" {
			title += " · " + folder
		}
	}
	return title
}

func (w *Workspace) buildSidebarToggle() {
	components.ToolbarIconButton(func() components.GlassPillAction {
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
	}, theme.IconM)
}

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
		Top:    items(DestinationMail, DestinationCalendar, DestinationAddressBook),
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

// buildSidebar stacks the pane's primary action, the account identity and the
// pane's navigation, 16 px apart as the design has them.
func (w *Workspace) buildSidebar() {
	w.eachPane(func(pane FeaturePane) {
		owner, isOwner := pane.(PrimaryActionOwner)
		hasAction := isOwner && owner.HasPrimaryAction()
		if hasAction {
			ui.Column().Key("workspace-primary-action").
				Style(s.Padding(theme.SpaceS, theme.SpaceM, 0, theme.SpaceM)).
				Children(owner.BuildPrimaryAction)
		}
		ui.DynamicOn(derive(w, w.accountIdentity).Get, func(id accountIdentity) { buildAccountIdentity(id, hasAction) })
		pane.BuildNavigation()
	})
}

// eachPane builds the mounted pane's part anew when another pane takes its
// place.
func (w *Workspace) eachPane(build func(FeaturePane)) {
	ui.DynamicOn(derive(w, func() uint64 { return w.paneGen }).Get, func(uint64) {
		if w.activePane != nil {
			build(w.activePane)
		}
	})
}

func (w *Workspace) closeDrawerInWideWindow() {
	ui.Watch(w.mode, func(mode, _ components.NavigationMode) {
		if mode != components.NavRail && w.drawerOpen {
			w.dismissDrawer()
		}
	})
}

func (w *Workspace) paneCovered() bool {
	return w.settingsShows() || w.drawerShows() || w.windowClosePrompt
}

func (w *Workspace) drawerShows() bool {
	return w.mode() == components.NavRail && w.drawerOpen && w.hasSidebar()
}

// drawerScrim and drawerReveal give the drawer its motion: the scrim fades with
// the panel, which the rail uncovers from its edge, and what leaves takes no
// input.
var (
	drawerScrim  = theme.OpenClose(ui.Transition{Colors: true})
	drawerReveal = theme.OpenClose(ui.Transition{ClipInset: true})
)

// buildDrawerOverlay makes the scrim and the panel as two layers of their own,
// since only the root of an overlay comes and goes with a transition. The panel
// is modal, so the scrim takes no part in input.
func (w *Workspace) buildDrawerOverlay() {
	ui.Overlay(func() {
		ui.Box().Key("workspace-nav-backdrop").
			Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(theme.Of().Overlay),
				ui.Animate(drawerScrim), s.Enter(s.Background(s.Transparent)), s.Exit(s.Background(s.Transparent)),
			)
		w.buildDrawerPanel().
			Modal().
			OverlayShortcut(0, ui.KeyEscape, w.closeDrawer).
			OnPressOutside(w.closeDrawerFromOutside)
	})
}

// closeDrawerFromOutside closes the drawer for a press outside its panel. A
// context menu opened from a row has no anchor, so a press on one of its items
// reads as outside the panel. The menu closes by itself on a press elsewhere,
// and the item it chooses leaves the drawer.
func (w *Workspace) closeDrawerFromOutside() {
	if ui.Current().PopoverMenuOpen() {
		return
	}
	w.closeDrawer()
}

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
			s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(theme.Length(components.RailWidth)),
			s.Width(components.ExpandedPaneWidth),
			s.Background(fill), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0),
			s.Dynamic(func() s.Attr { return theme.Wipe(drawerReveal) }),
			s.Enter(s.ClipInset(s.Inset{Right: 100, Percent: true})), s.Exit(s.ClipInset(s.Inset{Right: 100, Percent: true})),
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

// buildAccountIdentity is the badge under the primary action. It sits 16 px
// below the action, or 8 px below the top of the sidebar when the pane has none.
func buildAccountIdentity(id accountIdentity, belowAction bool) {
	if id == (accountIdentity{}) {
		return
	}
	// The sidebar's 12 px side padding and the badge's own 4 px.
	top := theme.SpaceS + 4
	if belowAction {
		top = theme.SpaceL + 4
	}
	ui.Row().Key("active-account-identity").
		Role(ui.RoleGroup).
		Label("Active account: "+id.label).
		Style(s.Padding(top, theme.SpaceM+4, 0, theme.SpaceM+4), s.Gap(10), s.Align(s.Center)).
		Children(func() {
			components.Avatar(id.label, theme.AvatarSmall)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(id.label).Style(s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.SingleLine(true))
				if id.mailbox != "" {
					ui.Text(id.mailbox).
						Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().TextSubtle), s.SingleLine(true))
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

func (w *Workspace) buildContent(mode func() components.NavigationMode) {
	if w.updates != nil {
		ui.Show(func() bool { return !live(w, w.settingsShows)() }, w.updates.BuildRollbackNotice)
	}
	w.eachPane(func(pane FeaturePane) { pane.BuildContent(mode) })
}

func (w *Workspace) buildAccountsSectionBody() {
	w.accountView.BuildBody()
	ui.DynamicOn(derive(w, w.signatureKey).Get, func(uint64) { w.buildSignatureSection(w.signatureSession()) })
}

func (w *Workspace) openingLabel() string {
	switch {
	case !w.opening:
		return ""
	case w.openingTarget == DestinationCalendar:
		return "Opening calendar…"
	case w.openingTarget == DestinationAddressBook:
		return "Opening address book…"
	case w.openingTarget == DestinationSettings:
		return "Opening account…"
	default:
		return "Opening mail…"
	}
}

// signatureSession is the connected account's session, whose encrypted cache
// holds the signature, or nil while there is nothing to edit.
func (w *Workspace) signatureSession() *appaccount.AccountSession {
	acc, connected := w.accountView.ConnectedAccount()
	if !connected || w.opening || w.session == nil || w.session.AccountID() != acc.Profile.ID() {
		return nil
	}
	return w.session
}

// signatureKey changes with the session the signature is edited in, and is zero
// while there is nothing to edit.
func (w *Workspace) signatureKey() uint64 {
	if w.signatureSession() == nil {
		return 0
	}
	return w.sessionGen
}

// buildSignatureSection's editor outlives the section, so a draft is kept while
// the dialog is closed.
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
	case DestinationAddressBook:
		return icons.AddressBook
	default:
		return icons.Settings
	}
}

// sameAccount says whether a pane made for a would show b the same: the profile
// values a pane reads, and the provider.
func sameAccount(a, b appaccount.ConnectedAccount) bool {
	pa, pb := a.Profile, b.Profile
	return a.ProviderKind == b.ProviderKind &&
		pa.ID() == pb.ID() &&
		pa.DisplayName() == pb.DisplayName() &&
		pa.UserPrincipalName() == pb.UserPrincipalName() &&
		pa.Mailbox() == pb.Mailbox() &&
		pa.Capabilities() == pb.Capabilities() &&
		slices.Equal(pa.SenderAliases(), pb.SenderAliases())
}
