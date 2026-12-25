package components

import (
	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// QuietFieldBleed is how far the wash of a [QuietField] reaches past its text.
// The text itself stays aligned with plain text in the same column.
const QuietFieldBleed float32 = 6

// QuietField is the look of a value in a form row: plain text with no box, a
// soft wash under the pointer and the theme's focus ring with the keyboard. A
// date, a time, a number or a choice from a list takes it. Read it in a view
// builder, which follows the theme.
func QuietField() []s.Attr {
	p := theme.Of()
	return []s.Attr{
		s.MinHeight(theme.Length(theme.ControlHeightSmall)), s.Align(s.Center), s.Gap(theme.SpaceS),
		s.Padding(0, QuietFieldBleed), s.Margin(0, -QuietFieldBleed), s.Radius(theme.RadiusS),
		s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(theme.Label),
		s.Hover(s.Background(p.ListHover)),
		theme.QuickColors,
	}
}
