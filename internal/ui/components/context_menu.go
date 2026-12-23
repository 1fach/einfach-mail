package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const menuPanelPadding float32 = 5

// glassMenuPanel returns the function that styles the panel of a drawn menu and
// of each submenu: frosted Glass.Menu with a Glass.Rim hairline, 12 px
// corners and the two-part menu shadow.
func glassMenuPanel() func(panel ui.Element) {
	p := theme.Of()
	minWidth := theme.Scaled(theme.MenuWidth)
	return func(panel ui.Element) {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .NoShadow is an attribute now: put s.Shadow(s.BoxShadow{}), no shadow, in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		panel.Background(p.Glass.Menu).
			Border(1, p.Glass.Rim).
			Radius(theme.RadiusM).
			Padding(menuPanelPadding).
			MinWidth(minWidth).
			NoShadow().
			Shadow(0, 2, 6, 0, p.ShadowAmbient).
			Shadow(0, 16, 40, -4, p.ShadowKey)
	}
}

// glassMenuItem returns the function that gives each row of a drawn menu its
// 30 px height and soft corners.
func glassMenuItem() func(item ui.Element) {
	height := theme.Scaled(theme.MenuRowHeight)
	return func(item ui.Element) {
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
		item.MinHeight(height).Radius(theme.RadiusXS)
	}
}

// TODO(mygo 1.0): ui.PopoverMenuOptions is gone: el.PopoverMenu(build) takes none; style the menu in build: Panel is m.Style(...), Item is m.ItemStyle(...)
// GlassMenuOptions styles a context menu drawn with PopoverMenu as frosted
// glass, so a right-click menu looks like the menus of the toolbar buttons:
//
//	row.PopoverMenu(build, components.GlassMenuOptions(c))
func GlassMenuOptions() ui.PopoverMenuOptions {
	return ui.PopoverMenuOptions{Panel: glassMenuPanel(), Item: glassMenuItem()}
}

// GlassMenuButtonOptions styles the menu of a button drawn with
// PopoverMenuButton the same way, below the button and lined up with its start.
func GlassMenuButtonOptions() ui.PopoverMenuButtonOptions {
	return ui.PopoverMenuButtonOptions{Panel: glassMenuPanel(), Item: glassMenuItem()}
}
