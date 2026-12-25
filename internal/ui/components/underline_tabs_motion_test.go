package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// barSpan returns where the accent underline shows along the foot of the tab
// list, from its first pixel to the one after its last.
func barSpan(t *testing.T, tt *ui.Tester, a appearance) (left, right float32) {
	t.Helper()
	list := mustRole(t, tt, ui.RoleTabList, "Message filter").Bounds
	y := list.Y + list.H - underlineBarHeight/2
	img, want := tt.Image(), a.palette().Primary
	left, right = -1, -1
	for x := int(list.X); x < int(list.X+list.W); x++ {
		if near(pixelIn(img, float32(x), y), want) {
			if left < 0 {
				left = float32(x)
			}
			right = float32(x + 1)
		}
	}
	return left, right
}

// restSpan is where the bar rests under the tab at index chosen, as drawn
// without any move.
func restSpan(t *testing.T, a appearance, chosen int) (left, right float32) {
	t.Helper()
	tt := newTester(t, (&tabsApp{selected: chosen}).view, 500, 200, a.options())
	return barSpan(t, tt, a)
}

func openTabs(t *testing.T, a appearance, reduce bool) *ui.Tester {
	t.Helper()
	tt := newTester(t, (&tabsApp{}).view, 500, 200, a.options())
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt
}

func TestUnderlineTabsBarSlidesToTheNewTabAndTakesItsWidth(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		tt := openTabs(t, a, false)
		firstLeft, firstRight := barSpan(t, tt, a)
		otherLeft, otherRight := restSpan(t, a, 1)
		if approx(firstRight-firstLeft, otherRight-otherLeft, 1) {
			t.Fatalf("both bars are %v wide, so the test cannot tell the width changes", firstRight-firstLeft)
		}
		if err := tt.Click("Other"); err != nil {
			t.Fatal(err)
		}
		if !tab(t, tt, "Other").Selected || tab(t, tt, "Focused").Selected {
			t.Error("the choice did not apply at once")
		}
		tt.Advance(theme.MotionMove.Duration / 2)
		left, right := barSpan(t, tt, a)
		if left <= firstLeft+1 || left >= otherLeft-1 {
			t.Errorf("halfway, the bar starts at %v, want between %v and %v", left, firstLeft, otherLeft)
		}
		if right <= firstRight+1 || right >= otherRight-1 {
			t.Errorf("halfway, the bar ends at %v, want between %v and %v", right, firstRight, otherRight)
		}
		tt.Advance(2 * theme.MotionMove.Duration)
		left, right = barSpan(t, tt, a)
		if !approx(left, otherLeft, 1) || !approx(right, otherRight, 1) {
			t.Errorf("at rest, the bar spans %v to %v, want %v to %v", left, right, otherLeft, otherRight)
		}
	})
}

func TestUnderlineTabsBarReversedHalfwayGoesOnFromWhereItIs(t *testing.T) {
	a := appearance{scale: 1}
	tt := openTabs(t, a, false)
	wantLeft, wantRight := barSpan(t, tt, a)
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionMove.Duration / 2)
	mid, _ := barSpan(t, tt, a)
	if err := tt.Click("Focused"); err != nil {
		t.Fatal(err)
	}
	if left, _ := barSpan(t, tt, a); left < mid-20 || left > mid+20 {
		t.Errorf("reversed at %v, the bar starts at %v right after, want it near", mid, left)
	}
	tt.Advance(2 * theme.MotionMove.Duration)
	if left, right := barSpan(t, tt, a); !approx(left, wantLeft, 1) || !approx(right, wantRight, 1) {
		t.Errorf("at rest, the bar spans %v to %v, want %v to %v", left, right, wantLeft, wantRight)
	}
}

func TestUnderlineTabsBarStopsAskingForFramesWhenItArrives(t *testing.T) {
	tt := openTabs(t, appearance{scale: 1}, false)
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	if !tt.FrameRequested() {
		t.Fatal("the bar moves and asks for no frame")
	}
	settle(t, tt)
	before := tt.Stats().Frames
	tt.Advance(10 * theme.MotionMove.Duration)
	if after := tt.Stats().Frames; after != before {
		t.Errorf("%d frames after the bar arrived", after-before)
	}
}

func TestUnderlineTabsBarJumpsWhereTheDesktopAsksForLessMotion(t *testing.T) {
	a := appearance{scale: 1}
	tt := openTabs(t, a, true)
	wantLeft, wantRight := restSpan(t, a, 1)
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	left, right := barSpan(t, tt, a)
	if !approx(left, wantLeft, 1) || !approx(right, wantRight, 1) {
		t.Errorf("after one frame, the bar spans %v to %v, want %v to %v", left, right, wantLeft, wantRight)
	}
	settle(t, tt)
}

func TestUnderlineTabsBarStartsUnderTheChosenTab(t *testing.T) {
	a := appearance{scale: 1}
	tt := openTabs(t, a, false)
	focused := tab(t, tt, "Focused").Bounds
	if left, right := barSpan(t, tt, a); left < focused.X || right > focused.X+focused.W || right-left < focused.W/2 {
		t.Errorf("at first paint, the bar spans %v to %v, want it under the tab at %v to %v", left, right, focused.X, focused.X+focused.W)
	}
	if tt.FrameRequested() {
		t.Error("the first paint left the bar moving")
	}
}

func TestUnderlineTabsKeepTheFocusOnTheirTabsWhileTheBarMoves(t *testing.T) {
	tt := openTabs(t, appearance{scale: 1}, false)
	if err := tt.Click("Focused"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.Focused("Other") || !tab(t, tt, "Other").Selected {
		t.Error("the arrow key did not move the focus and the choice to Other at once")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("After") {
		t.Error("Tab from the tabs does not reach the next control while the bar moves")
	}
}

func TestUnderlineTabsListsDoNotShareABar(t *testing.T) {
	a := appearance{scale: 1}
	two := func() {
		for _, id := range []string{"one", "two"} {
			UnderlineTabs(UnderlineTabsSpec{ID: id, Label: id, Tabs: Fixed([]UnderlineTab{{Label: id + " a"}, {Label: id + " b"}})})
		}
	}
	tt := newTester(t, two, 500, 200, a.options())
	other := mustRole(t, tt, ui.RoleTabList, "two").Bounds
	before := barPixels(tt, other, a)
	if err := tt.Click("one b"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionMove.Duration / 2)
	if got := barPixels(tt, other, a); got != before {
		t.Errorf("the other list shows %d bar pixels while the first one moves, want %d", got, before)
	}
}

func barPixels(tt *ui.Tester, list ui.Rect, a appearance) int {
	n := 0
	img := tt.Image()
	for x := int(list.X); x < int(list.X+list.W); x++ {
		if near(pixelIn(img, float32(x), list.Y+list.H-underlineBarHeight/2), a.palette().Primary) {
			n++
		}
	}
	return n
}

// The bar sits below the labels and so never covers one, in either direction,
// and every label is drawn the whole way.
func TestUnderlineTabsBarNeverCoversALabelWhileItMoves(t *testing.T) {
	labels := []string{"Focused", "Other", "Archived"}
	for _, move := range []struct{ name, from, to string }{
		{"right", "Focused", "Archived"},
		{"left", "Archived", "Focused"},
	} {
		forEachAppearance(t, func(t *testing.T, a appearance) {
			app := &tabsApp{}
			if move.from == "Archived" {
				app.selected = 2
			}
			tt := newTester(t, app.view, 500, 200, a.options())
			ink := func(name string) int {
				b := tab(t, tt, name).Bounds
				return inkPixels(tt, ui.Rect{X: b.X, Y: b.Y, W: b.W, H: b.H - 2*underlineBarHeight}, a.palette().Content)
			}
			rest := map[string]int{}
			for _, name := range labels {
				if rest[name] = ink(name); rest[name] == 0 {
					t.Fatalf("%s shows no label at rest, so the test cannot tell it is covered", name)
				}
			}
			if err := tt.Click(move.to); err != nil {
				t.Fatal(err)
			}
			for step := 0; step < 12; step++ {
				for _, name := range labels {
					if got := ink(name); got < rest[name]*3/4 {
						t.Errorf("moving %s, %q shows %d label pixels %d steps in, from %d at rest", move.name, name, got, step+1, rest[name])
					}
				}
				tt.Advance(theme.MotionMove.Duration / 12)
			}
		})
	}
}
