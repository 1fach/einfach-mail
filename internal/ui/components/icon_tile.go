package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// iconTileGlyph is the glyph inside an icon tile.
const iconTileGlyph float32 = 18

// IconTile is the 32 px rounded tile that leads a settings row: an 18 px glyph
// in ink over a soft fill. It is decoration, so assistive technology skips it.
func IconTile(icon *ui.SVG, fill, ink s.Color) ui.Element {
	size := theme.Length(theme.AvatarMedium)
	return ui.Row().
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusControl),
			s.Align(s.Center), s.Justify(s.Center), s.Background(fill),
		).
		Children(func() {
			ui.Icon(icon).Style(s.FontSize(theme.Length(iconTileGlyph)), s.TextColor(ink))
		})
}
