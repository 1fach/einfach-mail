package components

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// preferenceMinTextWidth stays the same at larger text sizes, where the control
// beside the text grows and needs the room.
const preferenceMinTextWidth float32 = 160

type InsetGroupSpec struct {
	ID    string
	Label string
	// Elevated is for a group that sits on a card or a dialog.
	Elevated bool
	// Glass draws the group as a glass pill, the surface of the settings
	// groups, in place of a card.
	Glass bool
	Rows  func() []InsetRow
}

type InsetRow struct {
	// ID keys the row, so rows added or removed before it do not move its focus
	// or state. Without an ID the row is keyed by position.
	ID    string
	Build func()
}

func (r InsetRow) id() string { return r.ID }

func InsetGroup(spec InsetGroupSpec) ui.Element {
	p := theme.Of()
	surface, edge := p.Card, p.Divider
	switch {
	case spec.Glass:
		surface, edge = p.Glass.Pill, p.Glass.PillRim
	case spec.Elevated:
		surface = p.Elevated
	}
	rows := func() []InsetRow { return keyedRows(get(spec.Rows)) }
	first := firstID(rows, InsetRow.id)
	return ui.Column().Key(spec.ID).
		Role(ui.RoleGroup).
		Label(spec.Label).
		Style(
			s.Background(surface), s.BorderWidth(1), s.BorderColor(edge), s.Radius(theme.RadiusCard),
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

type PreferenceRowSpec struct {
	ID          string
	Title       string
	Description func() string
	Leading     func()
	Trailing    func()
}

// PreferenceRow wraps its text at larger text sizes instead of pushing the
// control out of the row.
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

func rowEnd(content func()) {
	if content != nil {
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(content)
	}
}

func optionalText(text func() string, look ...s.Attr) {
	if text == nil {
		return
	}
	ui.Show(func() bool { return text() != "" }, func() { ui.Text(text).Style(look...) })
}
