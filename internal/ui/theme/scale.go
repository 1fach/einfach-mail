package theme

import "github.com/egoist/mygo/ui"

// Scale is how many times larger than usual the window's text is. Install
// applies the desktop's text size (GNOME's text-scaling-factor, Windows's Text
// size) to the theme's FontSize once, and Scale reads it back from there, so
// the type scale and every length that holds text move together.
func Scale(c *ui.Context) float32 {
	if size := c.Theme().FontSize; size > 0 {
		return size / fontBody
	}
	return 1
}

// Scaled returns px, a length at the usual text size, for the window's text
// size. Use it for what must hold a line of text: a row, a chip, a label
// column. Spacing and borders keep their size.
func Scaled(c *ui.Context, px float32) float32 {
	return px * Scale(c)
}

// Caption is the size of secondary text: times, hints, previews.
func Caption(c *ui.Context) float32 { return Scaled(c, fontCaption) }

// Body is the size of the interface's own text.
func Body(c *ui.Context) float32 { return Scaled(c, fontBody) }

// Subtitle is the size of a pane or dialog heading, and of icons that stand
// for one.
func Subtitle(c *ui.Context) float32 { return Scaled(c, fontSubtitle) }

// Title is the size of a page heading.
func Title(c *ui.Context) float32 { return Scaled(c, fontTitle) }

// BodyLarge is the size of text a little above the body, such as a message
// subject.
func BodyLarge(c *ui.Context) float32 { return Scaled(c, fontBodyLarge) }

// Subhead is the size of a group or card heading, a step above [BodyLarge] and
// below [Subtitle] (17 px against Subtitle's 20 px). The design's own
// "heading" step is 20 px and is [Subtitle] here, so the two names are not the
// same.
func Subhead(c *ui.Context) float32 { return Scaled(c, fontSubhead) }
