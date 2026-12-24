package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

type SettingsCardSpec struct {
	ID          string
	Title       string
	Description func() string
	Leading     func()
	Trailing    func()
	// Rows must not build another card.
	Rows []func()
}

func SettingsCard(spec SettingsCardSpec) ui.Element {
	p := theme.Of()
	return ui.Column().Key(spec.ID).
		Role(ui.RoleGroup).
		Label(spec.Title).
		Style(
			s.Background(p.Glass.Pill), s.BorderWidth(1), s.BorderColor(p.Glass.PillRim), s.Radius(theme.RadiusCard),
		).
		Children(func() {
			settingsHeader(spec)
			for _, row := range spec.Rows {
				ui.Column().
					Style(s.Padding(theme.SpaceM, theme.SpaceL), s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.Divider)).
					Children(row)
			}
		})
}

func settingsHeader(spec SettingsCardSpec) {
	ui.Row().
		Style(
			s.Wrap(true), s.GapX(theme.SpaceM), s.GapY(theme.SpaceS),
			s.Padding(theme.SpaceM, theme.SpaceL), s.Align(s.Center),
		).
		Children(func() {
			if spec.Leading != nil {
				spec.Leading()
			}
			ui.Column().Style(s.Grow(1), s.Basis(settingsMinTextWidth), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(spec.Title).Style(s.FontWeight(s.Semibold))
				optionalText(spec.Description, s.FontSize(theme.Caption), s.TextColor(theme.Of().TextSubtle))
			})
			if spec.Trailing != nil {
				ui.Row().Style(s.Align(s.Center)).Children(spec.Trailing)
			}
		})
}

// settingsMinTextWidth is 14 rem. Below it the trailing control wraps.
const settingsMinTextWidth float32 = 224
