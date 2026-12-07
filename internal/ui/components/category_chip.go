package components

import (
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
func CategoryChip(c *ui.Context, s CategoryChipSpec) ui.Element {
	return ui.Row(c).
		AlignItems(ui.Center).
		Gap(theme.SpaceXS).
		Padding(theme.SpaceXXS, theme.SpaceS).
		Radius(theme.RadiusPill).
		Background(s.Colors.Fill).
		BorderWidth(1).
		BorderColor(s.Colors.Border).
		Shrink(0).
		Children(func() {
			ui.Box(c).Size(8, 8).Radius(theme.RadiusPill).Background(s.Colors.Dot).Shrink(0)
			ui.Text(c, s.Label).
				FontSize(theme.Caption(c)).
				TextColor(s.Colors.Text).
				SingleLine()
		})
}
