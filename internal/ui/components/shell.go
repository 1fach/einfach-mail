package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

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

// Width returns the width the rail and the sidebar take from the window. Read
// it in a binding, which follows the text size.
func (m NavigationMode) Width() float32 {
	rail := theme.Scaled(RailWidth)
	if m == NavExpanded {
		return rail + ExpandedPaneWidth
	}
	return rail
}

// ContentWidth returns the width left beside the rail and the sidebar in a
// window windowWidth wide, with the sidebar shown where the window has room.
// Read it in a binding, which follows the text size.
func ContentWidth(windowWidth float32) float32 {
	return windowWidth - NavigationModeFor(windowWidth).Width()
}

// ShellSpec describes the application shell: a title bar across the top, and
// under it an app rail, a collapsible sidebar and a content pane. Each builder
// runs once, and the content stays while the sidebar comes and goes: read mode
// in bindings.
type ShellSpec struct {
	// TitleBar builds the title bar across the top. It is optional.
	TitleBar func(mode func() NavigationMode)
	// Rail builds the app rail at the far left. It is optional.
	Rail func()
	// Navigation builds the contents of the sidebar, anew each time it shows.
	// A shell with no Navigation draws no sidebar.
	Navigation func()
	// HideNavigation leaves the sidebar out while a section has none.
	HideNavigation func() bool
	// Content builds the contents of the content pane.
	Content func(mode func() NavigationMode)
	// SidebarCollapsed hides the sidebar in a window that has room for it.
	SidebarCollapsed func() bool
	// TranslucentNav lets the window's vibrancy material show through the
	// sidebar surface, when the window has one. The content pane stays
	// opaque either way.
	TranslucentNav func() bool
}

// Shell builds the application shell and returns the navigation mode it chooses
// from the window width and SidebarCollapsed, to read in bindings. The sidebar
// is a labeled navigation landmark and the content pane the main landmark.
func Shell(spec ShellSpec) (mode func() NavigationMode) {
	c := ui.Current()
	mode = ui.NewMemo(func() NavigationMode {
		fits := NavigationModeFor(c.Size().Get().Width)
		if fits == NavExpanded && get(spec.SidebarCollapsed) {
			return NavCollapsed
		}
		return fits
	}).Get
	ui.Column().Key("shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if spec.TitleBar != nil {
			spec.TitleBar(mode)
		}
		ui.Row().Key("shell-body").Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch)).Children(func() {
			if spec.Rail != nil {
				spec.Rail()
			}
			if spec.Navigation != nil {
				shows := func() bool { return mode() == NavExpanded && !get(spec.HideNavigation) }
				ui.Show(shows, func() { shellSidebar(spec) })
			}
			shellContent(spec, mode)
		})
	})
	return mode
}

func shellSidebar(spec ShellSpec) {
	p := theme.Of()
	fill := func() s.Color {
		if theme.Translucent(get(spec.TranslucentNav)) {
			return p.NavigationTint()
		}
		return p.Navigation
	}
	ui.Column().Key("shell-navigation").
		Role(ui.RoleNavigation).
		Label("Navigation").
		Style(
			s.Width(ExpandedPaneWidth), s.NoShrink(true), s.Background(fill),
			s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.Divider),
		).
		Children(spec.Navigation)
}

func shellContent(spec ShellSpec, mode func() NavigationMode) {
	ui.Column().Key("shell-content").
		Role(ui.RoleMain).
		Style(s.Grow(1), s.MinWidth(0), s.Background(theme.Of().Content)).
		Children(func() {
			if spec.Content != nil {
				spec.Content(mode)
			}
		})
}
