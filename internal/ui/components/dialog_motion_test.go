package components

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const motionQuestion = "Remove the saved sign-in?"

// motionDialog is a window with a button that opens a confirmation, whose
// Remove button counts its presses.
type motionDialog struct {
	shown   *ui.Signal[string]
	removes int
}

func (m *motionDialog) view() {
	m.shown = ui.NewSignal("")
	ui.Button("Open").Key("open").OnClick(func() { m.shown.Set(motionQuestion) })
	ui.DialogFor(m.shown, func(title string, panel ui.Element) {
		ConfirmPanel(panel).Role(ui.RoleAlertDialog).Label(title)
		DialogHeading(title)
		DialogButtons(func() {
			DialogCancelButton("Cancel").OnClick(func() { m.shown.Set("") })
			DialogDangerButton("Remove").OnClick(func() {
				m.removes++
				m.shown.Set("")
			})
		})
	})
}

func openMotionDialog(t *testing.T, a appearance, reduce bool) (*ui.Tester, *motionDialog) {
	t.Helper()
	m := &motionDialog{}
	tt := newTester(t, m.view, 900, 600, a.options())
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt, m
}

// scrimAt is the color of the window's bottom left corner, which only the scrim covers, as
// a sum of its channels.
func scrimAt(tt *ui.Tester) float32 {
	c := pixelAt(tt, 4, 590)
	return float32(c.R) + float32(c.G) + float32(c.B)
}

// scrimDepth is how far the scrim has covered the window, from 0 bare.
func scrimDepth(tt *ui.Tester, bare float32) float32 {
	return float32(math.Abs(float64(scrimAt(tt) - bare)))
}

func panelBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	return mustRole(t, tt, ui.RoleAlertDialog, motionQuestion).Bounds
}

func TestDialogFadesInWithItsScrimAndRisesIntoPlace(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		tt, _ := openMotionDialog(t, a, false)
		bare := scrimAt(tt)
		if err := tt.Click("Open"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(theme.MotionOpen.Duration / 4)
		early, earlyY := scrimDepth(tt, bare), panelBounds(t, tt).Y
		tt.Advance(theme.MotionOpen.Duration / 4)
		mid := scrimDepth(tt, bare)
		settle(t, tt)
		full, restY := scrimDepth(tt, bare), panelBounds(t, tt).Y
		if early <= 0 || early >= full {
			t.Errorf("a quarter in, the scrim covers %v, want between 0 and %v", early, full)
		}
		if mid <= early || mid > full {
			t.Errorf("the scrim does not deepen: %v, then %v, then %v", early, mid, full)
		}
		if earlyY <= restY || earlyY-restY > dialogRise*a.scale+1 {
			t.Errorf("a quarter in, the panel is at %v, want a little below its place at %v", earlyY, restY)
		}
	})
}

func TestDialogFadesOutWithItsScrim(t *testing.T) {
	tt, _ := openMotionDialog(t, appearance{scale: 1}, false)
	bare := scrimAt(tt)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	full := scrimDepth(tt, bare)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionClose.Duration / 2)
	if mid := scrimDepth(tt, bare); mid <= 0 || mid >= full {
		t.Errorf("halfway out, the scrim covers %v, want between 0 and %v", mid, full)
	}
	if _, ok := tt.AccessByRole(ui.RoleAlertDialog, motionQuestion); ok {
		t.Error("a dialog on its way out is still there for assistive technology")
	}
	settle(t, tt)
	if got := scrimDepth(tt, bare); got != 0 {
		t.Errorf("after it left, the scrim still covers %v", got)
	}
}

func TestDialogReversedHalfwayGoesOnFromWhereItIs(t *testing.T) {
	tt, _ := openMotionDialog(t, appearance{scale: 1}, false)
	bare := scrimAt(tt)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	full := scrimDepth(tt, bare)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionClose.Duration / 2)
	mid := scrimDepth(tt, bare)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	if got := scrimDepth(tt, bare); got < mid-2 || got >= full {
		t.Errorf("reopened at %v, the scrim covers %v right after, want it from there toward %v", mid, got, full)
	}
	settle(t, tt)
	if got := scrimDepth(tt, bare); got != full {
		t.Errorf("at rest, the scrim covers %v, want %v", got, full)
	}
}

func TestDialogOnItsWayOutTakesNoSecondPress(t *testing.T) {
	tt, m := openMotionDialog(t, appearance{scale: 1}, false)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	remove := mustRole(t, tt, ui.RoleButton, "Remove").Bounds
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionClose.Duration / 2)
	tt.ClickAt(center(remove))
	tt.Key(0, ui.KeyEnter)
	settle(t, tt)
	if m.removes != 1 {
		t.Errorf("Remove ran %d times, want once", m.removes)
	}
}

func TestDialogGivesTheFocusBackAtOnceAsItCloses(t *testing.T) {
	tt, _ := openMotionDialog(t, appearance{scale: 1}, false)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("Open") {
		t.Error("the focus did not return to the button that opened the dialog while the dialog fades")
	}
}

func TestDialogDoesNotRiseWhereTheDesktopAsksForLessMotion(t *testing.T) {
	tt, _ := openMotionDialog(t, appearance{scale: 1}, true)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	first := panelBounds(t, tt).Y
	settle(t, tt)
	if rest := panelBounds(t, tt).Y; first != rest {
		t.Errorf("the panel moves from %v to %v, want it still", first, rest)
	}
}

func TestDialogStopsAskingForFramesOnceItIsInAndOut(t *testing.T) {
	tt, _ := openMotionDialog(t, appearance{scale: 1}, false)
	for _, name := range []string{"Open", "Cancel"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
		if !tt.FrameRequested() {
			t.Fatalf("after %s, the dialog moves and asks for no frame", name)
		}
		settle(t, tt)
		before := tt.Stats().Frames
		tt.Advance(10 * theme.MotionOpen.Duration)
		if after := tt.Stats().Frames; after != before {
			t.Errorf("%d frames after %s settled", after-before, name)
		}
	}
}
