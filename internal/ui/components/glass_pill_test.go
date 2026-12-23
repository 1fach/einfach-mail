package components

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type pillApp struct {
	disabled bool
	active   bool
	toggle   bool
	clicks   []string
	// onSurface paints the group over a surface other than the content.
	onSurface func(theme.Palette) s.Color
}

func (a *pillApp) view() {
	p := theme.Install(false)
	surface := p.Content
	if a.onSurface != nil {
		surface = a.onSurface(p)
	}
	click := func(id string) func() { return func() { a.clicks = append(a.clicks, id) } }
	// TODO(mygo 1.0): .Background(surface) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(surface), s.Padding(theme.SpaceXL)).Children(func() {
		ui.Row().Key("row").Children(func() {
			GlassPillGroup("reply", "Reply actions",
				GlassPillAction{ID: "reply", Label: "Reply", Icon: icons.Reply, OnClick: click("reply"), Disabled: a.disabled,
					Shortcut: Shortcut{Mods: ui.Ctrl, Key: ui.KeyR}},
				GlassPillAction{ID: "reply-all", Label: "Reply all", Icon: icons.ReplyAll, OnClick: click("reply-all"), Disabled: a.disabled},
				GlassPillAction{ID: "flag", Label: "Flag", Tooltip: "Flag for follow-up", Icon: icons.Flag, OnClick: click("flag"),
					Active: a.active, Toggle: a.toggle},
			)
		})
	})
}

func TestGlassPillGroupIsAToolbarCapsuleOfIconButtons(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &pillApp{}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())

		bar := mustRole(t, tt, ui.RoleToolbar, "Reply actions").Bounds
		if !approx(bar.H, a.scaled(glassPillHeight), 1) {
			t.Errorf("capsule height = %v, want %v", bar.H, a.scaled(glassPillHeight))
		}
		var prevRight float32
		for _, name := range []string{"Reply", "Reply all", "Flag"} {
			b := mustRole(t, tt, ui.RoleButton, name).Bounds
			if !approx(b.W, a.scaled(glassButtonWidth), 1) || !approx(b.H, a.scaled(glassButtonHeight), 1) {
				t.Errorf("%s button = %vx%v, want %vx%v", name, b.W, b.H, a.scaled(glassButtonWidth), a.scaled(glassButtonHeight))
			}
			if b.X < prevRight {
				t.Errorf("%s overlaps the button before it", name)
			}
			if b.X < bar.X || b.X+b.W > bar.X+bar.W {
				t.Errorf("%s sits outside the capsule: %v in %v", name, b, bar)
			}
			if !approx(b.Y+b.H/2, bar.Y+bar.H/2, 1) {
				t.Errorf("%s is not centered in the capsule", name)
			}
			prevRight = b.X + b.W
		}
	})
}

func TestGlassPillFillRimAndShadowFollowThePalette(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &pillApp{}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		bar := mustRole(t, tt, ui.RoleToolbar, "Reply actions").Bounds
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		fill := p.Glass.Pill.Over(p.Content)

		// The padding strip between the rim and the first button.
		assertColor(t, "capsule fill", pixelAt(tt, bar.X+3, bar.Y+bar.H/2), fill)
		// The 1 px rim on the capsule's left edge.
		assertColor(t, "capsule rim", pixelAt(tt, bar.X, bar.Y+bar.H/2), p.Glass.PillRim.Over(fill))
		// Outside the capsule the surface is untouched.
		assertColor(t, "surface beside the capsule", pixelAt(tt, bar.X-6, bar.Y+bar.H/2), p.Content)
		// The soft ambient shadow darkens the surface just under the capsule.
		below := pixelAt(tt, bar.X+bar.W/2, bar.Y+bar.H+2)
		if near(below, p.Content) {
			t.Errorf("no shadow under the capsule: pixel %+v is the plain surface", below)
		}
		if reply.Y <= bar.Y {
			t.Errorf("the first button is not inside the capsule")
		}
	})
}

func TestGlassPillFillIsTranslucentSoItTakesTheSurfaceBehindIt(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		over := map[string]func(theme.Palette) s.Color{
			"content":    func(p theme.Palette) s.Color { return p.Content },
			"navigation": func(p theme.Palette) s.Color { return p.Navigation },
			"window":     func(p theme.Palette) s.Color { return p.Window },
		}
		for name, surface := range over {
			app := &pillApp{onSurface: surface}
			tt := ui.NewTesterWith(app.view, 500, 200, a.options())
			bar := mustRole(t, tt, ui.RoleToolbar, "Reply actions").Bounds
			got := pixelAt(tt, bar.X+3, bar.Y+bar.H/2)
			assertColor(t, "capsule over "+name, got, p.Glass.Pill.Over(surface(p)))
		}
	})
}

func TestGlassPillDividersSplitTheButtons(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &pillApp{}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		all := mustRole(t, tt, ui.RoleButton, "Reply all").Bounds
		flag := mustRole(t, tt, ui.RoleButton, "Flag").Bounds
		fill := p.Glass.Pill.Over(p.Content)
		want := p.HairlineStrong.Over(fill)
		cy := reply.Y + reply.H/2
		for _, gap := range [][2]float32{{reply.X + reply.W, all.X}, {all.X + all.W, flag.X}} {
			found := false
			for x := gap[0] - 1; x <= gap[1]+1; x++ {
				if near(pixelAt(tt, x, cy), want) {
					found = true
				}
			}
			if !found {
				t.Errorf("no hairline between x=%v and x=%v", gap[0], gap[1])
			}
		}
		// No hairline before the first or after the last button.
		for _, x := range []float32{reply.X - 2, flag.X + flag.W + 1} {
			if near(pixelAt(tt, x, cy), want) {
				t.Errorf("a hairline sits at the capsule's end, x=%v", x)
			}
		}
	})
}

func TestGlassPillButtonsKeepTheirContrastOnTheCapsule(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		fill := p.Glass.Pill.Over(p.Content)
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			if got := theme.ContrastRatio(p.TextMuted, fill); got < 4.5 {
				t.Errorf("glyph on the capsule: %.2f:1", got)
			}
			if got := theme.ContrastRatio(p.Text, p.ListHover.Over(fill)); got < 4.5 {
				t.Errorf("hovered glyph: %.2f:1", got)
			}
			if got := theme.ContrastRatio(p.Text, p.Active.Over(fill)); got < 4.5 {
				t.Errorf("pressed glyph: %.2f:1", got)
			}
			if got := theme.ContrastRatio(p.TextAccent, p.ListActive.Over(fill)); got < 4.5 {
				t.Errorf("active glyph: %.2f:1", got)
			}
		})
	}
}

func TestGlassPillButtonsHaveNamesTooltipsAndShortcuts(t *testing.T) {
	app := &pillApp{}
	tt := ui.NewTester(app.view, 500, 200)
	reply := mustRole(t, tt, ui.RoleButton, "Reply")
	if reply.Description != "Reply ("+ui.ShortcutText(ui.Ctrl, ui.KeyR)+")" {
		t.Errorf("Reply tooltip = %q, want the label and its shortcut", reply.Description)
	}
	if reply.KeyShortcuts == "" {
		t.Error("the shortcut is not announced to assistive technology")
	}
	if got := mustRole(t, tt, ui.RoleButton, "Reply all").Description; got != "Reply all" {
		t.Errorf("tooltip defaults to the label, got %q", got)
	}
	if got := mustRole(t, tt, ui.RoleButton, "Flag").Description; got != "Flag for follow-up" {
		t.Errorf("custom tooltip = %q", got)
	}
}

func TestGlassPillClickKeyboardAndShortcutRunTheAction(t *testing.T) {
	app := &pillApp{}
	tt := ui.NewTester(app.view, 500, 200)
	if err := tt.Click("Reply all"); err != nil {
		t.Fatal(err)
	}
	// A toolbar is one Tab stop and Left and Right move among its buttons.
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Key(ui.Ctrl, ui.KeyR)
	if fmt.Sprint(app.clicks) != "[reply-all flag reply]" {
		t.Errorf("clicks = %v, want a pointer click, Enter on the next button and the shortcut", app.clicks)
	}
}

func TestGlassPillDisabledActionIsDimmedAndInert(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &pillApp{disabled: true}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		info := mustRole(t, tt, ui.RoleButton, "Reply all")
		if !info.Disabled {
			t.Fatal("the action is not disabled for assistive technology")
		}
		_ = tt.Click("Reply all")
		tt.Key(ui.Ctrl, ui.KeyR)
		if len(app.clicks) != 0 {
			t.Errorf("a disabled action or its shortcut ran: %v", app.clicks)
		}
	})
}

func TestGlassPillActiveActionShowsAnAccentWash(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &pillApp{active: true}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		flag := mustRole(t, tt, ui.RoleButton, "Flag").Bounds
		fill := p.Glass.Pill.Over(p.Content)
		assertColor(t, "active wash", pixelAt(tt, flag.X+4, flag.Y+flag.H/2), p.ListActive.Over(fill))
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		assertColor(t, "inactive button", pixelAt(tt, reply.X+4, reply.Y+reply.H/2), fill)
	})
}

func TestGlassPillToggleActionReportsItsState(t *testing.T) {
	app := &pillApp{toggle: true}
	tt := ui.NewTester(app.view, 500, 200)
	off := mustRole(t, tt, ui.RoleToggleButton, "Flag")
	if off.Checked {
		t.Error("an inactive toggle reports on")
	}
	app.active = true
	tt.Frame()
	if on := mustRole(t, tt, ui.RoleToggleButton, "Flag"); !on.Checked {
		t.Error("an active toggle reports off")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Reply"); !ok {
		t.Error("a plain action stopped being a button")
	}
}

func TestGlassPillHoverWashesTheButtonUnderThePointer(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &pillApp{}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		all := mustRole(t, tt, ui.RoleButton, "Reply all").Bounds
		tt.Move(center(all))
		tt.Frame()
		fill := p.Glass.Pill.Over(p.Content)
		assertColor(t, "hovered button", pixelAt(tt, all.X+4, all.Y+all.H/2), p.ListHover.Over(fill))
	})
}
