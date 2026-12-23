package settings

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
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
	// The frame the drag stored, not only the one the next build fits, keeps
	// the right edge still.
	if d := h.view.dialog; d.x+d.w != 1280 || d.w != dialogMinWidth {
		t.Fatalf("the left drag stored x=%v w=%v, want the right edge still at 1280 and %v wide", d.x, d.w, dialogMinWidth)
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
	if d := h.view.dialog; d.y+d.h != ty+th || d.h != dialogMinHeight {
		t.Fatalf("the top drag stored y=%v h=%v, want the bottom edge still at %v and %v tall", d.y, d.h, ty+th, dialogMinHeight)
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

// titleBarCaptions returns where a title bar's Minimize, Maximize and Close
// buttons sit in a window of the given size, read with no dialog over them.
func titleBarCaptions(t *testing.T, w, h int, scale float32) [][2]float32 {
	t.Helper()
	ref := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	ref.titleBar, ref.noDialog = true, true
	tt := ui.NewTesterWith(ref.build, w, h, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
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
			for _, size := range [][2]int{{1280, 800}, {640, 720}} {
				centers := titleBarCaptions(t, size[0], size[1], scale)
				h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
				h.titleBar, h.blocked = true, blocked
				tt := ui.NewTesterWith(h.build, size[0], size[1], ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
				for _, at := range centers {
					tt.ClickAt(at[0], at[1])
				}
				want := []string{"minimize", "maximize", "close"}
				if !slices.Equal(h.titleClicks, want) {
					t.Errorf("blocked=%t %vx %v: title bar ran %v, want one click each to run %v", blocked, scale, size, h.titleClicks, want)
				}
				if h.closes != 0 {
					t.Errorf("blocked=%t %vx %v: a click on the title bar closed the dialog %d times", blocked, scale, size, h.closes)
				}
			}
		}
	}
}

func TestDialogNeverCoversTheTitleBarWhenPlacedMovedOrResized(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		for _, size := range [][2]int{{640, 720}, {1280, 800}} {
			h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
			h.titleBar = true
			tt := ui.NewTesterWith(h.build, size[0], size[1], ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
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
				if y+fh > float32(size[1])+0.5 {
					t.Errorf("%vx %v %s: dialog bottom is %v, want inside the %v tall window", scale, size, step, y+fh, size[1])
				}
			}
			below("opened")

			head, ok := tt.AccessByRole(ui.RoleHeading, "Appearance")
			if !ok {
				t.Fatalf("%vx %v: no section heading", scale, size)
			}
			px, py := head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
			tt.Press(px, py)
			tt.Move(px, py-200)
			tt.Move(px, py-3000)
			tt.Release(px, py-3000)
			tt.Frame()
			below("dragged up")

			x, y, w, _ := h.view.Frame()
			tx := x + w/2
			tt.Press(tx, y+3)
			tt.Move(tx, y-200)
			tt.Move(tx, y-3000)
			tt.Release(tx, y-3000)
			tt.Frame()
			below("top edge pulled up")

			// Dragged and resized down past the window, what the drag stored
			// already ends at the window's bottom edge, below the title bar.
			avail := float32(size[1]) - inset
			head, _ = tt.AccessByRole(ui.RoleHeading, "Appearance")
			px, py = head.Bounds.X+head.Bounds.W/2, head.Bounds.Y+head.Bounds.H/2
			tt.Press(px, py)
			tt.Move(px, py+200)
			tt.Move(px, py+3000)
			tt.Release(px, py+3000)
			tt.Frame()
			if d := h.view.dialog; d.y+d.h > avail+0.5 || d.y < 0 {
				t.Errorf("%vx %v: a drag down stored y=%v h=%v, want inside the %v below the title bar", scale, size, d.y, d.h, avail)
			}
			x, y, w, fh := h.view.Frame()
			bx, by := x+w/2, y+fh-3
			tt.Press(bx, by)
			tt.Move(bx, by+200)
			tt.Move(bx, by+3000)
			tt.Release(bx, by+3000)
			tt.Frame()
			if d := h.view.dialog; d.y+d.h > avail+0.5 {
				t.Errorf("%vx %v: pulling the bottom edge down stored y=%v h=%v, want it to end inside %v", scale, size, d.y, d.h, avail)
			}
		}
	}
}

// nestedModalHarness has a closable dialog whose Accounts section can open a
// modal of its own, as the Exchange form does for Autodiscover approval.
func nestedModalHarness(t *testing.T) (*settingsHarness, *ui.Tester, *bool) {
	t.Helper()
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	nested := new(bool)
	h.view.SetAccountsSection(AccountsSection{
		BuildBody: func() {
			ui.Text("Embedded accounts body")
			if !*nested {
				return
			}
			open := true
			// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
			modal := ui.Modal(&open, func() {
				ui.Text("Nested prompt")
			}).Key("nested-modal")

			// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
			if modal.Dismissed() || !open {
				*nested = false
			}
		},
	})
	h.view.State().SetSection(SectionAccounts)
	return h, ui.NewTester(h.build, 1280, 800), nested
}

func TestNestedModalInTheDialogNeverClosesTheDialogBehindIt(t *testing.T) {
	h, tt, nested := nestedModalHarness(t)
	open := func() {
		t.Helper()
		*nested = true
		tt.Frame()
		if !tt.HasText("Nested prompt") {
			t.Fatalf("the nested modal did not open; texts %q", tt.Texts())
		}
	}

	open()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if *nested || h.closes != 0 {
		t.Fatalf("Escape left nested=%t closes=%d, want only the inner modal closed", *nested, h.closes)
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
	tt.ClickAt(prompt.Bounds.X+prompt.Bounds.W/2, prompt.Bounds.Y+prompt.Bounds.H/2)
	tt.Frame()
	if !*nested || h.closes != 0 {
		t.Fatalf("a click inside the nested modal left nested=%t closes=%d, want it open and Settings open", *nested, h.closes)
	}

	// A click on the inner modal's own backdrop is the inner modal's to take.
	tt.ClickAt(5, 400)
	tt.Frame()
	if h.closes != 0 {
		t.Fatalf("a click outside the nested modal closed Settings %d times", h.closes)
	}

	*nested = false
	tt.Frame()
	tt.ClickAt(5, 400)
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
		h.view.State().Apply()
		components.Shell(components.ShellSpec{Content: func(components.NavigationMode) { ui.Text("Workspace content") }})
		h.view.BuildDialog(DialogSpec{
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
