package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The shared motion. A feature view names one of these and sets no duration of
// its own. None of them bounces or overshoots.
var (
	// MotionQuick recolors a control for hover, press and selection.
	MotionQuick = ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}
	// MotionMove carries a selection from one choice to another.
	MotionMove = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseInOut}
	// MotionOpen shows something that appears: a fast start and a soft landing.
	MotionOpen = ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut}
	// MotionClose takes something away. It is shorter than [MotionOpen], since
	// the user is done with what goes.
	MotionClose = ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseInOut}
)

// QuickColors recolors a control with [MotionQuick] as it is hovered, pressed or
// chosen. Put it in the style of a control, last. A list that scrolls or reuses
// its rows for other items leaves it out, so that no row fades then.
var QuickColors = ui.Animate(&ui.Transition{Animation: MotionQuick, Colors: true})

// OpenClose takes tr in with [MotionOpen] and out with [MotionClose], for what
// enters and exits with s.Enter and s.Exit. Set the properties that animate on
// tr: it moves nothing until it names some.
func OpenClose(tr ui.Transition) *ui.Transition {
	tr.Animation = MotionOpen
	tr.ExitDuration = MotionClose.Duration
	tr.ExitEase = MotionClose.Ease
	return &tr
}

// Wipe animates tr, a transition of ClipInset, unless the desktop asks for less
// motion. MyGo holds a pose, a position and a size still then, but takes a wipe
// of what shows for a fade. Read it in a binding, which follows the setting.
func Wipe(tr *ui.Transition) s.Attr {
	if ui.Current().Preferences().ReduceMotion {
		return s.Of()
	}
	return ui.Animate(tr)
}
