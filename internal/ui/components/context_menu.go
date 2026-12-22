package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const menuPanelPadding float32 = 5

// glassMenuPanel returns the function that styles the panel of a drawn menu and
// of each submenu: frosted Glass.Menu with a Glass.Rim hairline, 12 px
// corners and the two-part menu shadow.
func glassMenuPanel(c *ui.Context) func(panel ui.Element) {
	p := theme.Of(c)
	minWidth := theme.Scaled(c, theme.MenuWidth)
	return func(panel ui.Element) {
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
func glassMenuItem(c *ui.Context) func(item ui.Element) {
	height := theme.Scaled(c, theme.MenuRowHeight)
	return func(item ui.Element) {
		item.MinHeight(height).Radius(theme.RadiusXS)
	}
}

// GlassMenuOptions styles a context menu drawn with PopoverMenu as frosted
// glass, so a right-click menu looks like the menus of the toolbar buttons:
//
//	row.PopoverMenu(build, components.GlassMenuOptions(c))
func GlassMenuOptions(c *ui.Context) ui.PopoverMenuOptions {
	return ui.PopoverMenuOptions{Panel: glassMenuPanel(c), Item: glassMenuItem(c)}
}

// GlassMenuButtonOptions styles the menu of a button drawn with
// PopoverMenuButton the same way, below the button and lined up with its start.
func GlassMenuButtonOptions(c *ui.Context) ui.PopoverMenuButtonOptions {
	return ui.PopoverMenuButtonOptions{Panel: glassMenuPanel(c), Item: glassMenuItem(c)}
}
