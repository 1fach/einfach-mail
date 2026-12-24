package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	categoryDotSize    float32 = 6
	categoryChipGap    float32 = 6
	categoryChipHeight float32 = 20
)

type CategoryChipSpec struct {
	Label  string
	Colors theme.CategoryColors
	// Height is the chip's height at the usual text size. Zero is the 20 px of
	// a list row, and a reader chip is 22.
	Height float32
}

// CategoryChip shows the name as text beside a decorative dot, so color is
// never the only carrier of the category. It has no border: the wash is its
// shape.
func CategoryChip(spec CategoryChipSpec) ui.Element {
	p := theme.Of()
	height := spec.Height
	if height == 0 {
		height = categoryChipHeight
	}
	return ui.Row().
		Style(
			s.Align(s.Center), s.NoShrink(true),
			s.Height(theme.Length(height)), s.Gap(categoryChipGap), s.Padding(0, theme.SpaceS),
			s.Radius(theme.RadiusPill), s.Background(spec.Colors.Fill),
		).
		Children(func() {
			ui.Box().Style(
				s.Width(categoryDotSize), s.Height(categoryDotSize), s.NoShrink(true),
				s.Radius(theme.RadiusPill), s.Background(spec.Colors.Dot),
			)
			ui.Text(spec.Label).Style(
				s.FontSize(theme.Caption), s.FontWeight(s.Medium), s.TextColor(p.Text), s.SingleLine(true),
			)
		})
}
