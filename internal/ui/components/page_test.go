package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestPageCentersOneTitledColumnAndScrolls(t *testing.T) {
	view := func(c *ui.Context) {
		theme.Install(c, false)
		Page(c, PageSpec{ID: "settings", Title: "Appearance", Description: "Choose how it looks."}, func() {
			for i := range 40 {
				ui.Textf(c.Key(i), "Setting %d", i)
			}
		})
	}
	tt := ui.NewTester(view, 1280, 600)
	heading, ok := tt.AccessByRole(ui.RoleHeading, "Appearance")
	if !ok || heading.Level != 1 {
		t.Fatalf("page heading = %+v, found %v, want a level 1 heading", heading, ok)
	}
	if !tt.HasText("Choose how it looks.") {
		t.Errorf("description missing, texts %q", tt.Texts())
	}
	// The column is 704 px wide and centered in the 1280 px window, with the
	// title at the column's left padding.
	wantLeft := (1280-pageColumnWidth)/2 + theme.SpaceXXL
	if heading.Bounds.X < wantLeft-1 || heading.Bounds.X > wantLeft+1 {
		t.Errorf("title at x=%v, want about %v", heading.Bounds.X, wantLeft)
	}
	first, _ := tt.Find("Setting 0")
	tt.Scroll(640, 300, 0, 400)
	scrolled, _ := tt.Find("Setting 0")
	if scrolled.Y >= first.Y {
		t.Errorf("first setting at y=%v after scrolling, was %v; the page did not scroll", scrolled.Y, first.Y)
	}
}

func TestPageNarrowsToTheWindow(t *testing.T) {
	view := func(c *ui.Context) {
		theme.Install(c, false)
		Page(c, PageSpec{ID: "p", Title: "Accounts"}, func() { ui.Text(c, "Body") })
	}
	tt := ui.NewTester(view, 400, 600)
	body, ok := tt.Find("Body")
	if !ok || body.X != theme.SpaceXXL {
		t.Errorf("body at x=%v (found %v), want the page padding %v at a narrow width", body.X, ok, theme.SpaceXXL)
	}
}
