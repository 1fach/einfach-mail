package theme

import s "github.com/egoist/mygo/style"

// CategoryPresetCount is the number of preset colors Microsoft Graph names for
// a category, preset0 through preset24.
const CategoryPresetCount = 25

// CategoryColors are the colors of one category chip: Fill is a translucent
// wash that sits on the pane, Text is the label on it, Border outlines the chip
// and Dot is the solid swatch beside the name.
type CategoryColors struct {
	Fill, Text, Border, Dot s.Color
}

// categoryHue is the Oklch hue and chroma of a preset family, and tone picks
// how deep its shade is, from 0 (the base color) to 2 (the darkest).
type categoryHue struct {
	hue, chroma float32
	tone        int
}

// categoryPresets follows the order Outlook lists its colors: twelve base
// colors, three grays, then the dark shade of the first ten.
var categoryPresets = [CategoryPresetCount]categoryHue{
	{27, 0.19, 0},  // 0 red
	{55, 0.16, 0},  // 1 orange
	{65, 0.08, 0},  // 2 brown
	{95, 0.14, 0},  // 3 yellow
	{145, 0.16, 0}, // 4 green
	{185, 0.11, 0}, // 5 teal
	{120, 0.09, 0}, // 6 olive
	{255, 0.17, 0}, // 7 blue
	{305, 0.17, 0}, // 8 purple
	{355, 0.18, 0}, // 9 cranberry
	{240, 0.04, 0}, // 10 steel
	{240, 0.04, 1}, // 11 dark steel
	{0, 0, 0},      // 12 gray
	{0, 0, 1},      // 13 dark gray
	{0, 0, 2},      // 14 black
	{27, 0.17, 1},  // 15 dark red
	{55, 0.14, 1},  // 16 dark orange
	{65, 0.07, 1},  // 17 dark brown
	{95, 0.12, 1},  // 18 dark yellow
	{145, 0.14, 1}, // 19 dark green
	{185, 0.10, 1}, // 20 dark teal
	{120, 0.08, 1}, // 21 dark olive
	{255, 0.15, 1}, // 22 dark blue
	{305, 0.15, 1}, // 23 dark purple
	{355, 0.16, 1}, // 24 dark cranberry
}

var (
	lightCategoryDotL  = [3]float32{0.58, 0.46, 0.32}
	lightCategoryTextL = [3]float32{0.36, 0.32, 0.26}
	darkCategoryDotL   = [3]float32{0.80, 0.73, 0.68}
	darkCategoryTextL  = [3]float32{0.88, 0.86, 0.84}
)

// CategoryColors returns the chip colors for a Graph preset index. An index
// outside 0 through CategoryPresetCount-1, which includes -1 for a category
// with no color, gets neutral colors drawn from the palette.
func (p Palette) CategoryColors(preset int) CategoryColors {
	if preset < 0 || preset >= CategoryPresetCount {
		return CategoryColors{
			Fill:   p.Muted,
			Text:   p.Text,
			Border: p.ControlBorder,
			Dot:    p.TextMuted,
		}
	}
	if p.adaptive {
		return adaptive(Light().CategoryColors(preset), Dark().CategoryColors(preset))
	}
	family := categoryPresets[preset]
	dotL, textL, fillAlpha := lightCategoryDotL[family.tone], lightCategoryTextL[family.tone], float32(0.16)
	if p.dark {
		dotL, textL, fillAlpha = darkCategoryDotL[family.tone], darkCategoryTextL[family.tone], 0.24
	}
	dot := s.Oklch(dotL, family.chroma, family.hue).SRGB()
	return CategoryColors{
		Fill:   dot.Alpha(fillAlpha),
		Text:   s.Oklch(textL, family.chroma*0.6, family.hue).SRGB(),
		Border: dot.Alpha(0.55),
		Dot:    dot,
	}
}
