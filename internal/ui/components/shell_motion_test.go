package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// motionShell is a shell whose sidebar the test collapses and hides, with one
// button in the sidebar to hold the focus.
type motionShell struct {
	collapsed *ui.Signal[bool]
	hidden    *ui.Signal[bool]
	picks     int
}

func newMotionShell() *motionShell {
	return &motionShell{collapsed: ui.NewSignal(false), hidden: ui.NewSignal(false)}
}

func (m *motionShell) view() {
	theme.Install(Fixed(theme.AppearanceLight), Fixed(false))
	Shell(ShellSpec{
		SidebarCollapsed: m.collapsed.Get,
		HideNavigation:   m.hidden.Get,
		Rail:             func() { AppRail(AppRailSpec{ID: "rail", Label: "Destinations"}) },
		Navigation: func() {
			ui.Button("Pick").OnClick(func() { m.picks++ })
		},
		Content: func(func() NavigationMode) { ui.Text("Content") },
	})
}

func (m *motionShell) open(t *testing.T, width float32, reduce bool) *ui.Tester {
	t.Helper()
	tt := openWindow(t, m.view, width, 600)
	if reduce {
		tt.SetReduceMotion(true)
		tt.Frame()
	}
	return tt
}

func contentX(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	content, ok := tt.AccessByRole(ui.RoleMain, "")
	if !ok {
		t.Fatal("no content")
	}
	return content.Bounds.X
}

func settle(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for i := 0; i < 60 && tt.FrameRequested(); i++ {
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Fatal("the window still asks for frames after 60 of them")
	}
}

var (
	railEdge    = RailWidth
	sidebarEdge = RailWidth + ExpandedPaneWidth
)

func TestSidebarSlidesInAndOutWhenTheUserChoosesIt(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, false)
	if x := contentX(t, tt); x != sidebarEdge {
		t.Fatalf("content starts at %v, want %v", x, sidebarEdge)
	}

	m.collapsed.Set(true)
	tt.Advance(theme.MotionClose.Duration / 2)
	if x := contentX(t, tt); x <= railEdge || x >= sidebarEdge {
		t.Errorf("halfway through closing, content is at %v, want between %v and %v", x, railEdge, sidebarEdge)
	}
	settle(t, tt)
	if x := contentX(t, tt); x != railEdge {
		t.Errorf("closed, content is at %v, want %v", x, railEdge)
	}

	m.collapsed.Set(false)
	tt.Advance(theme.MotionOpen.Duration / 2)
	if x := contentX(t, tt); x <= railEdge || x >= sidebarEdge {
		t.Errorf("halfway through opening, content is at %v, want between %v and %v", x, railEdge, sidebarEdge)
	}
	settle(t, tt)
	if x := contentX(t, tt); x != sidebarEdge {
		t.Errorf("open, content is at %v, want %v", x, sidebarEdge)
	}
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); !ok {
		t.Error("the sidebar did not come back")
	}
}

func TestSidebarClosesInLessTimeThanItOpens(t *testing.T) {
	frames := func(collapse bool) int {
		m := newMotionShell()
		m.collapsed.Set(!collapse)
		tt := m.open(t, 1280, false)
		m.collapsed.Set(collapse)
		n := 0
		for tt.Frame(); tt.FrameRequested() && n < 60; n++ {
			tt.Frame()
		}
		return n
	}
	if closing, opening := frames(true), frames(false); closing >= opening {
		t.Errorf("closing took %d frames and opening %d, want closing shorter", closing, opening)
	}
}

func TestSidebarReversedHalfwayContinuesFromWhereItIs(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, false)
	m.collapsed.Set(true)
	tt.Advance(theme.MotionClose.Duration / 2)
	mid := contentX(t, tt)

	m.collapsed.Set(false)
	tt.Frame()
	if x := contentX(t, tt); x < mid-theme.SpaceXL || x > mid+theme.SpaceXL*3 {
		t.Errorf("reversed at %v, the next frame is at %v, want it to go on from there", mid, x)
	}
	settle(t, tt)
	if x := contentX(t, tt); x != sidebarEdge {
		t.Errorf("reversed, content ends at %v, want %v", x, sidebarEdge)
	}
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); !ok {
		t.Error("the sidebar is gone after it was brought back")
	}
}

func TestSidebarFillsTheRoomUpToTheContentWhileItMoves(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, false)
	nav := theme.Light().Navigation
	m.collapsed.Set(true)
	for i := 0; i < 12 && tt.FrameRequested(); i++ {
		tt.Frame()
		x := int(contentX(t, tt))
		if x <= int(railEdge)+4 {
			break
		}
		if p := tt.Image().RGBAAt(x-4, 300); p.R != nav.R || p.G != nav.G || p.B != nav.B {
			t.Fatalf("frame %d: left of the content at %d is %+v, want the sidebar's %+v", i, x, p, nav)
		}
	}
}

func TestSidebarThatLeavesTakesNoInputAndNoFocus(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, false)
	if err := tt.Focus("Pick"); err != nil {
		t.Fatal(err)
	}
	m.collapsed.Set(true)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleNavigation, "Navigation"); ok {
		t.Error("the sidebar leaving is still read as navigation")
	}
	if tt.Focused("Pick") {
		t.Error("the sidebar leaving keeps the focus")
	}
	if err := tt.Click("Pick"); err == nil && m.picks > 0 {
		t.Error("a click reached the sidebar leaving")
	}
}

func TestSidebarStopsAskingForFramesWhenItArrives(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, false)
	m.collapsed.Set(true)
	tt.Frame()
	if !tt.FrameRequested() {
		t.Fatal("the sidebar moves and asks for no frame")
	}
	settle(t, tt)
	before := tt.Stats().Frames
	tt.Advance(time.Second)
	if after := tt.Stats().Frames; after != before {
		t.Errorf("%d frames after it arrived", after-before)
	}
}

func TestSidebarSnapsWhereTheDesktopAsksForLessMotion(t *testing.T) {
	m := newMotionShell()
	tt := m.open(t, 1280, true)
	m.collapsed.Set(true)
	tt.Frame()
	if x := contentX(t, tt); x != railEdge {
		t.Errorf("content is at %v after one frame, want %v", x, railEdge)
	}
	if tt.FrameRequested() {
		t.Error("a sidebar that snapped still asks for frames")
	}
	m.collapsed.Set(false)
	tt.Frame()
	if x := contentX(t, tt); x != sidebarEdge {
		t.Errorf("content is at %v after one frame, want %v", x, sidebarEdge)
	}
}

func TestSidebarTakesTheWindowsWidthAndAPaneWithNoneAtOnce(t *testing.T) {
	t.Run("a narrow window", func(t *testing.T) {
		m := newMotionShell()
		tt := m.open(t, 1280, false)
		tt.Resize(640, 600)
		if x := contentX(t, tt); x != railEdge {
			t.Errorf("content is at %v after one frame, want %v", x, railEdge)
		}
		if tt.FrameRequested() {
			t.Error("a resize left something moving")
		}
		tt.Resize(1280, 600)
		if x := contentX(t, tt); x != sidebarEdge {
			t.Errorf("content is at %v after one frame, want %v", x, sidebarEdge)
		}
		if tt.FrameRequested() {
			t.Error("a resize left something moving")
		}
	})
	t.Run("a pane with no sidebar", func(t *testing.T) {
		m := newMotionShell()
		tt := m.open(t, 1280, false)
		m.hidden.Set(true)
		tt.Frame()
		if x := contentX(t, tt); x != railEdge {
			t.Errorf("content is at %v after one frame, want %v", x, railEdge)
		}
		m.hidden.Set(false)
		tt.Frame()
		if x := contentX(t, tt); x != sidebarEdge {
			t.Errorf("content is at %v after one frame, want %v", x, sidebarEdge)
		}
	})
}

func TestSidebarThatStartsOpenOrClosedIsThereAtOnce(t *testing.T) {
	for _, collapsed := range []bool{false, true} {
		m := newMotionShell()
		m.collapsed.Set(collapsed)
		tt := m.open(t, 1280, false)
		want := sidebarEdge
		if collapsed {
			want = railEdge
		}
		if x := contentX(t, tt); x != want {
			t.Errorf("collapsed=%v: content starts at %v, want %v", collapsed, x, want)
		}
		if tt.FrameRequested() {
			t.Errorf("collapsed=%v: the first paint left something moving", collapsed)
		}
	}
}
