package components

import (
	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// CommandButton is the style of a button that answers or acts in a panel: a
// 32 px control with 12 px padding and a 13 px label. Pass it to the Style of a
// [ui.Button], or of a [ui.PrimaryButton] with primary set. A plain button gets
// the firm hairline outline, which is lighter than the default control
// outline. Read it in a view builder, which follows the theme.
func CommandButton(primary bool) []s.Attr {
	p := theme.Of()
	attrs := []s.Attr{
		s.Height(theme.Length(theme.ControlHeight)),
		s.Padding(0, theme.SpaceM),
		s.FontSize(theme.Label),
		theme.QuickColors,
	}
	if primary {
		return append(attrs, s.FontWeight(s.Semibold))
	}
	return append(attrs, s.FontWeight(s.Medium), s.BorderColor(p.HairlineStrong))
}
