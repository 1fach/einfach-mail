package settings

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

func newDialogTester(t *testing.T, w, h int) (*settingsHarness, *ui.Tester) {
	t.Helper()
	hn := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	return hn, ui.NewTester(hn.build, w, h)
}

func TestDialogOpensCenteredAtItsFixedSizeOnEverySection(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	for _, section := range []string{"Appearance", "Notifications", "Experimental"} {
		if err := tt.Click(section); err != nil {
			t.Fatalf("open %s: %v", section, err)
		}
		x, y, w, hgt := h.view.Frame()
		if w != DialogWidth || hgt != DialogHeight || x != (1280-DialogWidth)/2 || y != (800-DialogHeight)/2 {
			t.Fatalf("%s frame = %v,%v %vx%v, want centered %vx%v", section, x, y, w, hgt, DialogWidth, DialogHeight)
		}
	}
	dialog, ok := tt.AccessByRole(ui.RoleDialog, "Settings")
	if !ok || dialog.Bounds.W != DialogWidth || dialog.Bounds.H != DialogHeight {
		t.Fatalf("dialog = %+v (ok=%t), want %vx%v", dialog.Bounds, ok, DialogWidth, DialogHeight)
	}
	list, ok := tt.AccessByRole(ui.RoleGroup, "Settings sections")
	if !ok || list.Bounds.W != 200 {
		t.Fatalf("section list = %+v (ok=%t), want 200 px wide", list.Bounds, ok)
	}
}

func TestDialogFitsASmallWindowAndUsesTheSectionStrip(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
		tt := ui.NewTesterWith(h.build, 640, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
		x, y, w, hgt := h.view.Frame()
		if x < 0 || y < 0 || x+w > 640 || y+hgt > 720 {
			t.Fatalf("%vx: dialog %v,%v %vx%v leaves the 640x720 window", scale, x, y, w, hgt)
		}
		if _, ok := tt.AccessByRole(ui.RoleGroup, "Settings sections"); ok {
			t.Fatalf("%vx: a narrow dialog must swap the section list for the strip", scale)
		}
		if _, ok := tt.AccessByRole(ui.RoleTabList, "Settings sections"); !ok {
			t.Fatalf("%vx: missing the section strip", scale)
		}
	}
}

func TestDialogCloseButtonEscapeAndScrimClose(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	if err := tt.Click("Close settings"); err != nil {
		t.Fatalf("click close: %v", err)
	}
	if h.closes != 1 {
		t.Fatalf("closes after the button = %d, want 1", h.closes)
	}
	tt.Key(0, ui.KeyEscape)
	if h.closes != 2 {
		t.Fatalf("closes after Escape = %d, want 2", h.closes)
	}
	tt.ClickAt(5, 400)
	if h.closes != 3 {
		t.Fatalf("closes after a scrim click = %d, want 3", h.closes)
	}
	tt.ClickAt(640, 400) // inside the dialog
	if h.closes != 3 {
		t.Fatalf("a click inside the dialog closed it: %d", h.closes)
	}
}

func TestDialogStaysOpenWhileItCannotClose(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	h.blocked = true
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, "Close settings")
	if !ok || !btn.Disabled {
		t.Fatalf("close button = %+v (ok=%t), want disabled", btn, ok)
	}
	tt.Key(0, ui.KeyEscape)
	tt.ClickAt(5, 400)
	if h.closes != 0 {
		t.Fatalf("closes = %d while the dialog cannot close", h.closes)
	}
}

func TestDialogMovesByItsHeaderAndStaysInTheWindow(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	x0, y0, w, hgt := h.view.Frame()
	head, ok := tt.AccessByRole(ui.RoleHeading, "Accounts")
	if ok {
		t.Fatal("Accounts is not mounted in this harness")
	}
	head, ok = tt.AccessByRole(ui.RoleHeading, "Appearance")
	if !ok {
		t.Fatal("missing section heading")
	}
	px, py := head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
	tt.Press(px, py)
	tt.Move(px+40, py+30)
	tt.Move(px+80, py+60)
	tt.Release(px+80, py+60)
	tt.Frame()
	x1, y1, w1, h1 := h.view.Frame()
	if x1 != x0+80 || y1 != y0+60 || w1 != w || h1 != hgt {
		t.Fatalf("after a drag frame = %v,%v %vx%v, want %v,%v %vx%v", x1, y1, w1, h1, x0+80, y0+60, w, hgt)
	}

	// Dragged far past the window's edge the dialog stops at the edge.
	head, _ = tt.AccessByRole(ui.RoleHeading, "Appearance")
	px, py = head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
	tt.Press(px, py)
	tt.Move(px+600, py+600)
	tt.Move(px+1200, py+1200)
	tt.Release(px+1200, py+1200)
	tt.Frame()
	x2, y2, w2, h2 := h.view.Frame()
	if x2 != 1280-w2 || y2 != 800-h2 {
		t.Fatalf("clamped frame = %v,%v %vx%v, want the bottom right corner of the window", x2, y2, w2, h2)
	}
}

func TestDialogResizesFromItsEdgesAndClampsToTheWindowAndMinimum(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	x0, y0, w0, h0 := h.view.Frame()

	// Drag the bottom right corner out by 40 px each way.
	cx, cy := x0+w0-8, y0+h0-8
	tt.Press(cx, cy)
	tt.Move(cx+20, cy+20)
	tt.Move(cx+40, cy+40)
	tt.Release(cx+40, cy+40)
	tt.Frame()
	x1, y1, w1, h1 := h.view.Frame()
	if x1 != x0 || y1 != y0 || w1 != w0+40 || h1 != h0+40 {
		t.Fatalf("after the corner drag frame = %v,%v %vx%v, want %v,%v %vx%v", x1, y1, w1, h1, x0, y0, w0+40, h0+40)
	}

	// Drag the right edge far past the window: it stops at the window.
	ex, ey := x1+w1-3, y1+h1/2
	tt.Press(ex, ey)
	tt.Move(ex+300, ey)
	tt.Move(ex+900, ey)
	tt.Release(ex+900, ey)
	tt.Frame()
	x2, _, w2, _ := h.view.Frame()
	if x2+w2 != 1280 {
		t.Fatalf("right edge at %v, want the window's edge 1280", x2+w2)
	}

	// Drag the right edge far to the left: it stops at the least width.
	rx, ry := x2+w2-3, y1+h1/2
	tt.Press(rx, ry)
	tt.Move(rx-400, ry)
	tt.Move(rx-2000, ry)
	tt.Release(rx-2000, ry)
	tt.Frame()
	x2b, _, w2b, _ := h.view.Frame()
	if w2b != dialogMinWidth || x2b != x2 {
		t.Fatalf("after pulling the right edge in the width is %v at x=%v, want %v anchored at the left edge %v", w2b, x2b, dialogMinWidth, x2)
	}

	// Widen it again to the window's edge so the left edge has room to shrink.
	wx := x2b + w2b - 3
	tt.Press(wx, ry)
	tt.Move(wx+400, ry)
	tt.Move(wx+2000, ry)
	tt.Release(wx+2000, ry)
	tt.Frame()
	x2, _, w2, _ = h.view.Frame()
	if x2+w2 != 1280 {
		t.Fatalf("right edge at %v after widening, want the window's edge 1280", x2+w2)
	}

	// Drag the left edge far to the right: it stops at the least width.
	lx, ly := x2+3, y1+h1/2
	tt.Press(lx, ly)
	tt.Move(lx+400, ly)
	tt.Move(lx+2000, ly)
	tt.Release(lx+2000, ly)
	tt.Frame()
	x3, _, w3, _ := h.view.Frame()
	if w3 != dialogMinWidth || x3+w3 != 1280 {
		t.Fatalf("after shrinking the width is %v at x=%v, want %v anchored at the right edge", w3, x3, dialogMinWidth)
	}

	// Drag the top edge far down: it stops at the least height.
	_, ty, _, th := h.view.Frame()
	tx := x3 + w3/2
	tt.Press(tx, ty+3)
	tt.Move(tx, ty+200)
	tt.Move(tx, ty+3000)
	tt.Release(tx, ty+3000)
	tt.Frame()
	_, y4, _, h4 := h.view.Frame()
	if h4 != dialogMinHeight || y4+h4 != ty+th {
		t.Fatalf("after shrinking the height is %v at y=%v, want %v anchored at the bottom edge", h4, y4, dialogMinHeight)
	}
}

func TestDialogKeepsItsPlaceInAShrinkingWindowAndNeverLeavesIt(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	head, _ := tt.AccessByRole(ui.RoleHeading, "Appearance")
	px, py := head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
	tt.Press(px, py)
	tt.Move(px+100, py+100)
	tt.Move(px+200, py+200)
	tt.Release(px+200, py+200)
	tt.Frame()

	tt.SetSize(900, 700)
	x, y, w, hgt := h.view.Frame()
	if x < 0 || y < 0 || x+w > 900 || y+hgt > 700 {
		t.Fatalf("dialog %v,%v %vx%v leaves the 900x700 window", x, y, w, hgt)
	}
}

func TestFrameStoresOnlyPlacementsInsideTheWindowAtLeastTheMinimumSize(t *testing.T) {
	from := rect{200, 100, 600, 400}
	var moved dialogFrame
	moved.move(from, 5000, 5000, 1280, 800, 1)
	if got := (rect{moved.x, moved.y, moved.w, moved.h}); got != (rect{680, 400, 600, 400}) {
		t.Errorf("move past the corner stored %+v, want the dialog flush with the window's bottom right", got)
	}
	var shrunk dialogFrame
	shrunk.resize(from, resizeEdges{right: true}, -5000, 0, 1280, 800, 1)
	if shrunk.w != dialogMinWidth || shrunk.x != from.x {
		t.Errorf("right edge pulled in stored x=%v w=%v, want x=%v w=%v", shrunk.x, shrunk.w, from.x, float32(dialogMinWidth))
	}
}

func TestFrameFitClampsEveryWayItCanBePlaced(t *testing.T) {
	var f dialogFrame
	if r := f.fit(300, 200, 1); r.w != 300 || r.h != 200 || r.x != 0 || r.y != 0 {
		t.Fatalf("a window below the least size holds the dialog at its own size: %+v", r)
	}
	f.set(rect{x: -50, y: -50, w: 5000, h: 5000})
	if r := f.fit(1000, 700, 1); r != (rect{0, 0, 1000, 700}) {
		t.Fatalf("an oversized frame fits the window: %+v", r)
	}
	f.set(rect{x: 900, y: 600, w: 600, h: 400})
	if r := f.fit(1000, 700, 1); r.x != 400 || r.y != 300 {
		t.Fatalf("an off screen frame is pulled in: %+v", r)
	}
}

func TestAppearanceCardsAreWindowPreviewsInARadioGroup(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	if _, ok := tt.AccessByRole(ui.RoleRadioGroup, "Appearance"); !ok {
		t.Fatalf("missing the Appearance radio group; texts %q", tt.Texts())
	}
	system, ok := tt.AccessByRole(ui.RoleRadio, "System")
	if !ok || !system.Checked {
		t.Fatalf("System card = %+v (ok=%t), want present and checked", system, ok)
	}
	for _, label := range []string{"System", "Light", "Dark"} {
		card, ok := tt.AccessByRole(ui.RoleRadio, label)
		if !ok || card.Bounds.H < 84 {
			t.Fatalf("%s card = %+v (ok=%t), want a card that holds a preview", label, card.Bounds, ok)
		}
	}
	if err := tt.Click("Light"); err != nil {
		t.Fatal(err)
	}
	if h.view.State().Settings().Theme != ThemeLight {
		t.Fatalf("theme = %v, want Light", h.view.State().Settings().Theme)
	}
	if light, _ := tt.AccessByRole(ui.RoleRadio, "Light"); !light.Checked {
		t.Fatal("Light card is not checked after choosing it")
	}
}

func TestSectionRowsAreInsetGroupsWithKeyedRows(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	if err := tt.Click("Notifications"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "New mail notifications"); !ok {
		t.Fatal("missing the notifications inset group")
	}
	for _, label := range []string{"Private", "Sender and subject", "Off"} {
		if _, ok := tt.AccessByRole(ui.RoleRadio, label); !ok {
			t.Fatalf("missing the %s row", label)
		}
	}
	if err := tt.Click("Experimental"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.AccessByRole(ui.RoleGroup, "Experimental"); !ok {
		t.Fatal("missing the experimental inset group")
	}
	if _, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane"); !ok {
		t.Fatal("missing the translucent navigation switch")
	}
	if h.view.State().Section() != SectionExperimental {
		t.Fatal("section did not change")
	}
}

func TestDialogPassesWindowShortcutsOn(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	var ran int
	build := func(c *ui.Context) {
		h.view.State().Apply(c)
		components.Shell(c, components.ShellSpec{Content: func(components.NavigationMode) { ui.Text(c, "Workspace content") }})
		h.view.BuildDialog(c, DialogSpec{
			CanClose:  true,
			Shortcuts: []DialogShortcut{{Mods: ui.Cmd, Key: ui.Key1, Run: func() { ran++ }}},
		})
	}
	tt := ui.NewTester(build, 1280, 800)
	tt.Key(ui.Cmd, ui.Key1)
	if ran != 1 {
		t.Fatalf("shortcut ran %d times over the dialog, want 1", ran)
	}
}
