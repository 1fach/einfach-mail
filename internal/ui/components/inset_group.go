package components

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// preferenceMinTextWidth is the narrowest the title and description of a row
// may get before they wrap, at the usual text size.
const preferenceMinTextWidth float32 = 160

// InsetGroupSpec describes a card of preference rows split by hairlines.
type InsetGroupSpec struct {
	// ID is unique among siblings and keys the group.
	ID string
	// Label names the group for assistive technology.
	Label string
	// Elevated draws the group on the Elevated surface instead of the Card
	// one, for a group that sits on a card or a dialog.
	Elevated bool
	// Rows are the rows, in order. A 1 px divider sits between two rows,
	// never before the first or after the last.
	Rows []InsetRow
}

// InsetRow is one row of an [InsetGroup].
type InsetRow struct {
	// ID is unique among the group's rows and keys the row, so a row added or
	// removed before it does not move its focus or state. A row without an
	// ID is keyed by its position.
	ID string
	// Build builds the row, usually with [PreferenceRow].
	Build func()
}

// InsetGroup builds a 12 px rounded card that holds preference rows. It is a
// labeled group, so assistive technology reads its label with the controls it
// holds.
func InsetGroup(c *ui.Context, s InsetGroupSpec) ui.Element {
	p := theme.Of(c)
	surface := p.Card
	if s.Elevated {
		surface = p.Elevated
	}
	return ui.Column(c.Key(s.ID)).
		Background(surface).
		Border(1, p.Divider).
		Radius(theme.RadiusCard).
		Role(ui.RoleGroup).
		Label(s.Label).
		Children(func() {
			for i, row := range s.Rows {
				var key any = row.ID
				if row.ID == "" {
					key = i
				}
				ui.Column(c.Key(key)).
					BorderWidth(boolToWidth(i > 0), 0, 0, 0).
					BorderColor(p.Divider).
					Children(row.Build)
			}
		})
}

func boolToWidth(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

// PreferenceRowSpec describes one preference: what it is, and the control that
// sets it at the row's end.
type PreferenceRowSpec struct {
	// ID is unique among siblings and keys the row.
	ID string
	// Title names the preference.
	Title string
	// Description is secondary text under the title.
	Description string
	// Leading builds an icon or a swatch before the text.
	Leading func()
	// Trailing builds the control at the end of the row, such as a switch or
	// a menu button. It keeps its size, and the text wraps beside it.
	Trailing func()
}

// PreferenceRow builds a row of leading content, a title with its description
// and a trailing control, vertically centered. The title and description wrap
// at larger text sizes instead of pushing the control out of the row.
func PreferenceRow(c *ui.Context, s PreferenceRowSpec) ui.Element {
	p := theme.Of(c)
	return ui.Row(c.Key(s.ID)).
		AlignItems(ui.Center).
		Gap(theme.SpaceM).
		Padding(theme.SpaceM, theme.SpaceL).
		Children(func() {
			if s.Leading != nil {
				ui.Row(c.Key("leading")).Shrink(0).AlignItems(ui.Center).Children(s.Leading)
			}
			ui.Column(c.Key("text")).
				Grow(1).
				Shrink(1).
				MinWidth(theme.Scaled(c, preferenceMinTextWidth)).
				Gap(theme.SpaceXXS).
				Children(func() {
					if s.Title != "" {
						ui.Text(c, s.Title).FontSize(theme.Body(c)).TextColor(p.Text)
					}
					if s.Description != "" {
						ui.Text(c, s.Description).FontSize(theme.Caption(c)).TextColor(p.TextSubtle)
					}
				})
			if s.Trailing != nil {
				ui.Row(c.Key("trailing")).Shrink(0).AlignItems(ui.Center).Children(s.Trailing)
			}
		})
}
