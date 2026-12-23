package settings

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

func newDialogTester(t *testing.T, w, h float32) (*settingsHarness, *ui.Tester) {
	t.Helper()
	hn := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	return hn, newTester(t, hn.build, w, h)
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
		tt := newTester(t, h.build, 640, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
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
	tt.ClickAt(ui.Point{X: 5, Y: 400})
	if h.closes != 3 {
		t.Fatalf("closes after a scrim click = %d, want 3", h.closes)
	}
	tt.ClickAt(ui.Point{X: 640, Y: 400}) // inside the dialog
	if h.closes != 3 {
		t.Fatalf("a click inside the dialog closed it: %d", h.closes)
	}
}

func TestDialogStaysOpenWhileItCannotClose(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	h.blocked.Set(true)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, "Close settings")
	if !ok || !btn.Disabled {
		t.Fatalf("close button = %+v (ok=%t), want disabled", btn, ok)
	}
	tt.Key(0, ui.KeyEscape)
	tt.ClickAt(ui.Point{X: 5, Y: 400})
	if h.closes != 0 {
		t.Fatalf("closes = %d while the dialog cannot close", h.closes)
	}

	h.blocked.Set(false)
	tt.Frame()
	if btn, _ := tt.AccessByRole(ui.RoleButton, "Close settings"); btn.Disabled {
		t.Fatal("close button stayed disabled once the dialog can close")
	}
	tt.Key(0, ui.KeyEscape)
	if h.closes != 1 {
		t.Fatalf("closes = %d after Escape once the dialog can close, want 1", h.closes)
	}
}

func TestDialogKeepsTheFocusAndGivesItBack(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	open := new(ui.Signal[bool])
	build := func() {
		h.view.State().Install()
		ui.Button("Open settings").OnClick(func() { open.Set(true) })
		ui.Show(open, func() {
			h.view.BuildDialog(DialogSpec{
				CanClose: components.Fixed(true),
				OnClose:  func() { open.Set(false) },
			})
		})
	}
	tt := newTester(t, build, 1280, 800)
	if err := tt.Click("Open settings"); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		tt.Key(0, ui.KeyTab)
		if tt.Focused("Open settings") {
			t.Fatal("Tab left the dialog")
		}
	}
	tt.Key(0, ui.KeyEscape)
	if _, ok := tt.AccessByRole(ui.RoleDialog, "Settings"); ok {
		t.Fatal("Escape did not close the dialog")
	}
	if !tt.Focused("Open settings") {
		t.Fatal("the focus did not return to the button that opened the dialog")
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
	tt.Press(ui.Point{X: px, Y: py}, 0)
	tt.MoveTo(ui.Point{X: px + 40, Y: py + 30})
	tt.MoveTo(ui.Point{X: px + 80, Y: py + 60})
	tt.Release(ui.Point{X: px + 80, Y: py + 60})
	tt.Frame()
	x1, y1, w1, h1 := h.view.Frame()
	if x1 != x0+80 || y1 != y0+60 || w1 != w || h1 != hgt {
		t.Fatalf("after a drag frame = %v,%v %vx%v, want %v,%v %vx%v", x1, y1, w1, h1, x0+80, y0+60, w, hgt)
	}

	// Dragged far past the window's edge the dialog stops at the edge.
	head, _ = tt.AccessByRole(ui.RoleHeading, "Appearance")
	px, py = head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
	tt.Press(ui.Point{X: px, Y: py}, 0)
	tt.MoveTo(ui.Point{X: px + 600, Y: py + 600})
	tt.MoveTo(ui.Point{X: px + 1200, Y: py + 1200})
	tt.Release(ui.Point{X: px + 1200, Y: py + 1200})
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
	tt.Press(ui.Point{X: cx, Y: cy}, 0)
	tt.MoveTo(ui.Point{X: cx + 20, Y: cy + 20})
	tt.MoveTo(ui.Point{X: cx + 40, Y: cy + 40})
	tt.Release(ui.Point{X: cx + 40, Y: cy + 40})
	tt.Frame()
	x1, y1, w1, h1 := h.view.Frame()
	if x1 != x0 || y1 != y0 || w1 != w0+40 || h1 != h0+40 {
		t.Fatalf("after the corner drag frame = %v,%v %vx%v, want %v,%v %vx%v", x1, y1, w1, h1, x0, y0, w0+40, h0+40)
	}

	// Drag the right edge far past the window: it stops at the window.
	ex, ey := x1+w1-3, y1+h1/2
	tt.Press(ui.Point{X: ex, Y: ey}, 0)
	tt.MoveTo(ui.Point{X: ex + 300, Y: ey})
	tt.MoveTo(ui.Point{X: ex + 900, Y: ey})
	tt.Release(ui.Point{X: ex + 900, Y: ey})
	tt.Frame()
	x2, _, w2, _ := h.view.Frame()
	if x2+w2 != 1280 {
		t.Fatalf("right edge at %v, want the window's edge 1280", x2+w2)
	}

	// Drag the right edge far to the left: it stops at the least width.
	rx, ry := x2+w2-3, y1+h1/2
	tt.Press(ui.Point{X: rx, Y: ry}, 0)
	tt.MoveTo(ui.Point{X: rx - 400, Y: ry})
	tt.MoveTo(ui.Point{X: rx - 2000, Y: ry})
	tt.Release(ui.Point{X: rx - 2000, Y: ry})
	tt.Frame()
	x2b, _, w2b, _ := h.view.Frame()
	if w2b != dialogMinWidth || x2b != x2 {
		t.Fatalf("after pulling the right edge in the width is %v at x=%v, want %v anchored at the left edge %v", w2b, x2b, dialogMinWidth, x2)
	}

	// Widen it again to the window's edge so the left edge has room to shrink.
	wx := x2b + w2b - 3
	tt.Press(ui.Point{X: wx, Y: ry}, 0)
	tt.MoveTo(ui.Point{X: wx + 400, Y: ry})
	tt.MoveTo(ui.Point{X: wx + 2000, Y: ry})
	tt.Release(ui.Point{X: wx + 2000, Y: ry})
	tt.Frame()
	x2, _, w2, _ = h.view.Frame()
	if x2+w2 != 1280 {
		t.Fatalf("right edge at %v after widening, want the window's edge 1280", x2+w2)
	}

	// Drag the left edge far to the right: it stops at the least width.
	lx, ly := x2+3, y1+h1/2
	tt.Press(ui.Point{X: lx, Y: ly}, 0)
	tt.MoveTo(ui.Point{X: lx + 400, Y: ly})
	tt.MoveTo(ui.Point{X: lx + 2000, Y: ly})
	tt.Release(ui.Point{X: lx + 2000, Y: ly})
	tt.Frame()
	x3, _, w3, _ := h.view.Frame()
	if w3 != dialogMinWidth || x3+w3 != 1280 {
		t.Fatalf("after shrinking the width is %v at x=%v, want %v anchored at the right edge", w3, x3, dialogMinWidth)
	}
	// The frame the drag stored, not only the one the next build fits, keeps
	// the right edge still.
	if d := h.view.dialog; d.x+d.w != 1280 || d.w != dialogMinWidth {
		t.Fatalf("the left drag stored x=%v w=%v, want the right edge still at 1280 and %v wide", d.x, d.w, dialogMinWidth)
	}

	// Drag the top edge far down: it stops at the least height.
	_, ty, _, th := h.view.Frame()
	tx := x3 + w3/2
	tt.Press(ui.Point{X: tx, Y: ty + 3}, 0)
	tt.MoveTo(ui.Point{X: tx, Y: ty + 200})
	tt.MoveTo(ui.Point{X: tx, Y: ty + 3000})
	tt.Release(ui.Point{X: tx, Y: ty + 3000})
	tt.Frame()
	_, y4, _, h4 := h.view.Frame()
	if h4 != dialogMinHeight || y4+h4 != ty+th {
		t.Fatalf("after shrinking the height is %v at y=%v, want %v anchored at the bottom edge", h4, y4, dialogMinHeight)
	}
	if d := h.view.dialog; d.y+d.h != ty+th || d.h != dialogMinHeight {
		t.Fatalf("the top drag stored y=%v h=%v, want the bottom edge still at %v and %v tall", d.y, d.h, ty+th, dialogMinHeight)
	}
}

func TestDialogKeepsItsPlaceInAShrinkingWindowAndNeverLeavesIt(t *testing.T) {
	h, tt := newDialogTester(t, 1280, 800)
	head, _ := tt.AccessByRole(ui.RoleHeading, "Appearance")
	px, py := head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
	tt.Press(ui.Point{X: px, Y: py}, 0)
	tt.MoveTo(ui.Point{X: px + 100, Y: py + 100})
	tt.MoveTo(ui.Point{X: px + 200, Y: py + 200})
	tt.Release(ui.Point{X: px + 200, Y: py + 200})
	tt.Frame()

	tt.Resize(900, 700)
	x, y, w, hgt := h.view.Frame()
	if x < 0 || y < 0 || x+w > 900 || y+hgt > 700 {
		t.Fatalf("dialog %v,%v %vx%v leaves the 900x700 window", x, y, w, hgt)
	}
}

// titleBarCaptions returns where a title bar's Minimize, Maximize and Close
// buttons sit in a window of the given size, read with no dialog over them.
func titleBarCaptions(t *testing.T, w, h, scale float32) [][2]float32 {
	t.Helper()
	ref := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	ref.titleBar, ref.noDialog = true, true
	tt := newTester(t, ref.build, w, h, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
	var centers [][2]float32
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		btn, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no %s button in the title bar", name)
		}
		centers = append(centers, [2]float32{btn.Bounds.X + btn.Bounds.W/2, btn.Bounds.Y + btn.Bounds.H/2})
	}
	return centers
}

func TestDialogLeavesTheTitleBarWithinOneClickEvenWhenItCannotClose(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		for _, scale := range []float32{1, 1.5} {
			for _, size := range [][2]float32{{1280, 800}, {640, 720}} {
				centers := titleBarCaptions(t, size[0], size[1], scale)
				h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
				h.titleBar = true
				h.blocked.Set(blocked)
				tt := newTester(t, h.build, size[0], size[1], ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
				for _, at := range centers {
					tt.ClickAt(ui.Point{X: at[0], Y: at[1]})
				}
				want := []string{"minimize", "maximize", "close"}
				if !slices.Equal(h.titleClicks, want) {
					t.Errorf("blocked=%t %vx %v: title bar ran %v, want one click each to run %v", blocked, scale, size, h.titleClicks, want)
				}
				if h.closes != 0 {
					t.Errorf("blocked=%t %vx %v: a click on the title bar closed the dialog %d times", blocked, scale, size, h.closes)
				}
				if empty := (ui.Point{X: size[0] / 2, Y: theme.TitleBarHeight * scale / 2}); !tt.DragRegionAt(empty) {
					t.Errorf("blocked=%t %vx %v: the empty title bar no longer drags the window", blocked, scale, size)
				}
			}
		}
	}
}

func TestDialogNeverCoversTheTitleBarWhenPlacedMovedOrResized(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		for _, size := range [][2]float32{{640, 720}, {1280, 800}} {
			h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
			h.titleBar = true
			tt := newTester(t, h.build, size[0], size[1], ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
			inset := theme.TitleBarHeight * scale
			below := func(step string) {
				t.Helper()
				dialog, ok := tt.AccessByRole(ui.RoleDialog, "Settings")
				if !ok {
					t.Fatalf("%vx %v %s: no dialog", scale, size, step)
				}
				_, y, _, fh := h.view.Frame()
				if y < inset-0.5 || dialog.Bounds.Y < inset-0.5 {
					t.Errorf("%vx %v %s: dialog top is %v (frame %v), want at least the title bar's %v", scale, size, step, dialog.Bounds.Y, y, inset)
				}
				if y+fh > size[1]+0.5 {
					t.Errorf("%vx %v %s: dialog bottom is %v, want inside the %v tall window", scale, size, step, y+fh, size[1])
				}
			}
			below("opened")

			head, ok := tt.AccessByRole(ui.RoleHeading, "Appearance")
			if !ok {
				t.Fatalf("%vx %v: no section heading", scale, size)
			}
			px, py := head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
			tt.Press(ui.Point{X: px, Y: py}, 0)
			tt.MoveTo(ui.Point{X: px, Y: py - 200})
			tt.MoveTo(ui.Point{X: px, Y: py - 3000})
			tt.Release(ui.Point{X: px, Y: py - 3000})
			tt.Frame()
			below("dragged up")

			x, y, w, _ := h.view.Frame()
			tx := x + w/2
			tt.Press(ui.Point{X: tx, Y: y + 3}, 0)
			tt.MoveTo(ui.Point{X: tx, Y: y - 200})
			tt.MoveTo(ui.Point{X: tx, Y: y - 3000})
			tt.Release(ui.Point{X: tx, Y: y - 3000})
			tt.Frame()
			below("top edge pulled up")

			// Dragged and resized down past the window, what the drag stored
			// already ends at the window's bottom edge, below the title bar.
			avail := size[1] - inset
			head, _ = tt.AccessByRole(ui.RoleHeading, "Appearance")
			px, py = head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
			tt.Press(ui.Point{X: px, Y: py}, 0)
			tt.MoveTo(ui.Point{X: px, Y: py + 200})
			tt.MoveTo(ui.Point{X: px, Y: py + 3000})
			tt.Release(ui.Point{X: px, Y: py + 3000})
			tt.Frame()
			if d := h.view.dialog; d.y+d.h > avail+0.5 || d.y < 0 {
				t.Errorf("%vx %v: a drag down stored y=%v h=%v, want inside the %v below the title bar", scale, size, d.y, d.h, avail)
			}
			x, y, w, fh := h.view.Frame()
			bx, by := x+w/2, y+fh-3
			tt.Press(ui.Point{X: bx, Y: by}, 0)
			tt.MoveTo(ui.Point{X: bx, Y: by + 200})
			tt.MoveTo(ui.Point{X: bx, Y: by + 3000})
			tt.Release(ui.Point{X: bx, Y: by + 3000})
			tt.Frame()
			if d := h.view.dialog; d.y+d.h > avail+0.5 {
				t.Errorf("%vx %v: pulling the bottom edge down stored y=%v h=%v, want it to end inside %v", scale, size, d.y, d.h, avail)
			}
		}
	}
}

// nestedModalHarness has a closable dialog whose Accounts section can open a
// modal of its own, as the Exchange form does for Autodiscover approval.
func nestedModalHarness(t *testing.T) (*settingsHarness, *ui.Tester, *ui.Signal[bool]) {
	t.Helper()
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	nested := new(ui.Signal[bool])
	h.view.SetAccountsSection(AccountsSection{
		BuildBody: func() {
			ui.Text("Embedded accounts body")
			ui.Dialog(nested, func(ui.Element) { ui.Text("Nested prompt") })
		},
	})
	h.view.State().SetSection(SectionAccounts)
	return h, newTester(t, h.build, 1280, 800), nested
}

func TestNestedModalInTheDialogNeverClosesTheDialogBehindIt(t *testing.T) {
	h, tt, nested := nestedModalHarness(t)
	open := func() {
		t.Helper()
		nested.Set(true)
		tt.Frame()
		if !tt.HasText("Nested prompt") {
			t.Fatalf("the nested modal did not open; texts %q", tt.Texts())
		}
	}

	open()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if nested.Peek() || h.closes != 0 {
		t.Fatalf("Escape left nested=%t closes=%d, want only the inner modal closed", nested.Peek(), h.closes)
	}

	open()
	var prompt ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Name == "Nested prompt" {
			prompt = info
		}
	}
	if prompt.Bounds.W == 0 {
		t.Fatalf("the nested prompt has no bounds; texts %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: prompt.Bounds.X + prompt.Bounds.W/2, Y: prompt.Bounds.Y + prompt.Bounds.H/2})
	tt.Frame()
	if !nested.Peek() || h.closes != 0 {
		t.Fatalf("a click inside the nested modal left nested=%t closes=%d, want it open and Settings open", nested.Peek(), h.closes)
	}

	// A click on the inner modal's own backdrop is the inner modal's to take.
	tt.ClickAt(ui.Point{X: 5, Y: 400})
	tt.Frame()
	if h.closes != 0 {
		t.Fatalf("a click outside the nested modal closed Settings %d times", h.closes)
	}

	nested.Set(false)
	tt.Frame()
	tt.ClickAt(ui.Point{X: 5, Y: 400})
	if h.closes != 1 {
		t.Fatalf("a click on the Settings scrim closed it %d times, want 1", h.closes)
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
	build := func() {
		h.view.State().Install()
		components.Shell(components.ShellSpec{Content: func(func() components.NavigationMode) { ui.Text("Workspace content") }})
		h.view.BuildDialog(DialogSpec{
			CanClose:  components.Fixed(true),
			Shortcuts: []DialogShortcut{{Mods: ui.Cmd, Key: ui.Key1, Run: func() { ran++ }}},
		})
	}
	tt := newTester(t, build, 1280, 800)
	tt.Key(ui.Cmd, ui.Key1)
	if ran != 1 {
		t.Fatalf("shortcut ran %d times over the dialog, want 1", ran)
	}
}
