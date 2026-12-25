package workspace

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

func mainX(t *testing.T, tt *ui.Tester) float32 {
	t.Helper()
	main, ok := tt.AccessByRole(ui.RoleMain, "")
	if !ok {
		t.Fatal("no content")
	}
	return main.Bounds.X
}

func settleWindow(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for i := 0; i < 60 && tt.FrameRequested(); i++ {
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Fatal("the window still asks for frames after 60 of them")
	}
}

// The toggle in the title bar moves the sidebar and the list and reader beside
// it as one, and the pane that reads the choice sees it at once.
func TestSidebarToggleMovesTheContentWithTheSidebar(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	settleWindow(t, f.tt)
	open := mainX(t, f.tt)
	rail := components.RailWidth

	if err := f.tt.Click("Hide sidebar"); err != nil {
		t.Fatal(err)
	}
	if !f.w.SidebarCollapsed() {
		t.Fatal("the choice did not apply at once")
	}
	f.tt.Advance(theme.MotionClose.Duration / 2)
	if x := mainX(t, f.tt); x <= rail || x >= open {
		t.Errorf("halfway, the content is at %v, want between %v and %v", x, rail, open)
	}
	settleWindow(t, f.tt)
	if x := mainX(t, f.tt); x != rail {
		t.Errorf("closed, the content is at %v, want %v", x, rail)
	}
}

// Switching between Mail, Calendar and the Address Book unmounts one pane and
// mounts the next, and the sidebar stays where it is the whole time.
func TestSwitchingDestinationsNeverMovesTheSidebar(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	settleWindow(t, f.tt)
	open := mainX(t, f.tt)

	f.w.NavigateTo(DestinationCalendar)
	waitWorkspaceUntil(t, f.tt, func() bool {
		if x := mainX(t, f.tt); x != open {
			t.Fatalf("while switching to Calendar the content is at %v, want it to stay at %v", x, open)
		}
		return f.w.Destination() == DestinationCalendar && f.w.activePane != nil
	}, "Calendar pane open")
	if f.tt.FrameRequested() {
		t.Error("switching destinations left the sidebar moving")
	}
}

// With less than 72 rem to spare the sidebar becomes a drawer, and a window the
// user resizes across that width never shows the sidebar moving.
func TestResizingTheWindowNeverMovesTheSidebar(t *testing.T) {
	f := newShellFixture(t, 1280, 800)
	f.openMail(t)
	settleWindow(t, f.tt)
	f.tt.Resize(640, 800)
	if x := mainX(t, f.tt); x != components.RailWidth {
		t.Errorf("one frame after narrowing, the content is at %v", x)
	}
	if f.tt.FrameRequested() {
		t.Error("narrowing the window left something moving")
	}
	f.tt.Resize(1280, 800)
	if x := mainX(t, f.tt); x == components.RailWidth {
		t.Error("one frame after widening, the sidebar is not back")
	}
	if f.tt.FrameRequested() {
		t.Error("widening the window left something moving")
	}
}

// navigationRight is how far the drawer's panel shows, along a row of the
// window below the title bar: the last pixel of its fill.
func navigationRight(f *shellFixture) int {
	nav := theme.Light().Navigation
	img := f.tt.Image()
	last := 0
	for x := 0; x < 640; x++ {
		if p := img.RGBAAt(x, 400); p.R == nav.R && p.G == nav.G && p.B == nav.B {
			last = x + 1
		}
	}
	return last
}

func scrimShade(f *shellFixture) uint8 { return f.tt.Image().RGBAAt(620, 400).R }

func TestDrawerIsUncoveredFromTheRailAndItsScrimFadesWithIt(t *testing.T) {
	f := newShellFixture(t, 640, 720)
	f.openMail(t)
	settleWindow(t, f.tt)
	clear := scrimShade(f)
	rail := int(components.RailWidth)
	full := rail + int(components.ExpandedPaneWidth)

	f.mailPanes[0].args.ToggleSidebar()
	f.tt.Advance(theme.MotionOpen.Duration / 2)
	if right := navigationRight(f); right <= rail+8 || right >= full-8 {
		t.Errorf("halfway, the drawer shows to %d, want between %d and %d", right, rail, full)
	}
	if shade := scrimShade(f); shade >= clear || shade <= 190 {
		t.Errorf("halfway, the scrim is %d, want it between clear %d and full", shade, clear)
	}
	settleWindow(t, f.tt)
	if right := navigationRight(f); right < full-2 {
		t.Errorf("open, the drawer shows to %d, want %d", right, full)
	}
	full8 := scrimShade(f)

	f.mailPanes[0].args.ToggleSidebar()
	f.tt.Advance(theme.MotionClose.Duration / 2)
	if shade := scrimShade(f); shade <= full8 || shade >= clear {
		t.Errorf("halfway closed, the scrim is %d, want it between %d and %d", shade, full8, clear)
	}
	if right := navigationRight(f); right <= rail+8 || right >= full-8 {
		t.Errorf("halfway closed, the drawer shows to %d, want between %d and %d", right, rail, full)
	}
	if _, ok := f.tt.AccessByRole(ui.RoleNavigation, "Expanded navigation"); ok {
		t.Error("the drawer that is leaving is still read as navigation")
	}
	settleWindow(t, f.tt)
	if right := navigationRight(f); right != 0 {
		t.Errorf("closed, the drawer still shows to %d", right)
	}
	if shade := scrimShade(f); shade != clear {
		t.Errorf("closed, the scrim is still %d, want %d", shade, clear)
	}
}

// MyGo cannot bring back an overlay that is leaving, so a drawer opened again
// halfway through closing opens anew. It must still end open, once.
func TestDrawerOpenedAgainWhileItClosesEndsOpen(t *testing.T) {
	f := newShellFixture(t, 640, 720)
	f.openMail(t)
	settleWindow(t, f.tt)
	args := f.mailPanes[0].args
	args.ToggleSidebar()
	f.tt.Advance(theme.MotionOpen.Duration / 2)
	args.ToggleSidebar()
	f.tt.Frame()
	args.ToggleSidebar()
	settleWindow(t, f.tt)
	if right := navigationRight(f); right < int(components.RailWidth+components.ExpandedPaneWidth)-2 {
		t.Errorf("the drawer ends at %d", right)
	}
	count := 0
	for _, info := range f.tt.AccessAll() {
		if info.Role == ui.RoleNavigation && info.Name == "Expanded navigation" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("%d drawers are read as navigation, want one", count)
	}
}

func TestDrawerSnapsWhereTheDesktopAsksForLessMotion(t *testing.T) {
	f := newShellFixture(t, 640, 720)
	f.tt.SetReduceMotion(true)
	f.openMail(t)
	settleWindow(t, f.tt)
	full := int(components.RailWidth + components.ExpandedPaneWidth)
	f.mailPanes[0].args.ToggleSidebar()
	f.tt.Frame()
	if right := navigationRight(f); right < full-2 {
		t.Errorf("one frame after opening, the drawer shows to %d, want %d", right, full)
	}
	f.mailPanes[0].args.ToggleSidebar()
	f.tt.Frame()
	if right := navigationRight(f); right != 0 {
		t.Errorf("one frame after closing, the drawer still shows to %d", right)
	}
}
