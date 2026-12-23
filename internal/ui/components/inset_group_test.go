package components

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type insetApp struct {
	elevated  bool
	longTitle bool
	hideFirst bool
	toggles   int
}

func (a *insetApp) view() {
	p := theme.Install(false)
	title := "Show notifications"
	if a.longTitle {
		title = strings.Repeat("Show a desktop notification for every message ", 3)
	}
	// TODO(mygo 1.0): .Background(p.Window) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Window), s.Padding(theme.SpaceXL)).Children(func() {
		rows := []InsetRow{
			{ID: "notify", Build: func() {
				PreferenceRow(PreferenceRowSpec{
					ID: "notify", Title: title, Description: "Alerts use your desktop settings",
					Leading:  func() { ui.Box().Key("swatch").Style(s.Width(20), s.Height(20)) },
					Trailing: func() { ui.Button("Toggle").Key("toggle").OnClick(func() { a.toggles++ }) },
				})
			}},
			{ID: "sound", Build: func() {
				PreferenceRow(PreferenceRowSpec{
					ID: "sound", Title: "Play a sound",
					Trailing: func() { ui.Button("Pick sound").Key("pick") },
				})
			}},
			{ID: "badge", Build: func() { PreferenceRow(PreferenceRowSpec{ID: "badge", Title: "Show a badge"}) }},
		}
		if a.hideFirst {
			rows = rows[1:]
		}
		InsetGroup(InsetGroupSpec{ID: "group", Label: "Notifications", Elevated: a.elevated, Rows: rows})
	})
}

func TestInsetGroupDrawsRoundedCardWithHairlineBorderOnTheRightSurface(t *testing.T) {
	for _, elevated := range []bool{false, true} {
		forEachAppearance(t, func(t *testing.T, a appearance) {
			p := a.palette()
			surface := p.Card
			if elevated {
				surface = p.Elevated
			}
			app := &insetApp{elevated: elevated}
			tt := ui.NewTesterWith(app.view, 600, 400, a.options())
			g := mustRole(t, tt, ui.RoleGroup, "Notifications").Bounds

			assertColor(t, "card surface", pixelAt(tt, g.X+g.W/2, g.Y+g.H-6), surface)
			assertColor(t, "border", pixelAt(tt, g.X+g.W/2, g.Y), p.Divider.Over(surface))
			// A 12 px radius leaves the corner pixel to the surface behind.
			assertColor(t, "rounded corner", pixelAt(tt, g.X+1, g.Y+1), p.Window)
		})
	}
}

func TestInsetGroupSplitsRowsWithHairlinesButNotAtTheEnds(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &insetApp{}
		tt := ui.NewTesterWith(app.view, 600, 400, a.options())
		g := mustRole(t, tt, ui.RoleGroup, "Notifications").Bounds
		x := g.X + g.W/2
		rowLines := 0
		for y := g.Y + 2; y < g.Y+g.H-2; y++ {
			if near(pixelAt(tt, x, y), p.Divider.Over(p.Card)) {
				rowLines++
			}
		}
		if rowLines != 2 {
			t.Errorf("%d hairlines inside a group of three rows, want 2", rowLines)
		}
		assertColor(t, "no hairline before the first row", pixelAt(tt, x, g.Y+1), p.Card)
	})
}

func TestInsetGroupKeepsTheFocusOfARowWhenARowBeforeItGoesAway(t *testing.T) {
	app := &insetApp{}
	tt := ui.NewTester(app.view, 600, 400)
	if err := tt.Click("Pick sound"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("Pick sound") {
		t.Fatal("a click should focus the control")
	}
	app.hideFirst = true
	tt.Frame()
	if !tt.Focused("Pick sound") {
		t.Error("removing the first row moved the focus off the control of the row after it")
	}
}

func TestPreferenceRowPlacesLeadingTextAndTrailingControl(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &insetApp{}
		tt := ui.NewTesterWith(app.view, 600, 400, a.options())
		g := mustRole(t, tt, ui.RoleGroup, "Notifications").Bounds
		title, _ := tt.Find("Show notifications")
		desc, _ := tt.Find("Alerts use your desktop settings")
		toggle := mustRole(t, tt, ui.RoleButton, "Toggle").Bounds

		if desc.Y < title.Y+title.H-1 {
			t.Errorf("description %v is not under the title %v", desc, title)
		}
		if got := g.X + g.W - 1 - (toggle.X + toggle.W); !approx(got, theme.SpaceL, 1) {
			t.Errorf("trailing control ends %v px from the card's edge, want %v", got, theme.SpaceL)
		}
		mid := title.Y + (desc.Y+desc.H-title.Y)/2
		if !approx(toggle.Y+toggle.H/2, mid, 2) {
			t.Errorf("trailing control is centered at %v, the text block at %v", toggle.Y+toggle.H/2, mid)
		}
		if toggle.X < title.X+title.W {
			t.Errorf("trailing control %v overlaps the title %v", toggle, title)
		}
	})
}

func TestPreferenceRowWrapsALongTitleInsteadOfPushingTheControlOut(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &insetApp{longTitle: true}
		tt := ui.NewTesterWith(app.view, 600, 600, a.options())
		g := mustRole(t, tt, ui.RoleGroup, "Notifications").Bounds
		toggle := mustRole(t, tt, ui.RoleButton, "Toggle").Bounds
		if toggle.X+toggle.W > g.X+g.W {
			t.Errorf("control %v leaves the card %v", toggle, g)
		}
		if err := tt.Click("Toggle"); err != nil || app.toggles != 1 {
			t.Errorf("click on the control: err %v toggles %d", err, app.toggles)
		}
	})
}
