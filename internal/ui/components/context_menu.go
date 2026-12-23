package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const menuPanelPadding float32 = 5

// GlassMenu gives a menu drawn in the window the app's look.
func GlassMenu(build func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		// A menu takes constant styles, because it is built anew each time it
		// opens.
		m.Style(GlassPanel(), s.MinWidth(theme.Scaled(theme.MenuWidth)))
		m.ItemStyle(s.MinHeight(theme.Scaled(theme.MenuRowHeight)), s.Radius(theme.RadiusXS))
		build(m)
	}
}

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
