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

// Destination identifies a top-level workspace destination.
type Destination int

// Available workspace destinations in rail/switcher order.
const (
	DestinationMail Destination = iota + 1
	DestinationCalendar
	DestinationSettings
)

// String returns the user-facing destination name.
func (d Destination) String() string {
	switch d {
	case DestinationMail:
		return "Mail"
	case DestinationCalendar:
		return "Calendar"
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
	case DestinationSettings:
		return "nav-settings"
	default:
		return "nav-unknown"
	}
}

// FeaturePane is a pluggable destination view mounted inside the Workspace
// content area (such as the Mail and Calendar views).
// Each builder runs once each time its part shows, and follows the pane's state
// in bindings.
type FeaturePane interface {
	BuildContent(mode func() components.NavigationMode)
	BuildNavigation()
	// Follow makes the binding that calls it run again at each change of the
	// pane, so the workspace can read CanNavigateAway and the optional
	// interfaces in its own bindings.
	Follow()
	CanNavigateAway() bool
	Close()
}

// FeatureViewArgs passes the connected account, shared AccountSession, and
// workspace callbacks when constructing a Mail or Calendar pane.
type FeatureViewArgs struct {
	Account           appaccount.ConnectedAccount
	Session           *appaccount.AccountSession
	RequestPermission func(appaccount.PermissionRequest)
	// PostUI runs a function on the main thread, outside any view body, and
	// drops it once the workspace is closed.
	PostUI func(func())
	// NotificationMode returns how much a new-mail notification may show,
	// following the Settings choice live.
	NotificationMode func() appmail.NotificationDetail
	// SidebarCollapsed reports whether the pane's sidebar is hidden, because
	// the user collapsed it or the window is too narrow to show it. A binding
	// that calls it follows it.
	SidebarCollapsed func() bool
	// ToggleSidebar hides or shows the sidebar: it collapses it in a wide
	// window and opens the drawer in a narrow one.
	ToggleSidebar func()
	// CloseDrawer closes the drawer of a narrow window and leaves the focus
	// to the caller. An action of the pane's navigation calls it before it
	// opens something that takes the focus.
	CloseDrawer func()
	// Covered reports whether the Settings dialog or the drawer covers the
	// pane, which then must not take the focus.
	Covered func() bool
	// BuildSidebarToggle builds the sidebar toggle button, for a pane whose own
	// header strip hosts it (see [SidebarToggleOwner]).
	BuildSidebarToggle func()
	// PopoutHost opens the composer and the open message in windows of their
	// own. Nil leaves Pop out out.
	PopoutHost uimail.PopoutWindowHost
	// SetUnread shows or hides the unread dot on the pane's rail item.
	SetUnread func(has bool)
}

// FolderTitler is an optional interface of a FeaturePane. The window title
// adds the name it returns, such as the open folder, while the sidebar that
// would show it is hidden.
type FolderTitler interface {
	FolderTitle() string
}

// SidebarToggleOwner is an optional interface of a FeaturePane. A pane that
// returns true builds the sidebar toggle in its own header strip, from
// [FeatureViewArgs.BuildSidebarToggle], so the title bar leaves it out.
type SidebarToggleOwner interface {
	OwnsSidebarToggle() bool
}

// WindowControls are the window actions the title bar's caption buttons run.
// The app wires them to its window, so the workspace never touches the window
// itself. A nil action does nothing. The title bar follows IsMaximized, so it
// reads a signal that changes with the window.
type WindowControls struct {
	Minimize       func()
	ToggleMaximize func()
	IsMaximized    func() bool
	Close          func()
}

// MailViewFactory constructs the Mail feature pane for a connected session.
type MailViewFactory func(args FeatureViewArgs) FeaturePane

// CalendarViewFactory constructs the Calendar feature pane for a connected session.
type CalendarViewFactory func(args FeatureViewArgs) FeaturePane

// SessionOpener opens per-account sessions and removes unowned caches.
// *appaccount.AccountSessionFactory implements this interface.
type SessionOpener interface {
	OpenSession(ctx context.Context, accountID domainshared.AccountID) (*appaccount.AccountSession, error)
	RemoveAccountCache(ctx context.Context, accountID domainshared.AccountID) error
}

// Options configures a Workspace.
type Options struct {
	Workflow               *appaccount.AccountWorkflow
	SessionFactory         SessionOpener
	Microsoft365SetupIssue uiaccount.SetupIssue
	SettingsStore          uisettings.SettingsStore
	MailViewFactory        MailViewFactory
	CalendarViewFactory    CalendarViewFactory
	OnVibrancyChange       func(enabled bool)
	// OnClearNotifications removes the desktop notifications already shown,
	// when the account signs out or reconnects and when the app quits.
	OnClearNotifications func()
	// PostUI runs a function on the main thread, outside any view body. Nil
	// posts to the window that shows the workspace.
	PostUI             func(func())
	SkipInitialRestore bool
	// PopoutHost opens the Mail pane's pop-out windows. Nil leaves Pop out out.
	PopoutHost uimail.PopoutWindowHost
	// WindowControls run the title bar's Minimize, Maximize and Close.
	WindowControls WindowControls
}

type placeholderPane struct {
	kind    Destination
	account appaccount.ConnectedAccount
}

func (p *placeholderPane) BuildNavigation() {
	ui.Column().Key("placeholder-nav").Style(s.Grow(1), s.Padding(theme.SpaceM)).Children(func() {
		ui.Text(p.kind.String()).Style(s.FontWeight(s.Bold))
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

func (p *placeholderPane) Follow()               {}
func (p *placeholderPane) CanNavigateAway() bool { return true }
func (p *placeholderPane) Close()                {}
