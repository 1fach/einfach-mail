package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// Shell dimensions are in device-independent pixels at the usual text size (16
// px rem). The rail scales with the desktop's text size because its icons grow.
// The sidebar keeps its width and truncates labels, so the content does not
// lose room.
const (
	ExpandedPaneWidth float32 = theme.SidebarWidth
	RailWidth         float32 = theme.AppRailWidth
	// ExpandedMinWindowWidth is 72 rem: the rail, sidebar, default mail list,
	// minimum reader and split handle reserve.
	ExpandedMinWindowWidth float32 = 1152
)

// NavigationMode says how the sidebar shows. The rail shows in every mode.
type NavigationMode int

const (
	NavExpanded NavigationMode = iota
	// NavRail means the window is too narrow for the sidebar, which opens as a
	// drawer.
	NavRail
	// NavCollapsed means the user hid the sidebar in a window wide enough for
	// it.
	NavCollapsed
)

// NavigationModeFor is the one place every view reads the mode from, so the
// sidebar and the content never disagree about their room.
func NavigationModeFor(windowWidth float32) NavigationMode {
	if windowWidth >= ExpandedMinWindowWidth {
		return NavExpanded
	}
	return NavRail
}

// Width follows the text size, so read it in a binding.
func (m NavigationMode) Width() float32 {
	rail := theme.Scaled(RailWidth)
	if m == NavExpanded {
		return rail + ExpandedPaneWidth
	}
	return rail
}

// ContentWidth assumes the sidebar shows where there is room. Read it in a
// binding, which follows the text size.
func ContentWidth(windowWidth float32) float32 {
	return windowWidth - NavigationModeFor(windowWidth).Width()
}

// ShellSpec's builders run once, and the content stays while the sidebar comes
// and goes: read mode in bindings.
type ShellSpec struct {
	TitleBar func(mode func() NavigationMode)
	Rail     func()
	// Navigation is built anew each time the sidebar shows. Nil draws no
	// sidebar.
	Navigation       func()
	HideNavigation   func() bool
	Content          func(mode func() NavigationMode)
	SidebarCollapsed func() bool
	// TranslucentNav lets the window's vibrancy material, if any, show through
	// the sidebar only.
	TranslucentNav func() bool
}

// Shell returns the navigation mode, to read in bindings.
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
