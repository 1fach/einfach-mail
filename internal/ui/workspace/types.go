package workspace

import (
	"context"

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
type FeaturePane interface {
	BuildContent(c *ui.Context, mode components.NavigationMode)
	BuildNavigation(c *ui.Context, mode components.NavigationMode)
	CanNavigateAway() bool
	Close()
}

// FeatureViewArgs passes the connected account, shared AccountSession, and
// workspace callbacks when constructing a Mail or Calendar pane.
type FeatureViewArgs struct {
	Account           appaccount.ConnectedAccount
	Session           *appaccount.AccountSession
	RequestPermission func(appaccount.PermissionRequest)
	PostUI            func(func())
	// NotificationMode returns how much a new-mail notification may show,
	// following the Settings choice live.
	NotificationMode func() appmail.NotificationDetail
	// SidebarCollapsed reports whether the pane's sidebar is hidden, because
	// the user collapsed it or the window is too narrow to show it.
	SidebarCollapsed func() bool
	// ToggleSidebar hides or shows the sidebar: it collapses it in a wide
	// window and opens the drawer in a narrow one.
	ToggleSidebar func()
	// BuildSidebarToggle builds the sidebar toggle button, for a pane whose own
	// header strip hosts it (see [SidebarToggleOwner]).
	BuildSidebarToggle func(c *ui.Context)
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
// itself. A nil action does nothing.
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
	PostUI               func(func())
	SkipInitialRestore   bool
	// PopoutHost opens the Mail pane's pop-out windows. Nil leaves Pop out out.
	PopoutHost uimail.PopoutWindowHost
	// WindowControls run the title bar's Minimize, Maximize and Close.
	WindowControls WindowControls
}

type placeholderPane struct {
	kind    Destination
	account appaccount.ConnectedAccount
}

func (p *placeholderPane) BuildNavigation(c *ui.Context, _ components.NavigationMode) {
	ui.Column(c.Key("placeholder-nav")).Grow(1).Padding(theme.SpaceM).Children(func() {
		ui.Text(c, p.kind.String()).Bold()
	})
}

func (p *placeholderPane) BuildContent(c *ui.Context, _ components.NavigationMode) {
	summary := uiaccount.MailAccessSummary(p.account.Profile.Capabilities().Mail())
	note := "Mail view is not configured."
	if p.kind == DestinationCalendar {
		summary = uiaccount.CalendarActionsSummary(p.account.Profile.Capabilities().Calendar())
		note = "Calendar view is not configured."
	}
	components.Page(c, components.PageSpec{
		ID:          "placeholder-" + p.kind.navID(),
		Title:       p.kind.String(),
		Description: "Connected as " + p.account.Profile.Label(),
	}, func() {
		components.SettingsCard(c, components.SettingsCardSpec{
			ID:          p.kind.navID() + "-summary",
			Title:       p.kind.String(),
			Description: note,
			Rows: []func(){
				func() { ui.Text(c, summary) },
			},
		})
	})
}

func (p *placeholderPane) CanNavigateAway() bool { return true }
func (p *placeholderPane) Close()                {}
