package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// SettingsCardSpec describes a titled card that holds one setting or one group
// of related facts.
type SettingsCardSpec struct {
	// ID is unique among siblings and keys the card.
	ID string
	// Title names the card.
	Title string
	// Description is secondary text under the title.
	Description func() string
	// Leading builds an icon or avatar before the title.
	Leading func()
	// Trailing builds the control at the end of the header row. It wraps
	// below the text when the card is narrow.
	Trailing func()
	// Rows build the body rows, each under a hairline. A card never holds
	// another card.
	Rows []func()
}

// SettingsCard builds a group surface with a header row and optional body
// rows. The card is a labeled group so assistive technology reads its title
// with the controls it holds.
func SettingsCard(spec SettingsCardSpec) ui.Element {
	p := theme.Of()
	return ui.Column().Key(spec.ID).
		Role(ui.RoleGroup).
		Label(spec.Title).
		Style(
			s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard),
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
				ui.Text(spec.Title).Style(s.FontWeight(s.Bold))
				optionalText(spec.Description, s.FontSize(theme.Caption), s.TextColor(theme.Of().TextMuted))
			})
			if spec.Trailing != nil {
				ui.Row().Style(s.Align(s.Center)).Children(spec.Trailing)
			}
		})
}

// settingsMinTextWidth is the narrowest the title and description may get
// before the trailing control wraps below them (14 rem).
const settingsMinTextWidth float32 = 224
