package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const categoryDotSize float32 = 8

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
func CategoryChip(spec CategoryChipSpec) ui.Element {
	return ui.Row().
		Style(
			s.Align(s.Center), s.NoShrink(true),
			s.Gap(theme.SpaceXS), s.Padding(theme.SpaceXXS, theme.SpaceS),
			s.Radius(theme.RadiusPill), s.Background(spec.Colors.Fill),
			s.BorderWidth(1), s.BorderColor(spec.Colors.Border),
		).
		Children(func() {
			ui.Box().Style(
				s.Width(categoryDotSize), s.Height(categoryDotSize), s.NoShrink(true),
				s.Radius(theme.RadiusPill), s.Background(spec.Colors.Dot),
			)
			ui.Text(spec.Label).Style(s.FontSize(theme.Caption), s.TextColor(spec.Colors.Text), s.SingleLine(true))
		})
}
