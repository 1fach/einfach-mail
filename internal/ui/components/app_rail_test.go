package components

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type railApp struct {
	revision
	focus    FocusGroup[string]
	selected string
	unread   bool
	reason   string
	clicks   []string

	calendarFocused bool
}

func (a *railApp) item(id, label string, icon *ui.SVG) AppRailItem {
	return AppRailItem{
		ID:          id,
		Label:       label,
		Icon:        icon,
		Selected:    a.selected == id,
		HasUnread:   a.unread && id == "mail",
		Unavailable: map[string]string{"contacts": a.reason}[id],
		Focus:       a.focus.Target(id),
		OnClick: func() {
			a.clicks = append(a.clicks, id)
			a.selected = id
			a.bump()
		},
	}
}

func (a *railApp) view() {
	ui.Watch(func() bool { return a.focus.Focused("calendar") }, func(on, _ bool) { a.calendarFocused = on })
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		AppRail(AppRailSpec{
			ID:    "rail",
			Label: "Applications",
			Top: following(&a.revision, func() []AppRailItem {
				return []AppRailItem{
					a.item("mail", "Mail", icons.Envelope),
					a.item("calendar", "Calendar", icons.Calendar),
					a.item("contacts", "Address Book", icons.AddressBook),
				}
			}),
			Bottom: following(&a.revision, func() []AppRailItem {
				return []AppRailItem{a.item("settings", "Settings", icons.Settings)}
			}),
		})
		ui.Text("Workspace").Style(s.Grow(1))
	})
}

func TestAppRailIsA56PxChromeColumnWithAHairlineAtItsRightEdge(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &railApp{selected: "mail"}
		tt := newTester(t, app.view, 600, 400, a.options())

		rail := mustRole(t, tt, ui.RoleNavigation, "Applications").Bounds
		if !approx(rail.W, a.scaled(theme.AppRailWidth), 1) || rail.H != 400 {
			t.Errorf("rail = %vx%v, want %vx400", rail.W, rail.H, a.scaled(theme.AppRailWidth))
		}
		assertColor(t, "chrome", pixelAt(tt, rail.W/2, 200), p.Chrome)
		assertColor(t, "right hairline", pixelAt(tt, rail.X+rail.W-1, 200), p.Divider.Over(p.Chrome))
		assertColor(t, "content beside the rail", pixelAt(tt, rail.W+40, 300), p.Content)
	})
}

func TestAppRailGroupsItemsAtTheTopAndTheBottom(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &railApp{}
		tt := newTester(t, app.view, 600, 400, a.options())
		size := a.scaled(theme.AppRailItemSize)
		rail := mustRole(t, tt, ui.RoleNavigation, "Applications").Bounds

		prevBottom := float32(0)
		for _, name := range []string{"Mail", "Calendar", "Address Book"} {
			b := mustRole(t, tt, ui.RoleButton, name).Bounds
			if !approx(b.W, size, 1) || !approx(b.H, size, 1) {
				t.Errorf("%s tile = %vx%v, want %vx%v", name, b.W, b.H, size, size)
			}
			if !approx(b.X+b.W/2, rail.W/2, 1) {
				t.Errorf("%s tile is not centered in the rail: %v", name, b)
			}
			if b.Y < prevBottom {
				t.Errorf("%s overlaps the item above it", name)
			}
			prevBottom = b.Y + b.H
		}
		first := mustRole(t, tt, ui.RoleButton, "Mail").Bounds
		if first.Y > 12 {
			t.Errorf("the first item starts %v px down, want it at the top", first.Y)
		}
		settings := mustRole(t, tt, ui.RoleButton, "Settings").Bounds
		if settings.Y+settings.H < 400-12 {
			t.Errorf("Settings ends at %v, want it anchored to the bottom of a 400 px window", settings.Y+settings.H)
		}
		if settings.Y < prevBottom {
			t.Errorf("Settings overlaps the top group")
		}
	})
}

func TestAppRailSelectedItemIsASolidAccentSquareWithAWhiteGlyph(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &railApp{selected: "calendar"}
		tt := newTester(t, app.view, 600, 400, a.options())

		selected := mustRole(t, tt, ui.RoleButton, "Calendar").Bounds
		assertColor(t, "selected tile", pixelAt(tt, selected.X+3, selected.Y+selected.H/2), p.Primary)
		if n := lighterPixels(tt, selected, p.Primary); n == 0 {
			t.Error("the selected glyph draws no lighter pixel on the accent tile")
		}
		quiet := mustRole(t, tt, ui.RoleButton, "Mail").Bounds
		assertColor(t, "unselected tile", pixelAt(tt, quiet.X+3, quiet.Y+quiet.H/2), p.Chrome)
		if got := theme.ContrastRatio(p.OnPrimary, p.Primary); got < 4.5 {
			t.Errorf("glyph on the accent tile: %.2f:1", got)
		}
		if mustRole(t, tt, ui.RoleButton, "Calendar").Current != ui.CurrentPage {
			t.Error("the selected destination does not report itself as the current page")
		}
		if mustRole(t, tt, ui.RoleButton, "Mail").Current != ui.CurrentNone {
			t.Error("an unselected destination reports itself as current")
		}
	})
}

func TestAppRailHoverWashesAnUnselectedTile(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &railApp{selected: "mail"}
		tt := newTester(t, app.view, 600, 400, a.options())
		b := mustRole(t, tt, ui.RoleButton, "Calendar").Bounds
		tt.MoveTo(center(b))
		tt.Frame()
		assertColor(t, "hovered tile", pixelAt(tt, b.X+3, b.Y+b.H/2), p.ListHover.Over(p.Chrome))
	})
}

func TestAppRailUnreadDotIsQuietAndShownOnlyWhenThereIsUnread(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &railApp{unread: true}
		tt := newTester(t, app.view, 600, 400, a.options())

		mail := mustRole(t, tt, ui.RoleButton, "Mail, unread")
		if _, ok := tt.AccessByRole(ui.RoleButton, "Mail"); ok {
			t.Error("the unread item keeps a name that hides the dot")
		}
		dotX, dotY := mail.Bounds.X+mail.Bounds.W-a.scaled(5)-6, mail.Bounds.Y+a.scaled(5)+6
		assertColor(t, "unread dot", pixelAt(tt, dotX, dotY), p.Primary)

		// A tile that has nothing unread draws no dot at the same place.
		calendar := mustRole(t, tt, ui.RoleButton, "Calendar").Bounds
		cx, cy := calendar.X+calendar.W-a.scaled(5)-6, calendar.Y+a.scaled(5)+6
		assertColor(t, "same place on a tile without unread", pixelAt(tt, cx, cy), p.Chrome)

		app.unread = false
		app.commit(tt)
		if _, ok := tt.AccessByRole(ui.RoleButton, "Mail"); !ok {
			t.Error("the item did not drop its unread note")
		}
		assertColor(t, "dot gone", pixelAt(tt, dotX, dotY), p.Chrome)
	})
}

func TestAppRailUnreadDotOnTheSelectedTileStaysVisible(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &railApp{selected: "mail", unread: true}
		tt := newTester(t, app.view, 600, 400, a.options())
		mail := mustRole(t, tt, ui.RoleButton, "Mail, unread").Bounds
		dotX, dotY := mail.X+mail.W-a.scaled(5)-6, mail.Y+a.scaled(5)+6
		assertColor(t, "dot on the selected tile", pixelAt(tt, dotX, dotY), p.OnPrimary)
	})
}

func TestAppRailUnreadDotTakesNoClicks(t *testing.T) {
	app := &railApp{unread: true}
	tt := newTester(t, app.view, 600, 400)
	mail := mustRole(t, tt, ui.RoleButton, "Mail, unread").Bounds
	tt.ClickAt(ui.Point{X: mail.X + mail.W - 5 - 6, Y: mail.Y + 5 + 6})
	if fmt.Sprint(app.clicks) != "[mail]" {
		t.Errorf("a click on the dot reached %v, want the tile beneath", app.clicks)
	}
}

func TestAppRailItemsHaveTooltipsAndAnUnavailableOneStaysReachableWithItsReason(t *testing.T) {
	app := &railApp{reason: "Address Book is not available for this account"}
	tt := newTester(t, app.view, 600, 400)
	for _, name := range []string{"Mail", "Calendar", "Settings"} {
		info := mustRole(t, tt, ui.RoleButton, name)
		if info.Description != name || info.Disabled {
			t.Errorf("%s: tooltip %q disabled %v, want its label as tooltip and enabled", name, info.Description, info.Disabled)
		}
	}
	book := mustRole(t, tt, ui.RoleButton, "Address Book")
	if !book.Disabled || !book.Focusable || book.Description != app.reason {
		t.Errorf("unavailable item: disabled %v focusable %v description %q, want it announced unavailable, focusable, with the reason",
			book.Disabled, book.Focusable, book.Description)
	}
	if err := tt.Click("Address Book"); err != nil {
		t.Logf("click on an unavailable item: %v", err)
	}
	if len(app.clicks) != 0 {
		t.Errorf("an unavailable item ran its action: %v", app.clicks)
	}
}

func TestAppRailClickSelectsAndKeyboardWalksTheItemsInOrder(t *testing.T) {
	app := &railApp{selected: "mail"}
	tt := newTester(t, app.view, 600, 400)
	if err := tt.Click("Calendar"); err != nil {
		t.Fatal(err)
	}
	if app.selected != "calendar" || mustRole(t, tt, ui.RoleButton, "Calendar").Current != ui.CurrentPage {
		t.Errorf("selected %q after a click on Calendar", app.selected)
	}
	if !tt.Focused("Calendar") || !app.calendarFocused {
		t.Error("a click should focus the item")
	}

	app.reason = "off"
	app.commit(tt)
	// Tab stops on the unavailable Address Book, which Enter leaves inert,
	// then reaches Settings.
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Address Book") {
		t.Fatalf("Tab from Calendar should reach the unavailable item")
	}
	tt.Key(0, ui.KeyEnter)
	if app.selected != "calendar" || len(app.clicks) != 1 {
		t.Errorf("Enter on the unavailable item changed the selection to %q or ran %v", app.selected, app.clicks)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Settings") {
		t.Fatalf("Tab from the unavailable item should reach Settings")
	}
	tt.Key(0, ui.KeyEnter)
	if app.selected != "settings" {
		t.Errorf("Enter did not activate Settings: selected %q", app.selected)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	tt.Key(ui.Shift, ui.KeyTab)
	if !tt.Focused("Calendar") {
		t.Error("Shift+Tab twice should come back to Calendar through the unavailable item")
	}
}

func TestAppRailFocusTargetsAreOwnedByTheCaller(t *testing.T) {
	app := &railApp{}
	tt := newTester(t, app.view, 600, 400)
	app.focus.Focus("settings")
	tt.Frame()
	if !tt.Focused("Settings") {
		t.Error("focusing through the caller's target did not focus the item")
	}
}
