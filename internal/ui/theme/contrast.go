package theme

import (
	"math"

	s "github.com/egoist/mygo/style"
)

// ContrastRatio returns the WCAG contrast ratio, from 1 to 21, between a
// foreground and an opaque background. A translucent foreground is
// composited over the background first. Text needs at least 4.5, and
// non-text elements such as control outlines and icons at least 3.
func ContrastRatio(fg, bg s.Color) float64 {
	fg = fg.Over(bg)
	hi, lo := luminance(fg), luminance(bg)
	if lo > hi {
		hi, lo = lo, hi
	}
	return (hi + 0.05) / (lo + 0.05)
}

func luminance(c s.Color) float64 {
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

func linear(channel uint8) float64 {
	v := float64(channel) / 255
	if v <= 0.03928 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}
