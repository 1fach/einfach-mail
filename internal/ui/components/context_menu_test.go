package components

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type menuApp struct {
	chosen []string
}

func (a *menuApp) build(m *ui.Menu) {
	// TODO(mygo 1.0): this handler changes a.chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	m.Item("Archive").OnClick(func() {
		a.chosen = append(a.chosen, "archive")
	})
	m.Item("Delete").Danger().OnClick(func() {
		a.chosen = append(a.chosen, "delete")
	})
	m.Item("Move").Disabled(true)
}

func (a *menuApp) view() {
	theme.Install(false)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL), s.Gap(theme.SpaceL)).Children(func() {
		row := ui.Row().Key("row").Label("Message row").Style(s.Padding(theme.SpaceM))
		row.PopoverMenu(a.build, GlassMenuOptions())
		row.Children(func() { ui.Text("Quarterly planning") })
		more := ui.ButtonBase().Key("more").Label("More").Style(s.Padding(theme.SpaceS))
		more.PopoverMenuButton(a.build, GlassMenuButtonOptions())
		more.Children(func() { ui.Text("More") })
	})
}

// openMenu opens the menu of the row or of the More button and returns its
// panel.
func openMenu(t *testing.T, tt *ui.Tester, viaButton bool) ui.AccessInfo {
	t.Helper()
	if viaButton {
		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
	} else if err := tt.RightClick("Message row"); err != nil {
		t.Fatal(err)
	}
	return mustRole(t, tt, ui.RoleMenu, "")
}

func TestGlassMenusAreFrostedRoundedPanelsWithRowsOfTheMenuHeight(t *testing.T) {
	for _, viaButton := range []bool{false, true} {
		forEachAppearance(t, func(t *testing.T, a appearance) {
			p := a.palette()
			app := &menuApp{}
			tt := ui.NewTesterWith(app.view, 700, 500, a.options())
			panel := openMenu(t, tt, viaButton).Bounds

			if panel.W < a.scaled(theme.MenuWidth)-1 {
				t.Errorf("panel is %v wide, want at least %v", panel.W, a.scaled(theme.MenuWidth))
			}
			assertColor(t, "frosted fill", pixelAt(tt, panel.X+panel.W-3, panel.Y+panel.H/2), p.Glass.Menu.Over(p.Content))
			// The rim hairline follows the corner. Under a 12 px radius it crosses the
			// second row of pixels at x=7; under 8 px that pixel is plain fill. In
			// light mode the rim, fill and surface are all near white, so only dark can
			// tell.
			if a.dark && near(pixelAt(tt, panel.X+7, panel.Y+1), p.Glass.Menu.Over(p.Content)) {
				t.Error("the panel's corner is not rounded by 12 px")
			}
			item := mustRole(t, tt, ui.RoleMenuItem, "Archive").Bounds
			if item.H < a.scaled(theme.MenuRowHeight)-1 {
				t.Errorf("row height %v, want at least %v", item.H, a.scaled(theme.MenuRowHeight))
			}
		})
	}
}

func TestGlassMenuChoosesItemsByPointerAndKeyboardAndSkipsDisabledOnes(t *testing.T) {
	for _, viaButton := range []bool{false, true} {
		t.Run(fmt.Sprintf("button=%v", viaButton), func(t *testing.T) {
			app := &menuApp{}
			tt := ui.NewTester(app.view, 700, 500)
			openMenu(t, tt, viaButton)
			if !mustRole(t, tt, ui.RoleMenuItem, "Move").Disabled {
				t.Error("Move is not disabled for assistive technology")
			}
			if err := tt.ChooseMenuItem("Archive"); err != nil {
				t.Fatal(err)
			}
			openMenu(t, tt, viaButton)
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyEnter)
			if fmt.Sprint(app.chosen) != "[archive delete]" {
				t.Errorf("chosen = %v, want a pointer choice and then a keyboard choice", app.chosen)
			}
		})
	}
}

func TestGlassMenuTextKeepsItsContrastOnTheFrostedPanel(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		fill := p.Glass.Menu.Over(p.Content)
		if got := theme.ContrastRatio(p.Text, fill); got < 4.5 {
			t.Errorf("dark=%v: item text %.2f:1", dark, got)
		}
		if got := theme.ContrastRatio(p.Danger.Base, fill); got < 3 {
			t.Errorf("dark=%v: danger item %.2f:1", dark, got)
		}
	}
}
