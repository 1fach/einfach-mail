package components

import (
	"github.com/egoist/mygo/ui"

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
	Description string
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
func SettingsCard(c *ui.Context, s SettingsCardSpec) ui.Element {
	p := theme.Of(c)
	return ui.Column(c.Key(s.ID)).
		Background(p.Card).
		Border(1, p.Divider).
		Radius(theme.RadiusCard).
		Role(ui.RoleGroup).
		Label(s.Title).
		Children(func() {
			ui.Row(c.Key("header")).
				Wrap().
				GapX(theme.SpaceM).
				GapY(theme.SpaceS).
				Padding(theme.SpaceM, theme.SpaceL).
				AlignItems(ui.Center).
				Children(func() {
					if s.Leading != nil {
						s.Leading()
					}
					ui.Column(c.Key("text")).
						Grow(1).
						Basis(settingsMinTextWidth).
						Gap(theme.SpaceXXS).
						Children(func() {
							ui.Text(c, s.Title).Bold()
							if s.Description != "" {
								ui.Text(c, s.Description).FontSize(theme.FontCaption).TextColor(p.TextMuted)
							}
						})
					if s.Trailing != nil {
						ui.Row(c.Key("trailing")).AlignItems(ui.Center).Children(s.Trailing)
					}
				})
			for i, row := range s.Rows {
				ui.Column(c.Key(i)).
					Padding(theme.SpaceM, theme.SpaceL).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Divider).
					Children(row)
			}
		})
}

// settingsMinTextWidth is the narrowest the title and description may get
// before the trailing control wraps below them (14 rem).
const settingsMinTextWidth float32 = 224
