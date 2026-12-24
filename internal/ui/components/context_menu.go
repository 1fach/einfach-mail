package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	menuPanelPadding float32 = 5
	menuPanelRadius  float32 = 10
	menuRowGap       float32 = 10
	menuRowPadStart  float32 = 8
	menuRowPadEnd    float32 = 10
)

// GlassMenu gives a menu drawn in the window the app's look.
func GlassMenu(build func(m *ui.Menu)) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		// A menu takes constant styles, because it is built anew each time it
		// opens.
		m.Style(GlassPanel(), s.MinWidth(theme.Scaled(theme.MenuWidth)))
		m.ItemStyle(
			s.MinHeight(theme.Scaled(theme.MenuRowHeight)), s.Radius(theme.RadiusXS),
			s.Padding(0, menuRowPadEnd, 0, menuRowPadStart), s.Gap(menuRowGap), s.FontSize(theme.Label()),
		)
		build(m)
	}
}

func GlassPanel() s.Attr {
	p := theme.Of()
	return s.Of(
		s.Background(p.Glass.Menu), s.BorderWidth(1), s.BorderColor(p.Glass.Edge),
		s.Radius(menuPanelRadius), s.Padding(menuPanelPadding),
		s.Shadow(
			s.BoxShadow{Y: 2, Blur: 6, Color: p.ShadowAmbient},
			s.BoxShadow{Y: 16, Blur: 40, Spread: -4, Color: p.ShadowKey},
		),
	)
}

// MenuItemSpec is an item of a [GlassMenu] that shows an icon.
type MenuItemSpec struct {
	Label    string
	Subtitle string
	// StrongLabel sets the label in a semibold 13 px face, for an item that
	// leads with a name, such as the host of a link.
	StrongLabel bool
	Icon        *ui.SVG
	Danger      bool
	Disabled    bool
	OnClick     func()
}

// MenuItem adds an item to m that draws a 16 px icon before its label. The icon
// is muted, red for a dangerous item, and takes the highlight's text color
// while the item is the one under the pointer or the keys.
//
// MyGo paints the highlight of a drawn menu itself, a solid fill of the
// theme's accent with its text color, over the item's style and whatever its
// Content makes, so a soft tint cannot replace it from here. The icon follows
// the highlight so that it stays legible on it. The item keeps MyGo's pointer,
// keyboard and assistive technology behavior.
func MenuItem(m *ui.Menu, spec MenuItemSpec) *ui.MenuItem {
	item := m.Item(spec.Label).Disabled(spec.Disabled).Content(func(content ui.MenuItemContent) {
		menuItemContent(spec, content)
	})
	if spec.Danger {
		item.Danger()
	}
	if spec.OnClick != nil {
		item.OnClick(spec.OnClick)
	}
	return item
}

func menuItemContent(spec MenuItemSpec, content ui.MenuItemContent) {
	p := theme.Of()
	ui.Row().Style(s.Align(s.Center), s.Gap(menuRowGap)).Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(
				s.FontSize(theme.Length(theme.IconS)), s.NoShrink(true),
				s.Dynamic(func() s.Attr { return menuIconLook(p, spec, content.Highlighted.Get()) }),
			)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(spec.Label).Style(s.SingleLine(true), spec.labelLook())
			if spec.Subtitle != "" {
				ui.Text(spec.Subtitle).Style(s.FontSize(theme.Caption), s.SingleLine(true), s.Dynamic(func() s.Attr {
					if content.Highlighted.Get() {
						return s.TextColor(p.OnPrimary)
					}
					return s.TextColor(p.TextSubtle)
				}))
			}
		})
	})
}

func (m MenuItemSpec) labelLook() s.Attr {
	if m.StrongLabel {
		return s.Of(s.FontSize(theme.Label), s.FontWeight(s.Semibold))
	}
	return s.Of()
}

// menuIconLook is the icon's color: the highlight's text color on the
// highlight, and a muted one, or red, otherwise.
func menuIconLook(p theme.Palette, spec MenuItemSpec, highlighted bool) s.Attr {
	switch {
	case spec.Disabled:
		return s.TextColor(p.TextDisabled)
	case highlighted:
		return s.TextColor(p.OnPrimary)
	case spec.Danger:
		return s.TextColor(p.Danger.Base)
	default:
		return s.TextColor(p.TextMuted)
	}
}
