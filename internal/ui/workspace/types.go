package workspace

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainshared "einfach-mail/internal/domain/shared"
	uiaccount "einfach-mail/internal/ui/account"
	"einfach-mail/internal/ui/components"
	uimail "einfach-mail/internal/ui/mail"
	uisettings "einfach-mail/internal/ui/settings"
	"einfach-mail/internal/ui/theme"
)

type Destination int

const (
	DestinationMail Destination = iota + 1
	DestinationCalendar
	DestinationAddressBook
	DestinationSettings
)

func (d Destination) String() string {
	switch d {
	case DestinationMail:
		return "Mail"
	case DestinationCalendar:
		return "Calendar"
	case DestinationAddressBook:
		return "Address Book"
	case DestinationSettings:
		return "Settings"
	default:
		return "Unknown"
	}
}

func (d Destination) navID() string {
	switch d {
	case DestinationMail:
		return "nav-mail"
	case DestinationCalendar:
		return "nav-calendar"
	case DestinationAddressBook:
		return "nav-address-book"
	case DestinationSettings:
		return "nav-settings"
	default:
		return "nav-unknown"
	}
}

// FeaturePane is a destination view mounted in the content area. Each builder
// runs once each time its part shows, and follows the pane's state in
// bindings.
type FeaturePane interface {
	BuildContent(mode func() components.NavigationMode)
	BuildNavigation()
	// Follow reruns the calling binding at each change of the pane, so the
	// workspace can read CanNavigateAway and the optional interfaces.
	Follow()
	CanNavigateAway() bool
	// SetAccount hands the pane the same account again, with the capabilities a
	// permission review changed. The pane stays open and keeps what it holds, a
	// message being written included, and shows the new capabilities.
	SetAccount(appaccount.ConnectedAccount)
	Close()
}

type FeatureViewArgs struct {
	Account           appaccount.ConnectedAccount
	Session           *appaccount.AccountSession
	RequestPermission func(appaccount.PermissionRequest)
	// PostUI runs a function on the main thread, outside any view body, and
	// drops it once the workspace is closed.
	PostUI func(func())
	// NotificationMode follows the Settings choice live.
	NotificationMode func() appmail.NotificationDetail
	// SidebarCollapsed reports whether the pane's sidebar is hidden, because
	// the user collapsed it or the window is too narrow to show it. A binding
	// that calls it follows it.
	SidebarCollapsed func() bool
	ToggleSidebar    func()
	// CloseDrawer leaves the focus to the caller. An action of the pane's
	// navigation calls it before it opens something that takes the focus.
	CloseDrawer func()
	// Covered reports whether the Settings dialog or the drawer covers the
	// pane, which then must not take the focus.
	Covered            func() bool
	BuildSidebarToggle func()
	// PopoutHost opens the composer and the open message in windows of their
	// own. Nil leaves Pop out out.
	PopoutHost uimail.PopoutWindowHost
	SetUnread  func(has bool)
	// ModalTitleBar builds the window's title bar again over a modal's scrim,
	// as the Settings dialog does.
	ModalTitleBar func()
	// ModalShortcuts are the window's shortcuts, which a modal passes on while
	// it keeps the keyboard.
	ModalShortcuts []components.ModalShortcut
	// ComposeTo asks the workspace to open Mail with a new message addressed
	// to address. Mail is built with InitialComposeTo set to it.
	ComposeTo        func(address string)
	InitialComposeTo string
}

// FolderTitler is optional. The window title adds its name, such as the open
// folder, while the sidebar that would show it is hidden.
type FolderTitler interface {
	FolderTitle() string
}

// SidebarToggleOwner is optional. A pane that returns true builds the sidebar
// toggle in its own header strip, from [FeatureViewArgs.BuildSidebarToggle],
// so the title bar leaves it out.
type SidebarToggleOwner interface {
	OwnsSidebarToggle() bool
}

// PrimaryActionOwner is optional. A pane that has one builds its main action,
// such as New mail, from BuildPrimaryAction. The workspace puts it above the
// account identity, and the pane's navigation leaves it out. HasPrimaryAction
// is false while the pane has none to build, as for a read-only account, so the
// workspace leaves its place out too.
type PrimaryActionOwner interface {
	BuildPrimaryAction()
	HasPrimaryAction() bool
}

// UnsavedInputReporter is optional. A pane that returns true holds a message
// being written that closing the pane would lose. The workspace reads it in a
// binding, after the pane's Follow, so it follows the message as it is edited.
type UnsavedInputReporter interface {
	HasUnsavedComposer() bool
}

// KeptInputReporter is optional. A pane that returns true keeps the message it
// holds for the next start, so a quit does not lose it. The window-close
// question says so only then. Read it in a binding, after the pane's Follow.
type KeptInputReporter interface {
	KeepsUnsavedComposer() bool
}

// RecoveryForgetter is optional. A pane that keeps the message being written for
// the next start removes it when the account signs out, because the sign-out
// closes the message and keeps nothing. A quit does not call it: the pane keeps
// the message as it closes.
type RecoveryForgetter interface {
	ForgetComposerRecovery()
}

// HideablePane is optional. The workspace keeps a pane that returns it, hidden
// and unbuilt, while another destination shows, and brings it back on return, so
// what it holds is not lost. A pane that does not return it is closed on leaving.
// The workspace calls Hide only while CanNavigateAway is true, and calls Show
// after the pane is in place again. It closes a hidden pane before the session
// it was made for, and on any other path that closes the active one.
type HideablePane interface {
	FeaturePane
	// Hide stops what the pane does for its own sake: nothing draws, no timer
	// runs and no new load starts. Work that is running, and the windows the
	// pane opened, carry on.
	Hide()
	// Show brings back the first screen of the pane, with one load if one is
	// due. A non-empty composeTo asks for a new message to that address.
	Show(composeTo string)
}

// WindowControls are wired to the window by the app, so the workspace never
// touches it. A nil action does nothing. The title bar follows IsMaximized and
// Buttons, so they read a signal that changes with the window. A nil Buttons
// draws all three.
type WindowControls struct {
	Buttons        func() components.CaptionButtons
	Minimize       func()
	ToggleMaximize func()
	IsMaximized    func() bool
	// Focus brings the main window forward, restored if it was minimized.
	Focus func()
	Close func()
}

type MailViewFactory func(args FeatureViewArgs) FeaturePane

type CalendarViewFactory func(args FeatureViewArgs) FeaturePane

type ContactsViewFactory func(args FeatureViewArgs) FeaturePane

// SessionOpener opens per-account sessions and removes unowned caches.
// *appaccount.AccountSessionFactory implements this interface.
type SessionOpener interface {
	OpenSession(ctx context.Context, accountID domainshared.AccountID) (*appaccount.AccountSession, error)
	RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error
}

type Options struct {
	Workflow               *appaccount.AccountWorkflow
	SessionFactory         SessionOpener
	Microsoft365SetupIssue uiaccount.SetupIssue
	SettingsStore          uisettings.SettingsStore
	MailViewFactory        MailViewFactory
	CalendarViewFactory    CalendarViewFactory
	ContactsViewFactory    ContactsViewFactory
	OnVibrancyChange       func(enabled bool)
	// OnClearNotifications removes the desktop notifications already shown, when
	// the account signs out or reconnects and when the app quits.
	OnClearNotifications func()
	// PostUI runs a function on the main thread, outside any view body. Nil
	// posts to the window that shows the workspace.
	PostUI             func(func())
	SkipInitialRestore bool
	// PopoutHost opens the Mail pane's pop-out windows. Nil leaves Pop out out.
	PopoutHost     uimail.PopoutWindowHost
	WindowControls WindowControls
}

type placeholderPane struct {
	kind    Destination
	account appaccount.ConnectedAccount
}

func (p *placeholderPane) BuildNavigation() {
	ui.Column().Key("placeholder-nav").Style(s.Grow(1), s.Padding(theme.SpaceM)).Children(func() {
		ui.Text(p.kind.String()).Style(s.FontWeight(s.Semibold))
	})
}

func (p *placeholderPane) BuildContent(_ func() components.NavigationMode) {
	summary := uiaccount.MailAccessSummary(p.account.Profile.Capabilities().Mail())
	note := "Mail view is not configured."
	if p.kind == DestinationCalendar {
		summary = uiaccount.CalendarActionsSummary(p.account.Profile.Capabilities().Calendar())
		note = "Calendar view is not configured."
	}
	components.Page(components.PageSpec{
		ID:          "placeholder-" + p.kind.navID(),
		Title:       p.kind.String(),
		Description: components.Fixed("Connected as " + p.account.Profile.Label()),
	}, func() {
		components.SettingsCard(components.SettingsCardSpec{
			ID:          p.kind.navID() + "-summary",
			Title:       p.kind.String(),
			Description: components.Fixed(note),
			Rows: []func(){
				func() { ui.Text(summary) },
			},
		})
	})
}

func (p *placeholderPane) Follow()                                        {}
func (p *placeholderPane) CanNavigateAway() bool                          { return true }
func (p *placeholderPane) SetAccount(account appaccount.ConnectedAccount) { p.account = account }
func (p *placeholderPane) Close()                                         {}
