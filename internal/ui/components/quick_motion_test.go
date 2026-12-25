package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// optionFillAt is the color at the right end of an option, which no text covers.
func optionFillAt(t *testing.T, tt *ui.Tester, name string) (r, g, b uint8) {
	t.Helper()
	box := mustRole(t, tt, ui.RoleListItem, name).Bounds
	c := pixelAt(tt, box.X+box.W-8, box.Y+box.H/2)
	return c.R, c.G, c.B
}

func between(got, a, b uint8) bool {
	lo, hi := min(a, b), max(a, b)
	return got > lo && got < hi
}

func TestListOptionColorsFadeWithQuickOnHover(t *testing.T) {
	app := newListApp()
	tt := newTester(t, app.view, 400, 400)
	box := mustRole(t, tt, ui.RoleListItem, "Alpha").Bounds
	rest, _, _ := optionFillAt(t, tt, "Alpha")
	tt.MoveTo(ui.Point{X: box.X + box.W - 8, Y: box.Y + box.H/2})
	tt.Advance(theme.MotionQuick.Duration / 4)
	mid, _, _ := optionFillAt(t, tt, "Alpha")
	tt.Advance(theme.MotionQuick.Duration * 3 / 4)
	full, _, _ := optionFillAt(t, tt, "Alpha")
	if !between(mid, rest, full) {
		t.Errorf("a quarter in, the fill is %v, want between %v and %v", mid, rest, full)
	}
	settle(t, tt)
	if end, _, _ := optionFillAt(t, tt, "Alpha"); full != end {
		t.Errorf("a fade of the Quick time left the fill at %v, want %v at its end", full, end)
	}
	before := tt.Stats().Frames
	tt.Advance(10 * theme.MotionQuick.Duration)
	if after := tt.Stats().Frames; after != before {
		t.Errorf("%d frames after the fade ended", after-before)
	}
}

func TestListOptionColorsFadeWhereTheDesktopAsksForLessMotion(t *testing.T) {
	app := newListApp()
	tt := newTester(t, app.view, 400, 400)
	tt.SetReduceMotion(true)
	tt.Frame()
	box := mustRole(t, tt, ui.RoleListItem, "Alpha").Bounds
	rest, _, _ := optionFillAt(t, tt, "Alpha")
	tt.MoveTo(ui.Point{X: box.X + box.W - 8, Y: box.Y + box.H/2})
	tt.Advance(theme.MotionQuick.Duration / 4)
	mid, _, _ := optionFillAt(t, tt, "Alpha")
	tt.Advance(theme.MotionQuick.Duration)
	full, _, _ := optionFillAt(t, tt, "Alpha")
	if !between(mid, rest, full) {
		t.Errorf("a quarter in, the fill is %v, want a fade between %v and %v, as MyGo keeps fades in place", mid, rest, full)
	}
}

// An Instant list never fades: a row that scrolls in, is reused for another
// item or is passed by a held arrow key shows the fill of its item at once.
func TestInstantListOptionsTakeTheirFillsAtOnce(t *testing.T) {
	app := newListApp()
	app.instant = true
	tt := newTester(t, app.view, 400, 400)
	box := mustRole(t, tt, ui.RoleListItem, "Alpha").Bounds
	rest, _, _ := optionFillAt(t, tt, "Alpha")
	tt.MoveTo(ui.Point{X: box.X + box.W - 8, Y: box.Y + box.H/2})
	tt.Frame()
	hovered, _, _ := optionFillAt(t, tt, "Alpha")
	if hovered == rest {
		t.Fatal("the hover shows no fill after a frame")
	}
	if tt.FrameRequested() {
		t.Error("a hover left something moving")
	}
	tt.Advance(theme.MotionQuick.Duration / 2)
	if mid, _, _ := optionFillAt(t, tt, "Alpha"); mid != hovered {
		t.Errorf("halfway the fill is %v, want %v at once", mid, hovered)
	}
}

func TestInstantListOptionsLeaveNoTrailBehindAHeldArrowKey(t *testing.T) {
	app := newListApp()
	app.instant = true
	app.selected = 0
	tt := newTester(t, app.view, 400, 400)
	if err := tt.Focus("Alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	restR, _, _ := optionFillAt(t, tt, "Delta")
	selectedR, _, _ := optionFillAt(t, tt, "Alpha")
	if restR == selectedR {
		t.Fatal("setup: a selected option looks like a resting one")
	}
	for _, name := range []string{"Beta", "Gamma", "Delta"} {
		tt.Key(0, ui.KeyDown)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("the selection moved to %s and left something moving", name)
		}
		for _, other := range app.items {
			want := restR
			if other == name {
				want = selectedR
			}
			if got, _, _ := optionFillAt(t, tt, other); got != want {
				t.Errorf("after the key moved to %s, %s is filled %v, want %v", name, other, got, want)
			}
		}
	}
}

func TestNavItemSelectionFadesWithQuick(t *testing.T) {
	app := &navApp{selected: "inbox"}
	tt := newTester(t, app.view, 320, 240)
	drafts := mustAccess(t, tt, "Drafts").Bounds
	at := func() uint8 { return pixelAt(tt, drafts.X+drafts.W-6, drafts.Y+drafts.H/2).R }
	rest := at()
	if err := tt.Click("Drafts"); err != nil {
		t.Fatal(err)
	}
	tt.MoveTo(ui.Point{X: 300, Y: 230})
	tt.Advance(theme.MotionQuick.Duration / 4)
	mid := at()
	settle(t, tt)
	if full := at(); !between(mid, rest, full) {
		t.Errorf("a quarter in, the selected fill is %v, want between %v and %v", mid, rest, full)
	}
}

func TestDialogButtonsFadeWithQuickOnHover(t *testing.T) {
	tt := confirmationTester(t, 900, 600)
	tt.Frame()
	settle(t, tt)
	cancel := mustRole(t, tt, ui.RoleButton, "Cancel").Bounds
	at := func() uint8 { return pixelAt(tt, cancel.X+5, cancel.Y+cancel.H/2).R }
	rest := at()
	tt.MoveTo(center(cancel))
	tt.Advance(theme.MotionQuick.Duration / 4)
	mid := at()
	settle(t, tt)
	if full := at(); !between(mid, rest, full) {
		t.Errorf("a quarter in, the button is %v, want between %v and %v", mid, rest, full)
	}
}
