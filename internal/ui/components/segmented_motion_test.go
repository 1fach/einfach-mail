package components

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// thumbSpan returns where the raised thumb shows along the middle of the track,
// from its first pixel to the one after its last. The text between is not the
// thumb's color, so only its two ends count.
func thumbSpan(t *testing.T, tt *ui.Tester, a appearance) (left, right float32) {
	t.Helper()
	track := mustRole(t, tt, ui.RoleRadioGroup, "Format").Bounds
	img, want := tt.Image(), a.palette().SegmentThumb
	left, right = -1, -1
	for x := int(track.X); x < int(track.X+track.W); x++ {
		if got := pixelIn(img, float32(x), track.Y+track.H/2); sameColor(got, want) {
			if left < 0 {
				left = float32(x)
			}
			right = float32(x + 1)
		}
	}
	return left, right
}

// sameColor is stricter than near, for the thumb's white against the track's
// light gray.
func sameColor(got color.RGBA, want s.Color) bool {
	diff := func(a, b uint8) bool { return a-b <= 1 || b-a <= 1 }
	return diff(got.R, want.R) && diff(got.G, want.G) && diff(got.B, want.B)
}

func openSwitch(t *testing.T, a appearance, reduce bool) (*ui.Tester, ui.Rect, ui.Rect) {
	t.Helper()
	app := &segmentedApp{}
	tt := newTester(t, app.view, 500, 200, a.options())
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt, radio(t, tt, "Plain text").Bounds, radio(t, tt, "Rich text").Bounds
}

func TestPillSegmentedThumbSlidesToTheNewChoiceAndTakesItsWidth(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		tt, first, second := openSwitch(t, a, false)
		if first.W == second.W {
			t.Fatalf("both segments are %v wide, so the test cannot tell the width changes", first.W)
		}
		if err := tt.Click("Rich text"); err != nil {
			t.Fatal(err)
		}
		if !radio(t, tt, "Rich text").Checked || radio(t, tt, "Plain text").Checked {
			t.Error("the choice did not apply at once")
		}
		tt.Advance(theme.MotionMove.Duration / 2)
		left, right := thumbSpan(t, tt, a)
		if left <= first.X+1 || left >= second.X-1 {
			t.Errorf("halfway, the thumb starts at %v, want between %v and %v", left, first.X, second.X)
		}
		if right <= first.X+first.W+1 || right >= second.X+second.W-1 {
			t.Errorf("halfway, the thumb ends at %v, want between %v and %v", right, first.X+first.W, second.X+second.W)
		}
		tt.Advance(2 * theme.MotionMove.Duration)
		left, right = thumbSpan(t, tt, a)
		if !approx(left, second.X, 2) || !approx(right, second.X+second.W, 2) {
			t.Errorf("at rest, the thumb spans %v to %v, want %v to %v", left, right, second.X, second.X+second.W)
		}
	})
}

func TestPillSegmentedThumbReversedHalfwayGoesOnFromWhereItIs(t *testing.T) {
	a := appearance{scale: 1}
	tt, first, second := openSwitch(t, a, false)
	if err := tt.Click("Rich text"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionMove.Duration / 2)
	mid, _ := thumbSpan(t, tt, a)
	if err := tt.Click("Plain text"); err != nil {
		t.Fatal(err)
	}
	if left, _ := thumbSpan(t, tt, a); left < mid-20 || left > mid+20 {
		t.Errorf("reversed at %v, the thumb starts at %v right after, want it near", mid, left)
	}
	tt.Advance(2 * theme.MotionMove.Duration)
	if left, right := thumbSpan(t, tt, a); !approx(left, first.X, 2) || !approx(right, first.X+first.W, 2) {
		t.Errorf("at rest, the thumb spans %v to %v, want %v to %v", left, right, first.X, first.X+first.W)
	}
	_ = second
}

func TestPillSegmentedThumbStopsAskingForFramesWhenItArrives(t *testing.T) {
	tt, _, _ := openSwitch(t, appearance{scale: 1}, false)
	if err := tt.Click("Rich text"); err != nil {
		t.Fatal(err)
	}
	if !tt.FrameRequested() {
		t.Fatal("the thumb moves and asks for no frame")
	}
	settle(t, tt)
	before := tt.Stats().Frames
	tt.Advance(1000 * theme.MotionMove.Duration / 180)
	if after := tt.Stats().Frames; after != before {
		t.Errorf("%d frames after the thumb arrived", after-before)
	}
}

func TestPillSegmentedThumbJumpsWhereTheDesktopAsksForLessMotion(t *testing.T) {
	a := appearance{scale: 1}
	tt, _, second := openSwitch(t, a, true)
	if err := tt.Click("Rich text"); err != nil {
		t.Fatal(err)
	}
	left, right := thumbSpan(t, tt, a)
	if !approx(left, second.X, 2) || !approx(right, second.X+second.W, 2) {
		t.Errorf("after one frame, the thumb spans %v to %v, want %v to %v", left, right, second.X, second.X+second.W)
	}
	// The label colors still fade, as MyGo keeps fades in place, and then no frame is asked for.
	settle(t, tt)
}

func TestPillSegmentedKeepsTheFocusOnItsSegmentWhileTheThumbMoves(t *testing.T) {
	tt, _, _ := openSwitch(t, appearance{scale: 1}, false)
	if err := tt.Click("Plain text"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.Focused("Rich text") || !radio(t, tt, "Rich text").Checked {
		t.Error("the arrow key did not move the focus and the choice to Rich text at once")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("After") {
		t.Error("Tab from the switch does not reach the next control while the thumb moves")
	}
}

func TestPillSegmentedThumbStartsUnderTheChosenSegment(t *testing.T) {
	a := appearance{scale: 1}
	tt, first, _ := openSwitch(t, a, false)
	if left, right := thumbSpan(t, tt, a); !approx(left, first.X, 2) || !approx(right, first.X+first.W, 2) {
		t.Errorf("at first paint, the thumb spans %v to %v, want %v to %v", left, right, first.X, first.X+first.W)
	}
	if tt.FrameRequested() {
		t.Error("the first paint left the thumb moving")
	}
}

func TestPillSegmentedSwitchesDoNotShareAThumb(t *testing.T) {
	a := appearance{scale: 1}
	two := func() {
		for _, id := range []string{"one", "two"} {
			PillSegmented(PillSegmentedSpec{ID: id, Label: id, Segments: Fixed([]PillSegment{{Label: id + " a"}, {Label: id + " b"}})})
		}
	}
	tt := newTester(t, two, 500, 200, a.options())
	secondGroup := mustRole(t, tt, ui.RoleRadioGroup, "two").Bounds
	if err := tt.Click("one b"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionMove.Duration / 2)
	img, want := tt.Image(), a.palette().SegmentThumb
	for x := int(secondGroup.X); x < int(secondGroup.X+secondGroup.W); x++ {
		if sameColor(pixelIn(img, float32(x), secondGroup.Y+secondGroup.H/2), want) && x > int(secondGroup.X)+int(radio(t, tt, "two a").Bounds.W)+2 {
			t.Fatalf("the thumb of the other switch reached %d while the first one moved", x)
		}
	}
}

// The shell snaps the sidebar when the window's width class changes. It must
// not take a switch beside the sidebar with it when the window only sizes again.
func TestPillSegmentedSlidesInAPaneBesideASidebar(t *testing.T) {
	a := appearance{scale: 1}
	app := &segmentedApp{}
	tt := newTester(t, func() {
		Shell(ShellSpec{Navigation: func() {}, Content: func(func() NavigationMode) { app.view() }})
	}, 1400, 400, a.options())
	first, second := radio(t, tt, "Plain text").Bounds, radio(t, tt, "Rich text").Bounds
	if err := tt.Click("Rich text"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionMove.Duration / 2)
	left, _ := thumbSpan(t, tt, a)
	if left <= first.X+1 || left >= second.X-1 {
		t.Errorf("halfway, the thumb starts at %v, want between %v and %v", left, first.X, second.X)
	}
}
