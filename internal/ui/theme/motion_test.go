package theme

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMotionTimingsAreTheSharedSet(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  ui.Animation
		time time.Duration
		ease string
	}{
		{"quick", MotionQuick, 120 * time.Millisecond, "out"},
		{"move", MotionMove, 180 * time.Millisecond, "inout"},
		{"open", MotionOpen, 200 * time.Millisecond, "out"},
		{"close", MotionClose, 150 * time.Millisecond, "inout"},
	} {
		if tc.got.Duration != tc.time {
			t.Errorf("%s lasts %v, want %v", tc.name, tc.got.Duration, tc.time)
		}
		// Easings are functions: tell them by their middle.
		mid := tc.got.Ease(0.5)
		if tc.ease == "inout" && mid != 0.5 || tc.ease == "out" && mid <= 0.5 {
			t.Errorf("%s eases %v at its middle, want the %s curve", tc.name, mid, tc.ease)
		}
		if tc.got.Ease(1) != 1 || tc.got.Ease(0) != 0 {
			t.Errorf("%s does not run from 0 to 1, so it would overshoot or jump", tc.name)
		}
	}
	if MotionClose.Duration >= MotionOpen.Duration {
		t.Error("closing must be shorter than opening")
	}
}

func TestOpenCloseTakesTheOpenTimeInAndTheCloseTimeOut(t *testing.T) {
	tr := OpenClose(ui.Transition{Pose: true})
	if tr.Animation.Duration != MotionOpen.Duration || tr.ExitDuration != MotionClose.Duration {
		t.Errorf("in %v and out %v, want %v and %v", tr.Animation.Duration, tr.ExitDuration, MotionOpen.Duration, MotionClose.Duration)
	}
	if !tr.Pose {
		t.Error("OpenClose dropped what the caller set to animate")
	}
}

// A new appearance takes its colors in one frame, even where an element fades
// its colors, so choosing it never shows as motion.
func TestInstallTakesANewAppearanceAtOnceWhereColorsFade(t *testing.T) {
	v := newInstallView()
	var tile ui.Element
	build := func() {
		v.build()
		tile = ui.Box().Style(
			s.Width(40), s.Height(40), s.Background(Of().Card),
			ui.Animate(&ui.Transition{Animation: MotionQuick, Colors: true}),
		)
	}
	tt := ui.NewTesterWith(build, 200, 100, ui.TesterOptions{})
	r := tile.Bounds()
	x, y := int(r.X)+20, int(r.Y)+20
	v.appearance.Set(AppearanceDark)
	tt.Frame()
	if got, want := tt.Image().RGBAAt(x, y), Dark().Card; got.R != want.R || got.G != want.G || got.B != want.B {
		t.Errorf("one frame after choosing dark the tile is %+v, want %+v", got, want)
	}
	if tt.FrameRequested() {
		t.Error("the new appearance left colors fading")
	}
	v.appearance.Set(AppearanceLight)
	tt.Frame()
	if got, want := tt.Image().RGBAAt(x, y), Light().Card; got.R != want.R || got.G != want.G || got.B != want.B {
		t.Errorf("one frame after choosing light the tile is %+v, want %+v", got, want)
	}
}
