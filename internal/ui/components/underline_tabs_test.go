package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type tabsApp struct {
	selected     int
	unreadOther  bool
	described    string
	disableThird bool
	changes      int
}

func (a *tabsApp) view() {
	theme.Install(false)
	tabs := []UnderlineTab{
		{Label: "Focused"},
		{Label: "Other", HasUnread: a.unreadOther, Description: a.described},
		{Label: "Archived", Disabled: a.disableThird},
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
		list := UnderlineTabs(UnderlineTabsSpec{ID: "filter", Label: "Message filter", Selected: &a.selected, Tabs: tabs})
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if list.Changed() {
			a.changes++
		}
		ui.Button("After").Key("after")
	})
}

func tab(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	return mustRole(t, tt, ui.RoleTab, name)
}

func TestUnderlineTabsIsATabListOfTabsWithTheChosenOneSelected(t *testing.T) {
	app := &tabsApp{selected: 1}
	tt := ui.NewTester(app.view, 500, 200)
	mustRole(t, tt, ui.RoleTabList, "Message filter")
	for i, name := range []string{"Focused", "Other", "Archived"} {
		if got := tab(t, tt, name).Selected; got != (i == 1) {
			t.Errorf("%s selected = %v, want %v", name, got, i == 1)
		}
	}
}

func TestUnderlineTabsDrawTheAccentBarUnderTheChosenTabOnly(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &tabsApp{selected: 0}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		focused, other := tab(t, tt, "Focused").Bounds, tab(t, tt, "Other").Bounds
		if !approx(focused.H, a.scaled(theme.ControlHeight), 1) {
			t.Errorf("tab height = %v, want %v", focused.H, a.scaled(theme.ControlHeight))
		}

		bottom := func(b ui.Rect) (x, y float32) { return b.X + b.W/2, b.Y + b.H - 2 }
		x, y := bottom(focused)
		assertColor(t, "bar under the chosen tab", pixelAt(tt, x, y), p.Primary)
		ox, oy := bottom(other)
		assertColor(t, "no bar under an unchosen tab", pixelAt(tt, ox, oy), p.Content)

		// The bar is a 3 px strip along the tab's bottom edge.
		bar := 0
		for dy := float32(0); dy < 8; dy++ {
			if near(pixelAt(tt, x, focused.Y+focused.H-1-dy), p.Primary) {
				bar++
			}
		}
		if bar != int(underlineBarHeight) {
			t.Errorf("accent bar is %d px thick, want %v", bar, underlineBarHeight)
		}

		if err := tt.Click("Other"); err != nil {
			t.Fatal(err)
		}
		assertColor(t, "bar after the click", pixelAt(tt, ox, oy), p.Primary)
		assertColor(t, "bar left the first tab", pixelAt(tt, x, y), p.Content)
	})
}

func TestUnderlineTabsClickKeyboardAndReporting(t *testing.T) {
	app := &tabsApp{}
	tt := ui.NewTester(app.view, 500, 200)
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	if app.selected != 1 || app.changes == 0 {
		t.Fatalf("selected %d changes %d after a click", app.selected, app.changes)
	}
	tt.Key(0, ui.KeyRight)
	if app.selected != 2 {
		t.Errorf("Right chose %d, want 2", app.selected)
	}
	tt.Key(0, ui.KeyHome)
	if app.selected != 0 {
		t.Errorf("Home chose %d, want 0", app.selected)
	}
	tt.Key(0, ui.KeyEnd)
	if app.selected != 2 {
		t.Errorf("End chose %d, want 2", app.selected)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("After") {
		t.Error("Tab did not leave the tab list for the next control")
	}
}

func TestUnderlineTabsDisabledTabIsSkipped(t *testing.T) {
	app := &tabsApp{disableThird: true}
	tt := ui.NewTester(app.view, 500, 200)
	if !tab(t, tt, "Archived").Disabled {
		t.Fatal("the tab is not disabled for assistive technology")
	}
	_ = tt.Click("Archived")
	if app.selected != 0 {
		t.Errorf("a disabled tab was chosen: %d", app.selected)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyEnd)
	if app.selected != 1 {
		t.Errorf("End reached %d, want the last enabled tab 1", app.selected)
	}
}

func TestUnderlineTabsUnreadDotIsQuietAndDescribed(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &tabsApp{unreadOther: true}
		tt := ui.NewTesterWith(app.view, 500, 200, a.options())
		other := tab(t, tt, "Other")
		if other.Description != "Has unread items" {
			t.Errorf("a tab with a dot and no description reads %q", other.Description)
		}
		if got := tab(t, tt, "Focused").Description; got != "" {
			t.Errorf("a tab without unread has the description %q", got)
		}
		dot := dotColumnPixels(tt, other.Bounds, p.Primary)
		if dot == 0 {
			t.Error("the unread dot is not drawn in the accent color")
		}
		if n := dotColumnPixels(tt, tab(t, tt, "Focused").Bounds, p.Primary); n != 0 {
			t.Errorf("a tab without unread draws %d accent pixels above its bar", n)
		}

		app.described = "3 unread"
		tt.Frame()
		if got := tab(t, tt, "Other").Description; got != "3 unread" {
			t.Errorf("description = %q, want the caller's", got)
		}
		app.unreadOther = false
		tt.Frame()
		if n := dotColumnPixels(tt, tab(t, tt, "Other").Bounds, p.Primary); n != 0 {
			t.Errorf("the dot stayed after the unread flag went away: %d pixels", n)
		}
	})
}

// dotColumnPixels counts accent pixels in the part of a tab above its bar,
// where only the label and the unread dot are drawn.
func dotColumnPixels(tt *ui.Tester, r ui.Rect, accent s.Color) int {
	img := tt.Image()
	n := 0
	for y := int(r.Y); y < int(r.Y+r.H-underlineBarHeight-1); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			if near(img.RGBAAt(x, y), accent) {
				n++
			}
		}
	}
	return n
}

func TestUnderlineTabsWithoutASelectionBindingStillBuild(t *testing.T) {
	view := func() {
		theme.Install(false)
		UnderlineTabs(UnderlineTabsSpec{ID: "filter", Label: "Filter", Tabs: []UnderlineTab{{Label: "One"}, {Label: "Two"}}})
	}
	tt := ui.NewTester(view, 300, 100)
	if !tab(t, tt, "One").Selected {
		t.Error("the first tab should read as chosen without a binding")
	}
}
