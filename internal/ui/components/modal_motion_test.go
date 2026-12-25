package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// motionModal is a window with a button that opens a modal, whose Delete button
// counts its presses and closes it.
type motionModal struct {
	open    *ui.Signal[bool]
	frame   ModalFrame
	deletes int
}

func (m *motionModal) view() {
	m.open = ui.NewSignal(false)
	ui.Button("Open").Key("open").OnClick(func() { m.open.Set(true) })
	ui.Show(m.open.Get, func() {
		Modal(&m.frame, ModalSpec{
			ID:      "motion",
			Label:   "Preview",
			Width:   600,
			Height:  400,
			OnClose: func() { m.open.Set(false) },
			Content: func(ModalPanel) {
				ui.Button("Delete").OnClick(func() {
					m.deletes++
					m.open.Set(false)
				})
			},
		})
	})
}

func openMotionModal(t *testing.T, a appearance, reduce bool) (*ui.Tester, *motionModal) {
	t.Helper()
	m := &motionModal{}
	tt := newTester(t, m.view, 900, 600, a.options())
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt, m
}

func previewBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	return mustRole(t, tt, ui.RoleDialog, "Preview").Bounds
}

func TestModalFadesInWithItsScrimAndRisesIntoPlace(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		tt, _ := openMotionModal(t, a, false)
		bare := scrimAt(tt)
		if err := tt.Click("Open"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(theme.MotionOpen.Duration / 4)
		early, earlyY := scrimDepth(tt, bare), previewBounds(t, tt).Y
		settle(t, tt)
		full, restY := scrimDepth(tt, bare), previewBounds(t, tt).Y
		if early <= 0 || early >= full {
			t.Errorf("a quarter in, the scrim covers %v, want between 0 and %v", early, full)
		}
		if earlyY <= restY || earlyY-restY > dialogRise*a.scale+1 {
			t.Errorf("a quarter in, the panel is at %v, want a little below its place at %v", earlyY, restY)
		}
	})
}

func TestModalFadesOutWithItsScrimAndGivesTheFocusBackAtOnce(t *testing.T) {
	tt, _ := openMotionModal(t, appearance{scale: 1}, false)
	bare := scrimAt(tt)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	full := scrimDepth(tt, bare)
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused("Open") {
		t.Error("the focus did not return to the button that opened the modal while it fades")
	}
	tt.Advance(theme.MotionClose.Duration / 2)
	if mid := scrimDepth(tt, bare); mid <= 0 || mid >= full {
		t.Errorf("halfway out, the scrim covers %v, want between 0 and %v", mid, full)
	}
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Preview"); ok {
		t.Error("a modal on its way out is still there for assistive technology")
	}
	settle(t, tt)
	if got := scrimDepth(tt, bare); got != 0 {
		t.Errorf("after it left, the scrim still covers %v", got)
	}
}

func TestModalOnItsWayOutTakesNoSecondPressAndNoClickOnItsScrim(t *testing.T) {
	tt, m := openMotionModal(t, appearance{scale: 1}, false)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	del := mustRole(t, tt, ui.RoleButton, "Delete").Bounds
	if err := tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(theme.MotionClose.Duration / 2)
	tt.ClickAt(center(del))
	tt.Key(0, ui.KeyEnter)
	settle(t, tt)
	if m.deletes != 1 {
		t.Errorf("Delete ran %d times, want once", m.deletes)
	}
}

func TestModalScrimClickStillClosesItAndAPressOnThePanelDoesNot(t *testing.T) {
	tt, m := openMotionModal(t, appearance{scale: 1}, false)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	settle(t, tt)
	panel := previewBounds(t, tt)
	tt.ClickAt(ui.Point{X: panel.X + 20, Y: panel.Y + panel.H - 20})
	if !m.open.Peek() {
		t.Fatal("a press on the bare panel closed the modal")
	}
	tt.ClickAt(ui.Point{X: 5, Y: 590})
	if m.open.Peek() {
		t.Error("a press on the scrim did not close the modal")
	}
}

func TestModalDoesNotRiseWhereTheDesktopAsksForLessMotion(t *testing.T) {
	tt, _ := openMotionModal(t, appearance{scale: 1}, true)
	if err := tt.Click("Open"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	first := previewBounds(t, tt).Y
	settle(t, tt)
	if rest := previewBounds(t, tt).Y; first != rest {
		t.Errorf("the panel moves from %v to %v, want it still", first, rest)
	}
}

func TestModalStopsAskingForFramesOnceItIsInAndOut(t *testing.T) {
	tt, _ := openMotionModal(t, appearance{scale: 1}, false)
	tt.Click("Open")
	for _, step := range []func(){func() {}, func() { tt.Key(0, ui.KeyEscape) }} {
		step()
		if !tt.FrameRequested() {
			t.Fatal("the modal moves and asks for no frame")
		}
		settle(t, tt)
		before := tt.Stats().Frames
		tt.Advance(10 * theme.MotionOpen.Duration)
		if after := tt.Stats().Frames; after != before {
			t.Errorf("%d frames after the modal settled", after-before)
		}
	}
}
