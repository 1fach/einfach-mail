package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const menuPanelPadding float32 = 5

// GlassMenu returns build with the look of the app's menus, for any menu drawn
// in the window:
//
//	row.PopoverMenu(components.GlassMenu(build))
//	btn.PopoverMenuButton(components.GlassMenu(build), ui.PopoverMenuButtonOptions{Open: open})
func GlassMenu(build func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		// A menu takes constant styles; it is built anew each time it opens.
		m.Style(GlassPanel(), s.MinWidth(theme.Scaled(theme.MenuWidth)))
		m.ItemStyle(s.MinHeight(theme.Scaled(theme.MenuRowHeight)), s.Radius(theme.RadiusXS))
		build(m)
	}
}

// GlassPanel returns the style of a floating panel, such as that of a menu:
// frosted Glass.Menu with a Glass.Rim hairline, 12 px corners and the two-part
// menu shadow.
func GlassPanel() s.Attr {
	p := theme.Of()
	return s.Of(
		s.Background(p.Glass.Menu), s.BorderWidth(1), s.BorderColor(p.Glass.Rim),
		s.Radius(theme.RadiusM), s.Padding(menuPanelPadding),
		s.Shadow(
			s.BoxShadow{Y: 2, Blur: 6, Color: p.ShadowAmbient},
			s.BoxShadow{Y: 16, Blur: 40, Spread: -4, Color: p.ShadowKey},
		),
	)
}
