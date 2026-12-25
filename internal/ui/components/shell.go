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
	fits := ui.NewMemo(func() NavigationMode { return NavigationModeFor(c.Size().Get().Width) })
	mode = ui.NewMemo(func() NavigationMode {
		if fits.Get() == NavExpanded && get(spec.SidebarCollapsed) {
			return NavCollapsed
		}
		return fits.Get()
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
				// Only the user's own choice moves the sidebar. The window's width
				// and the pane that has none to show take it at once.
				ui.Watch(fits.Get, func(was, now NavigationMode) {
					// A watch also runs when the window only sizes again to the
					// same width, which is no change.
					if was != now {
						c.DisableAnimations()
					}
				})
				if spec.HideNavigation != nil {
					// Narrow, it only says the drawer shows, which has motion of its own.
					ui.Watch(spec.HideNavigation, func(was, now bool) {
						if was != now && fits.Peek() == NavExpanded {
							c.DisableAnimations()
						}
					})
				}
				shellSidebar(spec, shows)
			}
			shellContent(spec, mode)
		})
	})
	return mode
}

// sidebarWipe takes the sidebar's room in and out along the row, its content
// clipped at the rail rather than laid out narrower.
var sidebarWipe = theme.OpenClose(ui.Transition{})

// shellSidebar shows the sidebar as the user chooses it, and the content beside
// it takes its room as it comes and goes. It is a row of one key, so a sidebar
// brought back while it leaves goes on from where it is. What leaves takes no
// input and no focus.
func shellSidebar(spec ShellSpec, shows func() bool) {
	p := theme.Of()
	fill := func() s.Color {
		if theme.Translucent(get(spec.TranslucentNav)) {
			return p.NavigationTint()
		}
		return p.Navigation
	}
	rows := func() []int {
		if shows() {
			return []int{0}
		}
		return nil
	}
	ui.For(rows, func(i int) int { return i }, func(int) {
		ui.Column().Key("shell-navigation").
			Role(ui.RoleNavigation).
			Label("Navigation").
			Style(
				s.Width(ExpandedPaneWidth), s.NoShrink(true), s.Background(fill),
				s.BorderWidth(0, 1, 0, 0), s.BorderColor(p.Divider),
				ui.Animate(sidebarWipe), s.Enter(s.Collapse(true)), s.Exit(s.Collapse(true)),
			).
			Children(spec.Navigation)
	})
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
