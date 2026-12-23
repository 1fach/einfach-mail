package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// CategoryChipSpec describes one category label.
type CategoryChipSpec struct {
	// Label is the category name.
	Label string
	// Colors are the chip colors, from theme.Palette.CategoryColors.
	Colors theme.CategoryColors
}

// CategoryChip builds a small pill with a color dot and the category name. The
// name is the chip's accessible text, and the dot is a decoration, so color is
// never the only carrier of the category.
func CategoryChip(s CategoryChipSpec) ui.Element {
	// TODO(mygo 1.0): .Background(s.Colors.Fill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(s.Colors.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Row().
		Style(style.Align(style.Center), style.Gap(theme.SpaceXS), style.Padding(theme.SpaceXXS, theme.SpaceS), style.Radius(theme.RadiusPill), style.Background(s.Colors.Fill), style.BorderWidth(1), style.BorderColor(s.Colors.Border), style.NoShrink(true)).
		Children(func() {
			// TODO(mygo 1.0): .Background(s.Colors.Dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(8), style.Height(8), style.Radius(theme.RadiusPill), style.Background(s.Colors.Dot), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(s.Colors.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.Label).
				Style(style.FontSize(theme.Caption()), style.TextColor(s.Colors.Text), style.SingleLine(true))
		})
}
