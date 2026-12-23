package components

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// preferenceMinTextWidth is the narrowest the title and description of a row
// may get. It keeps this width at larger text sizes, where the control beside
// them grows and needs the room.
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
	Rows func() []InsetRow
}

// InsetRow is one row of an [InsetGroup].
type InsetRow struct {
	// ID is unique among the group's rows and keys the row, so a row added or
	// removed before it does not move its focus or state. A row without an
	// ID is keyed by its position.
	ID string
	// Build builds the row once, usually with [PreferenceRow].
	Build func()
}

func (r InsetRow) id() string { return r.ID }

// InsetGroup builds a 12 px rounded card that holds preference rows. It is a
// labeled group, so assistive technology reads its label with the controls it
// holds.
func InsetGroup(spec InsetGroupSpec) ui.Element {
	p := theme.Of()
	surface := p.Card
	if spec.Elevated {
		surface = p.Elevated
	}
	rows := func() []InsetRow { return keyedRows(get(spec.Rows)) }
	first := firstID(rows, InsetRow.id)
	return ui.Column().Key(spec.ID).
		Role(ui.RoleGroup).
		Label(spec.Label).
		Style(
			s.Background(surface), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard),
		).
		Children(func() {
			eachItem(rows, InsetRow.id, func(row func() InsetRow) {
				fixed := ui.Untrack(row)
				ui.Column().Key(fixed.ID).
					Style(
						s.BorderColor(p.Divider),
						s.When(func() bool { return first.Get() != fixed.ID }, s.BorderWidth(1, 0, 0, 0)),
					).
					Children(fixed.Build)
			})
		})
}

// keyedRows returns rows with the position of each row without an ID as its ID.
func keyedRows(rows []InsetRow) []InsetRow {
	keyed := make([]InsetRow, len(rows))
	for i, row := range rows {
		if row.ID == "" {
			row.ID = "row-" + strconv.Itoa(i)
		}
		keyed[i] = row
	}
	return keyed
}

// PreferenceRowSpec describes one preference: what it is, and the control that
// sets it at the row's end.
type PreferenceRowSpec struct {
	// ID is unique among siblings and keys the row.
	ID string
	// Title names the preference.
	Title string
	// Description is secondary text under the title.
	Description func() string
	// Leading builds an icon or a swatch before the text.
	Leading func()
	// Trailing builds the control at the end of the row, such as a switch or
	// a menu button. It keeps its size, and the text wraps beside it.
	Trailing func()
}

// PreferenceRow builds a row of leading content, a title with its description
// and a trailing control, vertically centered. The title and description wrap
// at larger text sizes instead of pushing the control out of the row.
func PreferenceRow(spec PreferenceRowSpec) ui.Element {
	p := theme.Of()
	return ui.Row().Key(spec.ID).
		Style(s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, theme.SpaceL)).
		Children(func() {
			rowEnd(spec.Leading)
			ui.Column().
				Style(
					s.Grow(1), s.Shrink(1), s.Gap(theme.SpaceXXS),
					s.MinWidth(preferenceMinTextWidth),
				).
				Children(func() {
					if spec.Title != "" {
						ui.Text(spec.Title).Style(s.FontSize(theme.Body), s.TextColor(p.Text))
					}
					optionalText(spec.Description, s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
				})
			rowEnd(spec.Trailing)
		})
}

// rowEnd builds the content before or after the text of a row, which keeps its
// size.
func rowEnd(content func()) {
	if content != nil {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(content)
	}
}

// optionalText builds a text that is there only while it has something to say.
func optionalText(text func() string, look ...s.Attr) {
	if text == nil {
		return
	}
	ui.Show(func() bool { return text() != "" }, func() { ui.Text(text).Style(look...) })
}
