package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// Shell dimensions in device-independent pixels at the usual text size, from
// the 16 px rem of the reference design. The shell is an L of the title bar and
// the app rail around the secondary sidebar and the content. The rail holds
// icons, which grow with the desktop's text size, so [NavigationMode.Width]
// scales it. The sidebar keeps its width: a label that no longer fits is
// truncated, where a wider pane would take room from the content beside it.
const (
	// ExpandedPaneWidth is the width of the secondary sidebar.
	ExpandedPaneWidth float32 = theme.SidebarWidth
	// RailWidth is the width of the permanent app rail.
	RailWidth float32 = theme.AppRailWidth
	// ExpandedMinWindowWidth is the narrowest window that shows the sidebar
	// beside the rail (72 rem): the rail, the sidebar, the default mail list,
	// the minimum reader and the split handle reserve. Narrower windows keep
	// the rail and reach the sidebar through a drawer.
	ExpandedMinWindowWidth float32 = 1152
)

// NavigationMode says how the sidebar shows itself in a window. The app rail is
// there in every mode.
type NavigationMode int

// Navigation pane modes.
const (
	// NavExpanded shows the sidebar beside the rail and the content.
	NavExpanded NavigationMode = iota
	// NavRail shows only the rail, because the window is too narrow for the
	// sidebar. The sidebar opens as a drawer on demand.
	NavRail
	// NavCollapsed shows only the rail in a window wide enough for the
	// sidebar, because the user hid it. The content takes its room.
	NavCollapsed
)

// NavigationModeFor returns the mode for a window windowWidth wide when the
// user has not hidden the sidebar. Every view reads the mode from this one
// function, so the sidebar and the content beside it never disagree about how
// much room each has.
func NavigationModeFor(windowWidth float32) NavigationMode {
	if windowWidth >= ExpandedMinWindowWidth {
		return NavExpanded
	}
	return NavRail
}

// Width returns the width the rail and the sidebar take from the window.
func (m NavigationMode) Width(c *ui.Context) float32 {
	rail := theme.Scaled(c, RailWidth)
	if m == NavExpanded {
		return rail + ExpandedPaneWidth
	}
	return rail
}

// ContentWidth returns the width left beside the rail and the sidebar in a
// window windowWidth wide, with the sidebar shown where the window has room.
func ContentWidth(c *ui.Context, windowWidth float32) float32 {
	return windowWidth - NavigationModeFor(windowWidth).Width(c)
}

// ShellSpec describes the application shell: a title bar across the top, and
// under it an app rail, a collapsible sidebar and a content pane.
type ShellSpec struct {
	// TitleBar builds the title bar across the top for the mode. It is
	// optional.
	TitleBar func(mode NavigationMode)
	// Rail builds the app rail at the far left. It is optional.
	Rail func()
	// Navigation builds the contents of the sidebar for the mode. A shell
	// with no Navigation draws no sidebar.
	Navigation func(mode NavigationMode)
	// Content builds the contents of the content pane for the mode.
	Content func(mode NavigationMode)
	// SidebarCollapsed hides the sidebar in a window that has room for it.
	SidebarCollapsed bool
	// TranslucentNav lets the window's vibrancy material show through the
	// sidebar surface, when the window has one. The content pane stays
	// opaque either way.
	TranslucentNav bool
}

// Shell builds the application shell and returns the navigation mode it chose
// from the window width and SidebarCollapsed. The sidebar is a labeled
// navigation landmark and the content pane the main landmark.
func Shell(c *ui.Context, s ShellSpec) NavigationMode {
	width, _ := c.Size()
	mode := NavigationModeFor(width)
	if mode == NavExpanded && s.SidebarCollapsed {
		mode = NavCollapsed
	}
	p := theme.Of(c)
	navFill := p.Navigation
	if theme.Translucent(c, s.TranslucentNav) {
		navFill = p.NavigationTint()
	}

	ui.Column(c.Key("shell")).Fill().Children(func() {
		if s.TitleBar != nil {
			s.TitleBar(mode)
		}
		ui.Row(c.Key("shell-body")).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			if s.Rail != nil {
				s.Rail()
			}
			if s.Navigation != nil && mode == NavExpanded {
				ui.Column(c.Key("shell-navigation")).
					Width(ExpandedPaneWidth).
					Shrink(0).
					Background(navFill).
					BorderWidth(0, 1, 0, 0).
					BorderColor(p.Divider).
					Role(ui.RoleNavigation).
					Label("Navigation").
					Children(func() { s.Navigation(mode) })
			}
			ui.Column(c.Key("shell-content")).
				Grow(1).
				MinWidth(0).
				Background(p.Content).
				Role(ui.RoleMain).
				Children(func() {
					if s.Content != nil {
						s.Content(mode)
					}
				})
		})
	})
	return mode
}
