package theme

import s "github.com/egoist/mygo/style"

// CalendarColorCount is the number of calendar color tokens. Index 0 through
// CalendarColorCount-1 names a hue; any other index is the neutral token.
const CalendarColorCount = 9

// CalendarColors are the colors one calendar gives its events. An unselected
// event bar uses Fill as its background, Border as its outline, Accent as its
// leading stripe, and Text for its label. A selected bar uses SelectedFill and
// SelectedText. Dot is the solid swatch beside a calendar or event name.
type CalendarColors struct {
	Fill, SelectedFill, Border, Accent, Text, SelectedText, Dot s.Color
}

// calendarHue is the Oklch hue and chroma of a token. The token order is the
// order of the domain's color presets: blue, green, orange, gray, yellow,
// teal, pink, brown, red.
type calendarHue struct{ hue, chroma float32 }

var calendarHues = [CalendarColorCount]calendarHue{
	{255, 0.17}, // 0 blue
	{145, 0.16}, // 1 green
	{55, 0.16},  // 2 orange
	{240, 0.02}, // 3 gray
	{95, 0.14},  // 4 yellow
	{185, 0.11}, // 5 teal
	{355, 0.17}, // 6 pink
	{65, 0.08},  // 7 brown
	{27, 0.19},  // 8 red
}

// CalendarColors returns the event colors for a calendar color token. A token
// outside 0 through CalendarColorCount-1, which includes -1 for an automatic
// color, gets the palette's own accent. The neutral dot and stripe use
// CalendarPrimary, which stays 3:1 over the selected row tint in dark mode.
func (p Palette) CalendarColors(token int) CalendarColors {
	if token < 0 || token >= CalendarColorCount {
		return CalendarColors{
			Fill:         p.ListActive,
			SelectedFill: p.Primary,
			Border:       p.ControlBorder,
			Accent:       p.CalendarPrimary,
			Text:         p.Text,
			SelectedText: p.OnPrimary,
			Dot:          p.CalendarPrimary,
		}
	}
	if p.adaptive {
		return adaptive(Light().CalendarColors(token), Dark().CalendarColors(token))
	}
	family := calendarHues[token]
	if p.dark {
		return calendarColorsFrom(family, 0.74, 0.26, 0.82, 0.90, 0.80, 0.22)
	}
	return calendarColorsFrom(family, 0.54, 0.16, 0.48, 0.32, 0.46, 0.99)
}

// calendarColorsFrom builds a token from the lightness of its dot, the alpha of
// its fill wash, the lightness of its accent stripe, the lightness of its text,
// and the lightness of its selected fill and of the text on that fill.
func calendarColorsFrom(family calendarHue, dotL, fillAlpha, accentL, textL, selectedL, onSelectedL float32) CalendarColors {
	dot := s.Oklch(dotL, family.chroma, family.hue).SRGB()
	return CalendarColors{
		Fill:         dot.Alpha(fillAlpha),
		SelectedFill: s.Oklch(selectedL, family.chroma, family.hue).SRGB(),
		Border:       dot.Alpha(0.55),
		Accent:       s.Oklch(accentL, family.chroma, family.hue).SRGB(),
		Text:         s.Oklch(textL, family.chroma*0.5, family.hue).SRGB(),
		SelectedText: s.Oklch(onSelectedL, family.chroma*0.1, family.hue).SRGB(),
		Dot:          dot,
	}
}
