package theme

import "github.com/egoist/mygo/ui"

// Scale is how many times larger than usual the window's text is. Install
// applies the desktop's text size (GNOME's text-scaling-factor, Windows's Text
// size) to the theme's FontSize, and Scale reads it back from there.
//
// Read it, and the sizes below, in a binding, which follows the text size:
// s.FontSize(theme.Body), not s.FontSize(theme.Body()).
func Scale() float32 {
	c := ui.Current()
	if size := c.Theme().FontSize; size > 0 {
		return size / fontBody
	}
	return 1
}

// Scaled is for what must hold a line of text: a row, a chip, a label column.
// Spacing and borders keep their size.
func Scaled(px float32) float32 {
	return px * Scale()
}

// Length returns [Scaled] of px as a function, so a style attribute follows the
// text size.
func Length(px float32) func() float32 {
	return func() float32 { return Scaled(px) }
}

// Micro is the size of a keycap hint or an avatar's initials.
func Micro() float32 { return Scaled(fontMicro) }

func Caption() float32 { return Scaled(fontCaption) }

// Label is the size of chrome text: a title bar title, a toast, a banner
// message and an action chip.
func Label() float32 { return Scaled(fontLabel) }

func Body() float32 { return Scaled(fontBody) }

func Subtitle() float32 { return Scaled(fontSubtitle) }

func Title() float32 { return Scaled(fontTitle) }

func BodyLarge() float32 { return Scaled(fontBodyLarge) }

// Subhead is the size of a group or card heading, a step above [BodyLarge] and
// below [Subtitle] (17 px against Subtitle's 20 px). The design's own
// "heading" step is 20 px and is [Subtitle] here, so the two names are not the
// same.
func Subhead() float32 { return Scaled(fontSubhead) }
