package components

import (
	"github.com/egoist/mygo/style"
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
func SettingsCard(s SettingsCardSpec) ui.Element {
	p := theme.Of()
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Column().Key(s.ID).
		Style(style.Background(p.Card), style.BorderWidth(1), style.BorderColor(p.Divider), style.Radius(theme.RadiusCard)).
		Role(ui.RoleGroup).
		Label(s.Title).
		Children(func() {
			ui.Row().Key("header").
				Style(style.Wrap(true), style.GapX(theme.SpaceM), style.GapY(theme.SpaceS), style.Padding(theme.SpaceM, theme.SpaceL), style.Align(style.Center)).
				Children(func() {
					if s.Leading != nil {
						s.Leading()
					}
					ui.Column().Key("text").
						Style(style.Grow(1), style.Basis(settingsMinTextWidth), style.Gap(theme.SpaceXXS)).
						Children(func() {
							ui.Text(s.Title).Style(style.FontWeight(style.Bold))
							if s.Description != "" {
								// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(s.Description).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
							}
						})
					if s.Trailing != nil {
						ui.Row().Key("trailing").Style(style.Align(style.Center)).Children(s.Trailing)
					}
				})
			for i, row := range s.Rows {
				// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Key(i).
					Style(style.Padding(theme.SpaceM, theme.SpaceL), style.BorderColor(p.Divider), style.BorderWidth(1, 0, 0, 0)).
					Children(row)
			}
		})
}

// settingsMinTextWidth is the narrowest the title and description may get
// before the trailing control wraps below them (14 rem).
const settingsMinTextWidth float32 = 224
