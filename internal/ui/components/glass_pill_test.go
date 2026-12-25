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
	revision
	disabled  bool
	active    bool
	toggle    bool
	clicks    []string
	onSurface func(theme.Palette) s.Color
}

func (a *pillApp) view() {
	p := theme.Of()
	surface := p.Content
	if a.onSurface != nil {
		surface = a.onSurface(p)
	}
	click := func(id string) func() { return func() { a.clicks = append(a.clicks, id) } }
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(surface), s.Padding(theme.SpaceXL)).Children(func() {
		ui.Row().Key("row").Children(func() {
			GlassPillGroup("reply", "Reply actions", following(&a.revision, func() []GlassPillAction {
				return []GlassPillAction{{ID: "reply", Label: "Reply", Icon: icons.Reply, OnClick: click("reply"), Disabled: a.disabled,
					Shortcut: Shortcut{Mods: ui.Ctrl, Key: ui.KeyR}},
					{ID: "reply-all", Label: "Reply all", Icon: icons.ReplyAll, OnClick: click("reply-all"), Disabled: a.disabled},
					{ID: "flag", Label: "Flag", Tooltip: "Flag for follow-up", Icon: icons.Flag, OnClick: click("flag"),
						Active: a.active, Toggle: a.toggle}}
			}))
		})
	})
}

func TestGlassPillGroupIsAToolbarCapsuleOfIconButtons(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &pillApp{}
		tt := newTester(t, app.view, 500, 200, a.options())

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
		tt := newTester(t, app.view, 500, 200, a.options())
		bar := mustRole(t, tt, ui.RoleToolbar, "Reply actions").Bounds
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		fill := p.Glass.Pill.Over(p.Content)

		assertColor(t, "capsule fill", pixelAt(tt, bar.X+3, bar.Y+bar.H/2), fill)
		assertColor(t, "capsule rim", pixelAt(tt, bar.X, bar.Y+bar.H/2), p.Glass.PillRim.Over(fill))
		assertColor(t, "surface beside the capsule", pixelAt(tt, bar.X-6, bar.Y+bar.H/2), p.Content)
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
			tt := newTester(t, app.view, 500, 200, a.options())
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
		tt := newTester(t, app.view, 500, 200, a.options())
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		all := mustRole(t, tt, ui.RoleButton, "Reply all").Bounds
		flag := mustRole(t, tt, ui.RoleButton, "Flag").Bounds
		fill := p.Glass.Pill.Over(p.Content)
		want := p.HairlineStrong.Over(fill)
		cy := reply.Y + reply.H/2
		img := tt.Image()
		for _, gap := range [][2]float32{{reply.X + reply.W, all.X}, {all.X + all.W, flag.X}} {
			found := false
			for x := gap[0] - 1; x <= gap[1]+1; x++ {
				if near(pixelIn(img, x, cy), want) {
					found = true
				}
			}
			if !found {
				t.Errorf("no hairline between x=%v and x=%v", gap[0], gap[1])
			}
		}
		for _, x := range []float32{reply.X - 2, flag.X + flag.W + 1} {
			if near(pixelIn(img, x, cy), want) {
				t.Errorf("a hairline sits at the capsule's end, x=%v", x)
			}
		}
	})
}

func TestGlassPillButtonsKeepTheirContrastOnTheCapsule(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		name := "light"
		if dark {
			name = "dark"
		}
		for surface, base := range map[string]s.Color{"content": p.Content, "card, opaque": p.Card} {
			fill := p.Glass.Pill.Over(base)
			t.Run(name+"/"+surface, func(t *testing.T) { checkPillContrast(t, p, fill) })
		}
	}
}

func checkPillContrast(t *testing.T, p theme.Palette, fill s.Color) {
	t.Helper()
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
}

func TestGlassPillButtonsHaveNamesTooltipsAndShortcuts(t *testing.T) {
	app := &pillApp{}
	tt := newTester(t, app.view, 500, 200)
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
	tt := newTester(t, app.view, 500, 200)
	if err := tt.Click("Reply all"); err != nil {
		t.Fatal(err)
	}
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
		tt := newTester(t, app.view, 500, 200, a.options())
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
		tt := newTester(t, app.view, 500, 200, a.options())
		flag := mustRole(t, tt, ui.RoleButton, "Flag").Bounds
		fill := p.Glass.Pill.Over(p.Content)
		assertColor(t, "active wash", pixelAt(tt, flag.X+4, flag.Y+flag.H/2), p.ListActive.Over(fill))
		reply := mustRole(t, tt, ui.RoleButton, "Reply").Bounds
		assertColor(t, "inactive button", pixelAt(tt, reply.X+4, reply.Y+reply.H/2), fill)
	})
}

func TestGlassPillToggleActionReportsItsState(t *testing.T) {
	app := &pillApp{toggle: true}
	tt := newTester(t, app.view, 500, 200)
	off := mustRole(t, tt, ui.RoleToggleButton, "Flag")
	if off.Checked {
		t.Error("an inactive toggle reports on")
	}
	app.active = true
	app.commit(tt)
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
		tt := newTester(t, app.view, 500, 200, a.options())
		all := mustRole(t, tt, ui.RoleButton, "Reply all").Bounds
		tt.MoveTo(center(all))
		tt.Frame()
		fill := p.Glass.Pill.Over(p.Content)
		assertColor(t, "hovered button", pixelAt(tt, all.X+4, all.Y+all.H/2), p.ListHover.Over(fill))
	})
}

type pillState struct {
	revision
	actions []GlassPillAction
}

func (a *pillState) view() {
	ui.Row().Style(s.Padding(theme.SpaceXL)).Children(func() {
		GlassPillGroup("group", "Message actions", following(&a.revision, func() []GlassPillAction { return a.actions }))
	})
}

func TestGlassPillButtonRunsTheActionOfTheCurrentState(t *testing.T) {
	var ran []string
	run := func(what string) func() { return func() { ran = append(ran, what) } }
	shortcut := Shortcut{Mods: ui.Ctrl, Key: ui.KeyD}
	app := &pillState{actions: []GlassPillAction{{ID: "delete", Label: "Delete", Icon: testIcon, Shortcut: shortcut, OnClick: run("first message")}}}
	tt := newTester(t, app.view, 500, 200)
	app.actions = []GlassPillAction{{ID: "delete", Label: "Delete", Icon: testIcon, Shortcut: shortcut, OnClick: run("second message")}}
	app.commit(tt)
	if err := tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Ctrl, ui.KeyD)
	if fmt.Sprint(ran) != "[second message second message]" {
		t.Errorf("ran %q, want the click and the shortcut to act on the message shown now", ran)
	}
}

func TestGlassPillKeepsTheFocusOfAButtonWhileTheActionsChange(t *testing.T) {
	reply := GlassPillAction{ID: "reply", Label: "Reply", Icon: testIcon}
	flag := GlassPillAction{ID: "flag", Label: "Flag", Icon: testIcon}
	app := &pillState{actions: []GlassPillAction{reply, flag}}
	tt := newTester(t, app.view, 500, 200)
	if err := tt.Click("Flag"); err != nil {
		t.Fatal(err)
	}
	flag.Label, flag.Active = "Clear flag", true
	app.actions = []GlassPillAction{flag}
	app.commit(tt)
	if !tt.Focused("Clear flag") {
		t.Error("the button lost the focus as its label changed and the button before it went")
	}
	bar, button := mustRole(t, tt, ui.RoleToolbar, "Message actions").Bounds, mustRole(t, tt, ui.RoleButton, "Clear flag").Bounds
	if got := button.X - bar.X; !approx(got, glassPillPadding+1, 0.5) {
		t.Errorf("the first button starts %v px into the capsule, want no hairline left before it", got)
	}
}

func TestGlassPillGroupWithoutActionsIsHidden(t *testing.T) {
	app := &pillState{}
	tt := newTester(t, app.view, 500, 200)
	if _, ok := tt.AccessByRole(ui.RoleToolbar, "Message actions"); ok {
		t.Error("an empty capsule is shown")
	}
	app.actions = []GlassPillAction{{ID: "reply", Label: "Reply", Icon: testIcon}}
	app.commit(tt)
	mustRole(t, tt, ui.RoleToolbar, "Message actions")
}

func TestGlassPillShortcutIsLeftToOthersWhileTheActionIsDisabled(t *testing.T) {
	ran, taken := 0, 0
	disabled := ui.NewSignal(true)
	view := func() {
		ui.Shortcut(ui.Ctrl, ui.KeyR, func() { taken++ })
		GlassPillGroup("group", "Actions", func() []GlassPillAction {
			return []GlassPillAction{{ID: "reply", Label: "Reply", Icon: testIcon, Disabled: disabled.Get(),
				Shortcut: Shortcut{Mods: ui.Ctrl, Key: ui.KeyR}, OnClick: func() { ran++ }}}
		})
	}
	tt := newTester(t, view, 500, 200)
	tt.Key(ui.Ctrl, ui.KeyR)
	if ran != 0 || taken != 1 {
		t.Errorf("while disabled the action ran %d times and the window's own shortcut %d, want 0 and 1", ran, taken)
	}
	disabled.Set(false)
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyR)
	if ran != 1 {
		t.Errorf("the shortcut ran %d times after the action was enabled, want 1", ran)
	}
}

func TestGlassPillTextActionsShowTextAndAStaticOneIsNotAButton(t *testing.T) {
	var clicks []string
	tt := newTester(t, func() {
		ui.Row().Children(func() {
			GlassPillGroupWith("pager", "Attachments", GlassPillOptions{Plain: true}, func() []GlassPillAction {
				return []GlassPillAction{
					{ID: "fit", Label: "Fit to window", Text: "Fit", OnClick: func() { clicks = append(clicks, "fit") }},
					{ID: "position", Text: "1 / 3", Static: true},
				}
			})
		})
	}, 400, 120)

	if !tt.HasText("Fit") || !tt.HasText("1 / 3") {
		t.Fatalf("texts = %q", tt.Texts())
	}
	if err := tt.Click("Fit to window"); err != nil {
		t.Fatal(err)
	}
	if len(clicks) != 1 {
		t.Fatalf("clicks = %v, want the text button to click once", clicks)
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "1 / 3"); ok {
		t.Fatal("a static label is a button")
	}
}

// An opaque pill hides what is under it: its fill is the same over any surface.
func TestOpaqueGlassPillIsTheSameOverAnySurface(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		for name, surface := range map[string]func(theme.Palette) s.Color{
			"accent": func(p theme.Palette) s.Color { return p.Primary }, "danger": func(p theme.Palette) s.Color { return p.Danger.Base },
		} {
			tt := newTester(t, func() {
				pal := theme.Of()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(surface(pal)), s.Padding(theme.SpaceXL)).Children(func() {
					GlassPillGroupWith("opaque", "Format", GlassPillOptions{Compact: true, Opaque: true}, func() []GlassPillAction {
						return []GlassPillAction{{ID: "bold", Label: "Bold", Icon: icons.Reply}}
					})
				})
			}, 300, 120, a.options())
			bar := mustRole(t, tt, ui.RoleToolbar, "Format").Bounds
			assertColor(t, name+" capsule fill", pixelAt(tt, bar.X+3, bar.Y+bar.H/2), p.Glass.Pill.Over(p.Card))
		}
	})
}

// A pill without rules between its actions still sets groups apart where an
// action asks for a rule before it.
func TestGlassPillDividerBeforeSetsGroupsApart(t *testing.T) {
	tt := newTester(t, func() {
		ui.Column().Children(func() {
			GlassPillGroupWith("grouped", "Groups", GlassPillOptions{NoDividers: true, Compact: true}, func() []GlassPillAction {
				return []GlassPillAction{
					{ID: "a", Label: "A", Icon: icons.Reply},
					{ID: "b", Label: "B", Icon: icons.Reply},
					{ID: "c", Label: "C", Icon: icons.Reply, DividerBefore: true},
				}
			})
			GlassPillGroupWith("plain", "Plain", GlassPillOptions{NoDividers: true, Compact: true}, func() []GlassPillAction {
				return []GlassPillAction{{ID: "x", Label: "X", Icon: icons.Reply}, {ID: "y", Label: "Y", Icon: icons.Reply}}
			})
		})
	}, 400, 200)
	gap := func(left, right string) float32 {
		l, r := mustRole(t, tt, ui.RoleButton, left).Bounds, mustRole(t, tt, ui.RoleButton, right).Bounds
		return r.X - (l.X + l.W)
	}
	if apart, joined := gap("B", "C"), gap("A", "B"); apart <= joined+1 {
		t.Errorf("the gap before a divider is %v, want more than the %v between neighbors", apart, joined)
	}
	if got, want := gap("X", "Y"), gap("A", "B"); got != want {
		t.Errorf("a pill with no divider asked for has gap %v, want %v", got, want)
	}
}
