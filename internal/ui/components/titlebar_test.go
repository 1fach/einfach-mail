package components

import (
	"image/color"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type titleBarApp struct {
	spec    TitleBarSpec
	actions []string
}

func newTitleBarApp(maximized bool) *titleBarApp {
	a := &titleBarApp{}
	a.spec = TitleBarSpec{
		ID:         "title",
		Title:      "Mail",
		Maximized:  maximized,
		OnMinimize: func() { a.actions = append(a.actions, "minimize") },
		OnMaximize: func() { a.actions = append(a.actions, "maximize") },
		OnRestore:  func() { a.actions = append(a.actions, "restore") },
		OnClose:    func() { a.actions = append(a.actions, "close") },
	}
	return a
}

func (a *titleBarApp) view() {
	theme.Install(false)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		TitleBar(a.spec)
		ui.Text("Workspace")
	})
}

func TestTitleBarIsAChromeStripWithCaptionButtonsAtTheTopRight(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newTitleBarApp(false)
		tt := ui.NewTesterWith(app.view, 900, 300, a.options())

		bar := mustRole(t, tt, ui.RoleBanner, "Window title bar").Bounds
		if !approx(bar.H, a.scaled(theme.TitleBarHeight), 1) {
			t.Errorf("bar height = %v, want %v", bar.H, a.scaled(theme.TitleBarHeight))
		}
		if bar.X != 0 || bar.Y != 0 || bar.W != 900 {
			t.Errorf("bar bounds = %v, want the full window width at the top", bar)
		}
		assertColor(t, "chrome", pixelAt(tt, 450, bar.H/2), p.Chrome)

		wantWidth := a.scaled(theme.CaptionButtonWidth)
		right := float32(900)
		for _, name := range []string{"Close", "Maximize", "Minimize"} {
			b := mustRole(t, tt, ui.RoleButton, name).Bounds
			if !approx(b.W, wantWidth, 1) || !approx(b.H, bar.H, 1) {
				t.Errorf("%s button = %vx%v, want %vx%v", name, b.W, b.H, wantWidth, bar.H)
			}
			if !approx(b.X+b.W, right, 1) {
				t.Errorf("%s button ends at %v, want %v (buttons packed at the right edge, Minimize first)", name, b.X+b.W, right)
			}
			right = b.X
		}
		title, ok := tt.AccessByRole(ui.RoleText, "Mail")
		if !ok || !approx(title.Bounds.X, theme.SpaceXL-theme.SpaceXS, 1) {
			t.Errorf("title at %v, found %v, want it inset from the left edge", title.Bounds, ok)
		}
	})
}

func TestTitleBarButtonsHaveNamesAndTooltips(t *testing.T) {
	app := newTitleBarApp(false)
	tt := ui.NewTester(app.view, 900, 300)
	for _, name := range []string{"Minimize", "Maximize", "Close"} {
		info := mustRole(t, tt, ui.RoleButton, name)
		if info.Description != name {
			t.Errorf("%s tooltip = %q, want the action name", name, info.Description)
		}
		if info.Disabled || !info.Focusable {
			t.Errorf("%s: disabled=%v focusable=%v, want an enabled focusable button", name, info.Disabled, info.Focusable)
		}
	}
}

func TestTitleBarButtonsRunTheWindowActions(t *testing.T) {
	tests := []struct {
		name      string
		maximized bool
		click     string
		want      string
	}{
		{name: "minimize", click: "Minimize", want: "minimize"},
		{name: "maximize", click: "Maximize", want: "maximize"},
		{name: "close", click: "Close", want: "close"},
		{name: "restore while maximized", maximized: true, click: "Restore", want: "restore"},
		{name: "minimize while maximized", maximized: true, click: "Minimize", want: "minimize"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := newTitleBarApp(tc.maximized)
			tt := ui.NewTester(app.view, 900, 300)
			if err := tt.Click(tc.click); err != nil {
				t.Fatal(err)
			}
			if len(app.actions) != 1 || app.actions[0] != tc.want {
				t.Errorf("actions = %v, want [%s]", app.actions, tc.want)
			}
		})
	}
}

func TestTitleBarMaximizeButtonBecomesRestoreWhileMaximized(t *testing.T) {
	app := newTitleBarApp(false)
	tt := ui.NewTester(app.view, 900, 300)
	if _, ok := tt.Access("Restore"); ok {
		t.Fatal("a restored window offers Restore")
	}
	app.spec.Maximized = true
	tt.Frame()
	if _, ok := tt.Access("Maximize"); ok {
		t.Error("a maximized window still offers Maximize")
	}
	restore := mustRole(t, tt, ui.RoleButton, "Restore")
	if restore.Description != "Restore" {
		t.Errorf("Restore tooltip = %q", restore.Description)
	}
	app.spec.Maximized = false
	tt.Frame()
	if _, ok := tt.Access("Maximize"); !ok {
		t.Error("Maximize did not come back")
	}
}

// glyphPixels returns the pixels of a rectangle of the last frame, left to
// right and top to bottom.
func glyphPixels(tt *ui.Tester, r ui.Rect) []color.RGBA {
	img := tt.Image()
	var out []color.RGBA
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			out = append(out, img.RGBAAt(x, y))
		}
	}
	return out
}

func TestTitleBarMaximizeButtonDrawsTheRestoreGlyphWhileMaximized(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := newTitleBarApp(false)
		tt := ui.NewTesterWith(app.view, 900, 300, a.options())
		button := mustRole(t, tt, ui.RoleButton, "Maximize").Bounds
		maximize := glyphPixels(tt, button)

		app.spec.Maximized = true
		tt.Frame()
		restore := glyphPixels(tt, mustRole(t, tt, ui.RoleButton, "Restore").Bounds)
		if slices.Equal(maximize, restore) {
			t.Error("a maximized window draws the same glyph as a restored one, want the Restore glyph")
		}

		app.spec.Maximized = false
		tt.Frame()
		if !slices.Equal(maximize, glyphPixels(tt, button)) {
			t.Error("restoring the window did not bring the Maximize glyph back")
		}
	})
}

func TestTitleBarCloseAloneTurnsRedOnHover(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newTitleBarApp(false)
		tt := ui.NewTesterWith(app.view, 900, 300, a.options())

		closeBtn := mustRole(t, tt, ui.RoleButton, "Close").Bounds
		minimize := mustRole(t, tt, ui.RoleButton, "Minimize").Bounds
		cornerOf := func(r ui.Rect) (x, y float32) { return r.X + 3, r.Y + 3 }

		x, y := cornerOf(closeBtn)
		assertColor(t, "close at rest", pixelAt(tt, x, y), p.Chrome)

		tt.Move(center(closeBtn))
		tt.Frame()
		assertColor(t, "close on hover", pixelAt(tt, x, y), p.CaptionClose)

		tt.Move(center(minimize))
		tt.Frame()
		mx, my := cornerOf(minimize)
		assertColor(t, "minimize on hover is a neutral wash", pixelAt(tt, mx, my), p.Active.Over(p.Chrome))
		assertColor(t, "close after the pointer left", pixelAt(tt, x, y), p.Chrome)
	})
}

func TestTitleBarCloseGlyphIsWhiteOnTheRedHover(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := newTitleBarApp(false)
		tt := ui.NewTesterWith(app.view, 900, 300, a.options())
		closeBtn := mustRole(t, tt, ui.RoleButton, "Close").Bounds
		tt.Move(center(closeBtn))
		tt.Frame()
		if got := lighterPixels(tt, closeBtn, p.CaptionClose); got == 0 {
			t.Error("the close glyph draws no lighter pixel on the red hover")
		}
	})
}

func TestTitleBarIsReachableByKeyboardInOrder(t *testing.T) {
	app := newTitleBarApp(false)
	tt := ui.NewTester(app.view, 900, 300)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Minimize") {
		t.Fatalf("first Tab should reach Minimize")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Maximize") {
		t.Fatalf("second Tab should reach Maximize")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Close") {
		t.Fatalf("third Tab should reach Close")
	}
	tt.Key(0, ui.KeySpace)
	if len(app.actions) != 2 || app.actions[0] != "maximize" || app.actions[1] != "close" {
		t.Errorf("actions = %v, want [maximize close]", app.actions)
	}
}

func TestTitleBarLeadingControlSitsBeforeTheTitleAndRuns(t *testing.T) {
	var toggled int
	view := func() {
		theme.Install(false)
		TitleBar(TitleBarSpec{
			ID:    "title",
			Title: "Mail",
			Leading: func() {
				GlassIconButton(GlassPillAction{ID: "toggle", Label: "Hide sidebar", Icon: testIcon, OnClick: func() { toggled++ }})
			},
		})
	}
	tt := ui.NewTester(view, 900, 300)
	toggle := mustRole(t, tt, ui.RoleButton, "Hide sidebar").Bounds
	title, ok := tt.Find("Mail")
	if !ok || title.X < toggle.X+toggle.W {
		t.Fatalf("title at %v, toggle at %v: want the title after the leading control", title, toggle)
	}
	if err := tt.Click("Hide sidebar"); err != nil || toggled != 1 {
		t.Fatalf("click leading control: err=%v, ran %d times", err, toggled)
	}
}
