package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// Navigation pane dimensions in device-independent pixels at the usual text
// size, from the 16 px rem of the reference design. The rail holds icons, which
// grow with the desktop's text size, so [NavigationMode.Width] scales it. The
// expanded pane keeps its width: a label that no longer fits is truncated,
// where a wider pane would take room from the content beside it.
const (
	// ExpandedPaneWidth is the width of the full navigation pane (16 rem).
	ExpandedPaneWidth float32 = 256
	// RailWidth is the width of the icon rail: one 36 px item between 8 px
	// of padding on each side (3.25 rem).
	RailWidth float32 = 52
	// ExpandedMinWindowWidth is the narrowest window that shows the
	// expanded pane (69 rem): the pane plus the default mail list, the
	// minimum reader and the split handle reserve. Narrower windows show
	// the rail.
	ExpandedMinWindowWidth float32 = 1104
)

// NavigationMode says how the navigation pane shows itself in a window.
type NavigationMode int

// Navigation pane modes.
const (
	// NavExpanded shows the full pane beside the content.
	NavExpanded NavigationMode = iota
	// NavRail shows an icon rail beside the content.
	NavRail
)

// NavigationModeFor returns the mode for a window windowWidth wide. Every view
// reads the mode from this one function, so the pane and the content beside it
// never disagree about how much room each has.
func NavigationModeFor(windowWidth float32) NavigationMode {
	if windowWidth >= ExpandedMinWindowWidth {
		return NavExpanded
	}
	return NavRail
}

// Width returns the width the pane takes from the window.
func (m NavigationMode) Width(c *ui.Context) float32 {
	if m == NavExpanded {
		return ExpandedPaneWidth
	}
	return theme.Scaled(c, RailWidth)
}

// ContentWidth returns the width left beside the pane in a window windowWidth
// wide.
func ContentWidth(c *ui.Context, windowWidth float32) float32 {
	return windowWidth - NavigationModeFor(windowWidth).Width(c)
}

// ShellSpec describes the application shell: a navigation pane or rail beside
// a content pane.
type ShellSpec struct {
	// Navigation builds the contents of the navigation pane for the mode.
	Navigation func(mode NavigationMode)
	// Content builds the contents of the content pane for the mode.
	Content func(mode NavigationMode)
	// TranslucentNav lets the window's vibrancy material show through the
	// navigation surface, when the window has one. The content pane stays
	// opaque either way.
	TranslucentNav bool
}

// Shell builds the application shell and returns the navigation mode it chose
// from the window width. The navigation pane is a labeled navigation landmark
// and the content pane the main landmark.
func Shell(c *ui.Context, s ShellSpec) NavigationMode {
	width, _ := c.Size()
	mode := NavigationModeFor(width)
	p := theme.Of(c)
	navFill := p.Navigation
	if theme.Translucent(c, s.TranslucentNav) {
		navFill = p.NavigationTint()
	}

	ui.Row(c.Key("shell")).Fill().AlignItems(ui.Stretch).Children(func() {
		nav := ui.Column(c.Key("shell-navigation")).
			Width(mode.Width(c)).
			Shrink(0).
			Background(navFill).
			BorderWidth(0, 1, 0, 0).
			BorderColor(p.Divider).
			Role(ui.RoleNavigation).
			Label("Navigation")
		if mode == NavRail {
			nav.PaddingX(theme.SpaceS)
		}
		nav.Children(func() {
			if s.Navigation != nil {
				s.Navigation(mode)
			}
		})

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
	return mode
}
