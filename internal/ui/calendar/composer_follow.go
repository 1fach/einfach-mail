package calendar

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// endFollow brings the end of the composer's form into view for one outcome
// of a write, such as a refusal, and lets go as soon as it got there or the
// person takes over. Keeping the end in view for longer would pull the form
// away from someone who scrolled up to fix what the strip says.
type endFollow struct {
	scroll *ui.ScrollState
	on     bool
}

// step runs as the outcome, the strip's size, the scroll position or its end
// changes. A new outcome starts following the end, which moves while the strip
// lays out, and the follow goes on until the form shows its end below a strip
// that has been laid out.
func (f *endFollow) step(newOutcome, stripLaidOut bool) {
	// Both are read on every step, so the effect running it keeps watching them.
	y, end := f.scroll.Y(), f.scroll.MaxY()
	const slack = 1
	switch {
	case newOutcome:
		f.on = true
	case f.on && stripLaidOut && y >= end-slack:
		f.on = false
	}
	if f.on {
		f.scroll.ScrollTo(0, math.MaxFloat32)
	}
}

// yieldTo hands the scroll to the person as they scroll, click or type in el.
// Each of these reports false, so the event goes on to what it was for.
func (f *endFollow) yieldTo(el ui.Element) ui.Element {
	stop := func() { f.on = false }
	return el.
		OnScroll(func(ui.ScrollEvent) bool { stop(); return false }).
		OnKey(func(ui.KeyEvent) bool { stop(); return false }).
		OnPressInside(stop)
}
