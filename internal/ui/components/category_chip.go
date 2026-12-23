package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const categoryDotSize float32 = 8

type CategoryChipSpec struct {
	Label  string
	Colors theme.CategoryColors
}

// CategoryChip shows the name as text beside a decorative dot, so color is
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
