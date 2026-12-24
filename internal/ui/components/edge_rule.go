package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"
)

// edgeRule is a 1 px line over one edge of its parent, placed by edge. Unlike a
// border it takes no room, so the parent's content keeps its whole pixels.
func edgeRule(color s.Color, edge ...s.Attr) ui.Element {
	return ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Background(color), s.Of(edge...))
}

// bottomRule runs along the bottom edge and rightRule along the right edge.
func bottomRule(color s.Color) ui.Element {
	return edgeRule(color, s.Left(0), s.Right(0), s.Bottom(0), s.Height(1))
}

func rightRule(color s.Color) ui.Element {
	return edgeRule(color, s.Top(0), s.Bottom(0), s.Right(0), s.Width(1))
}
