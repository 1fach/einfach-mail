package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func switchTester(t *testing.T, on *ui.Signal[bool], disabled bool, options ...ui.TesterOptions) *ui.Tester {
	t.Helper()
	return newTester(t, func() {
		Switch(on).Key("sw").Label("Reduce motion").Disabled(func() bool { return disabled })
	}, 300, 120, options...)
}

func TestSwitchIsTheDesigns40By24TrackThatTurnsWithAClickAndTheSpaceBar(t *testing.T) {
	on := ui.NewSignal(false)
	tt := switchTester(t, on, false)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Reduce motion")
	if !ok || sw.Checked {
		t.Fatalf("want an off switch, got %+v (ok=%t)", sw, ok)
	}
	if sw.Bounds.W != 40 || sw.Bounds.H != 24 {
		t.Errorf("the track is %vx%v, want 40x24", sw.Bounds.W, sw.Bounds.H)
	}
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	if !on.Peek() {
		t.Error("a click did not turn the switch on")
	}
	tt.Key(0, ui.KeySpace)
	if on.Peek() {
		t.Error("Space did not turn the switch off again")
	}
}

func TestSwitchTrackIsAccentWhenOnAndTheOffKnobHas3To1AgainstItsTrack(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, isOn := range []bool{false, true} {
			tt := switchTester(t, ui.NewSignal(isOn), false, ui.TesterOptions{Dark: dark})
			p := theme.Of()
			sw, _ := tt.AccessByRole(ui.RoleSwitch, "Reduce motion")
			y := sw.Bounds.Y + sw.Bounds.H/2
			if isOn {
				// The knob is at the end, so the start shows the track.
				if got := colorAt(tt, sw.Bounds.X+5, y); got.R != p.Primary.R || got.G != p.Primary.G || got.B != p.Primary.B {
					t.Errorf("dark=%v: an on track is %v, want the accent %v", dark, got, p.Primary)
				}
				continue
			}
			knob, track := colorAt(tt, sw.Bounds.X+sw.Bounds.H/2, y), colorAt(tt, sw.Bounds.X+sw.Bounds.W-5, y)
			if ratio := theme.ContrastRatio(knob, track); ratio < 3 {
				t.Errorf("dark=%v: the off knob is %.2f:1 on its track, want at least 3:1", dark, ratio)
			}
		}
	}
}

func TestADisabledSwitchIsDimmedAndIgnoresAClick(t *testing.T) {
	live, dim := switchTester(t, ui.NewSignal(false), false), ui.NewSignal(false)
	disabled := switchTester(t, dim, true)
	swLive, _ := live.AccessByRole(ui.RoleSwitch, "Reduce motion")
	swDim, _ := disabled.AccessByRole(ui.RoleSwitch, "Reduce motion")
	if !swDim.Disabled {
		t.Fatal("the switch is not disabled")
	}
	knobLive := colorAt(live, swLive.Bounds.X+swLive.Bounds.H/2, swLive.Bounds.Y+swLive.Bounds.H/2)
	knobDim := colorAt(disabled, swDim.Bounds.X+swDim.Bounds.H/2, swDim.Bounds.Y+swDim.Bounds.H/2)
	if knobLive == knobDim {
		t.Errorf("a disabled switch looks like a live one: knob %v", knobDim)
	}
	disabled.ClickAt(ui.Point{X: swDim.Bounds.X + swDim.Bounds.W/2, Y: swDim.Bounds.Y + swDim.Bounds.H/2})
	if dim.Peek() {
		t.Error("a click turned a disabled switch on")
	}
}
