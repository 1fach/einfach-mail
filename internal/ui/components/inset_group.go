package components

import (
	"github.com/egoist/mygo/style"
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
func InsetGroup(s InsetGroupSpec) ui.Element {
	p := theme.Of()
	surface := p.Card
	if s.Elevated {
		surface = p.Elevated
	}
	// TODO(mygo 1.0): .Background(surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Column().Key(s.ID).
		Style(style.Background(surface), style.BorderWidth(1), style.BorderColor(p.Divider), style.Radius(theme.RadiusCard)).
		Role(ui.RoleGroup).
		Label(s.Label).
		Children(func() {
			for i, row := range s.Rows {
				var key any = row.ID
				if row.ID == "" {
					key = i
				}
				// TODO(mygo 1.0): .BorderWidth(boolToWidth(i > 0)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Column().Key(key).
					Style(style.BorderColor(p.Divider), style.BorderWidth(boolToWidth(i > 0), 0, 0, 0)).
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
func PreferenceRow(s PreferenceRowSpec) ui.Element {
	p := theme.Of()
	return ui.Row().Key(s.ID).
		Style(style.Align(style.Center), style.Gap(theme.SpaceM), style.Padding(theme.SpaceM, theme.SpaceL)).
		Children(func() {
			if s.Leading != nil {
				ui.Row().Key("leading").Style(style.NoShrink(true), style.Align(style.Center)).Children(s.Leading)
			}
			ui.Column().Key("text").
				Style(style.Grow(1), style.Shrink(1), style.MinWidth(theme.Scaled(preferenceMinTextWidth)), style.Gap(theme.SpaceXXS)).
				Children(func() {
					if s.Title != "" {
						// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.Title).Style(style.FontSize(theme.Body()), style.TextColor(p.Text))
					}
					if s.Description != "" {
						// TODO(mygo 1.0): .TextColor(p.TextSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(s.Description).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextSubtle))
					}
				})
			if s.Trailing != nil {
				ui.Row().Key("trailing").Style(style.NoShrink(true), style.Align(style.Center)).Children(s.Trailing)
			}
		})
}
