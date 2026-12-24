package theme

import s "github.com/egoist/mygo/style"

// CalendarColorCount is the number of calendar color tokens. Index 0 through
// CalendarColorCount-1 names a hue, and any other index is the neutral token.
const CalendarColorCount = 9

// CalendarColors are the colors of one calendar's events. Accent is the leading
// stripe of a bar and the outline of a selected one, and Dot the solid swatch
// beside a name. Text is the palette's own text on every fill, so the title and
// the time read the same on each calendar.
type CalendarColors struct {
	Fill, Border, Accent, Text, Dot s.Color
}

// eventRim is the white edge of an event: Glass.Rim is 0.80 white in the light
// theme and 0.10 in the dark one, and the design draws 0.40 and 0.10.
func (p Palette) eventRim() s.Color {
	if p.dark {
		return p.Glass.Rim
	}
	return p.Glass.Rim.Alpha(0.5)
}

// The tokens are in the order of the domain's color presets.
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

// CalendarColors gives a token outside the range, such as -1 for an automatic
// color, the palette's own accent. The neutral dot and stripe use
// CalendarPrimary, which stays 3:1 over the selected row tint in dark mode.
func (p Palette) CalendarColors(token int) CalendarColors {
	if p.adaptive {
		return adaptive(Light().CalendarColors(token), Dark().CalendarColors(token))
	}
	if token < 0 || token >= CalendarColorCount {
		return CalendarColors{
			Fill:   p.ListActive,
			Border: p.eventRim(),
			Accent: p.CalendarPrimary,
			Text:   p.Text,
			Dot:    p.CalendarPrimary,
		}
	}
	family := calendarHues[token]
	if p.dark {
		return p.calendarColorsFrom(family, 0.74, 0.20, 0.82)
	}
	return p.calendarColorsFrom(family, 0.54, 0.14, 0.48)
}

func (p Palette) calendarColorsFrom(family calendarHue, dotL, fillAlpha, accentL float32) CalendarColors {
	dot := s.Oklch(dotL, family.chroma, family.hue).SRGB()
	return CalendarColors{
		Fill:   dot.Alpha(fillAlpha),
		Border: p.eventRim(),
		Accent: s.Oklch(accentL, family.chroma, family.hue).SRGB(),
		Text:   p.Text,
		Dot:    dot,
	}
}
