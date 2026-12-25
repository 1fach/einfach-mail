package components

import (
	"fmt"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type navApp struct {
	revision
	focus    FocusGroup[string]
	selected string
	clicks   []string
	unread   int
	iconOnly bool
	reason   string

	draftsFocused bool
}

func (a *navApp) view() {
	ui.Watch(func() bool { return a.focus.Focused("drafts") }, func(on, _ bool) { a.draftsFocused = on })
	ui.Column().Style(s.Width(280), s.Padding(theme.SpaceS), s.Gap(theme.SpaceXXS)).Children(func() {
		for _, id := range []string{"inbox", "drafts", "archive"} {
			NavItem(NavItemSpec{
				ID:          id,
				Label:       Fixed(map[string]string{"inbox": "Inbox", "drafts": "Drafts", "archive": "Archive"}[id]),
				Icon:        testIcon,
				IconOnly:    a.iconOnly,
				Destination: true,
				Selected:    following(&a.revision, func() bool { return a.selected == id }),
				UnreadCount: following(&a.revision, func() int { return map[string]int{"inbox": a.unread}[id] }),
				Unavailable: following(&a.revision, func() string { return map[string]string{"archive": a.reason}[id] }),
				Focus:       a.focus.Target(id),
				OnClick: func() {
					a.clicks = append(a.clicks, id)
					a.selected = id
					a.bump()
				},
			})
		}
		NavItem(NavItemSpec{ID: "toggle", Label: Fixed("Open navigation"), Icon: testIcon})
	})
}

func TestNavItemShowsLabelAndUnreadCount(t *testing.T) {
	tests := []struct {
		name       string
		unread     int
		wantText   string
		wantName   string
		wantNoText string
	}{
		{name: "no unread", unread: 0, wantName: "Inbox", wantNoText: "0"},
		{name: "some unread", unread: 12, wantText: "12", wantName: "Inbox, 12 unread"},
		{name: "exactly the cap", unread: 999, wantText: "999", wantName: "Inbox, 999 unread"},
		{name: "above the cap", unread: 1500, wantText: "999+", wantName: "Inbox, 1500 unread"},
		{name: "negative is not shown", unread: -3, wantName: "Inbox", wantNoText: "-3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &navApp{unread: tc.unread}
			tt := newTester(t, app.view, 320, 240)
			if !tt.HasText("Inbox") {
				t.Fatalf("label missing, texts %q", tt.Texts())
			}
			if tc.wantText != "" && !tt.HasText(tc.wantText) {
				t.Errorf("count %q missing, texts %q", tc.wantText, tt.Texts())
			}
			if tc.wantNoText != "" && tt.HasText(tc.wantNoText) {
				t.Errorf("unexpected text %q, texts %q", tc.wantNoText, tt.Texts())
			}
			if got := mustAccess(t, tt, tc.wantName); got.Role != ui.RoleButton {
				t.Errorf("role = %v, want a button", got.Role)
			}
		})
	}
}

func TestNavItemUnreadText(t *testing.T) {
	tests := map[int]string{1: "1", 999: "999", 1000: "999+", 123456: "999+"}
	for count, want := range tests {
		if got := unreadText(count); got != want {
			t.Errorf("unreadText(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestIconOnlyNavItemNamesItselfAndShowsNoCount(t *testing.T) {
	app := &navApp{iconOnly: true, unread: 12}
	tt := newTester(t, app.view, 320, 240)
	if tt.HasText("12") {
		t.Errorf("an icon-only item shows no count, texts %q", tt.Texts())
	}
	inbox := mustAccess(t, tt, "Inbox")
	if inbox.Role != ui.RoleButton || inbox.Description != "Inbox" {
		t.Errorf("icon-only item = role %v description %q, want a button with the label as tooltip", inbox.Role, inbox.Description)
	}
	if _, ok := tt.AccessNamed("Inbox, 12 unread"); ok {
		t.Error("an icon-only item must not carry an unread count it does not show")
	}
	if err := tt.Click("Inbox"); err != nil {
		t.Fatal(err)
	}
	if len(app.clicks) != 1 || app.clicks[0] != "inbox" {
		t.Errorf("clicks = %v", app.clicks)
	}
}

func TestNavItemReportsTheCurrentDestination(t *testing.T) {
	app := &navApp{selected: "drafts"}
	tt := newTester(t, app.view, 320, 240)
	tests := []struct {
		name string
		want ui.AccessCurrent
	}{
		{name: "Drafts", want: ui.CurrentPage},
		{name: "Inbox", want: ui.CurrentNone},
		{name: "Open navigation", want: ui.CurrentNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mustAccess(t, tt, tc.name).Current; got != tc.want {
				t.Errorf("Current = %v, want %v", got, tc.want)
			}
		})
	}
	if err := tt.Click("Inbox"); err != nil {
		t.Fatal(err)
	}
	if mustAccess(t, tt, "Inbox").Current != ui.CurrentPage || mustAccess(t, tt, "Drafts").Current != ui.CurrentNone {
		t.Error("the current page did not follow the click")
	}
}

func TestNavItemClickAndKeyboardActivation(t *testing.T) {
	app := &navApp{}
	tt := newTester(t, app.view, 320, 240)
	if err := tt.Click("Drafts"); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(app.clicks) != "[drafts]" {
		t.Fatalf("clicks after a pointer click = %v", app.clicks)
	}
	if !tt.Focused("Drafts") {
		t.Error("a click should focus the item")
	}

	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Archive") {
		t.Fatalf("Tab from Drafts should reach Archive")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Key(0, ui.KeySpace)
	if fmt.Sprint(app.clicks) != "[drafts archive archive]" {
		t.Errorf("clicks after Enter and Space = %v", app.clicks)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if !tt.Focused("Drafts") {
		t.Error("Shift+Tab should return to Drafts")
	}
}

func TestNavItemUnavailableIsDisabledWithItsReason(t *testing.T) {
	app := &navApp{reason: "Not supported by this account"}
	tt := newTester(t, app.view, 320, 240)
	archive := mustAccess(t, tt, "Archive")
	if !archive.Disabled || archive.Description != app.reason {
		t.Errorf("Archive = disabled %v description %q", archive.Disabled, archive.Description)
	}
	_ = tt.Click("Archive")
	tt.Key(0, ui.KeyEnter)
	if len(app.clicks) != 0 {
		t.Errorf("an unavailable item ran its action: %v", app.clicks)
	}
	app.reason = ""
	app.commit(tt)
	if mustAccess(t, tt, "Archive").Disabled {
		t.Error("the item stays disabled after it becomes available")
	}
}

func TestNavItemCallerOwnedFocusTarget(t *testing.T) {
	app := &navApp{}
	tt := newTester(t, app.view, 320, 240)
	if app.draftsFocused {
		t.Fatal("nothing should have focus at the start")
	}
	app.focus.Focus("drafts")
	tt.Frame()
	if !tt.Focused("Drafts") {
		t.Fatalf("Focus(drafts) did not focus the item; texts %q", tt.Texts())
	}
	if !app.draftsFocused {
		t.Error("FocusGroup.Focused did not see the focused item")
	}
	tt.Key(0, ui.KeyTab)
	if app.draftsFocused {
		t.Error("FocusGroup.Focused still reports the item after focus moved on")
	}
}

func TestNavItemSurfacesFollowSelectionHoverAndTheme(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			app := &navApp{selected: "inbox"}
			tt := newTester(t, app.view, 320, 240, ui.TesterOptions{Dark: dark})
			inbox := mustAccess(t, tt, "Inbox").Bounds
			drafts := mustAccess(t, tt, "Drafts").Bounds
			// A point at the right end of each item that no text covers.
			edge := func(r ui.Rect) (float32, float32) { return r.X + r.W - 6, r.Y + r.H/2 }

			x, y := edge(inbox)
			assertColor(t, "selected fill", pixelAt(tt, x, y), p.ListActive.Over(p.Content))
			x, y = edge(drafts)
			assertColor(t, "resting fill", pixelAt(tt, x, y), p.Content)

			tt.MoveTo(ui.Point{X: x, Y: y})
			tt.Advance(theme.MotionQuick.Duration)
			assertColor(t, "hover fill", pixelAt(tt, x, y), p.ListHover.Over(p.Content))

			tt.MoveTo(ui.Point{X: 300, Y: 230})
			tt.Advance(theme.MotionQuick.Duration)
			assertColor(t, "no indicator bar on the selected item", pixelAt(tt, inbox.X+1, inbox.Y+inbox.H/2), p.ListActive.Over(p.Content))
			assertColor(t, "nothing on an unselected item", pixelAt(tt, drafts.X+1, drafts.Y+drafts.H/2), p.Content)
		})
	}
}

func TestIconOnlyNavItemShowsSelectionWithFillAlone(t *testing.T) {
	p := theme.Light()
	app := &navApp{selected: "inbox", iconOnly: true}
	tt := newTester(t, app.view, 320, 240)
	inbox := mustAccess(t, tt, "Inbox").Bounds
	assertColor(t, "selected fill", pixelAt(tt, inbox.X+inbox.W-4, inbox.Y+inbox.H/2), p.ListActive.Over(p.Content))
	assertColor(t, "left edge", pixelAt(tt, inbox.X+1, inbox.Y+inbox.H/2), p.ListActive.Over(p.Content))
}

func TestNavItemRendersEveryAppearanceWithoutUnnamedControls(t *testing.T) {
	app := &navApp{selected: "inbox", unread: 5}
	tt := newTester(t, app.view, 320, 240)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "" {
			t.Errorf("a button at %v has no name", info.Bounds)
		}
	}
}

func TestNavItemTintsItsIconWithTheGivenColor(t *testing.T) {
	tint := s.Hex("#e0301f")
	view := func() {
		ui.Column().Style(s.Width(280)).Children(func() {
			NavItem(NavItemSpec{ID: "tinted", Label: Fixed("Tinted"), Icon: testIcon, IconColor: tint})
			NavItem(NavItemSpec{ID: "plain", Label: Fixed("Plain"), Icon: testIcon})
		})
	}
	tt := newTester(t, view, 400, 200)
	hasTint := func(name string) bool {
		r := mustRole(t, tt, ui.RoleButton, name).Bounds
		img := tt.Image()
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X)+int(r.H)+8; x++ {
				px := img.RGBAAt(x, y)
				if px.R > 200 && px.G < 90 && px.B < 70 {
					return true
				}
			}
		}
		return false
	}
	if !hasTint("Tinted") {
		t.Error("the tinted item's icon did not take the given color")
	}
	if hasTint("Plain") {
		t.Error("an item without IconColor drew a tinted icon")
	}
}

func TestNavItemTotalCountIsNotReadAsUnread(t *testing.T) {
	view := func() {
		ui.Column().Style(s.Width(280)).Children(func() {
			NavItem(NavItemSpec{
				ID:           "all",
				Label:        Fixed("All contacts"),
				Icon:         testIcon,
				Destination:  true,
				Selected:     Fixed(true),
				UnreadCount:  Fixed(214),
				CountIsTotal: true,
			})
		})
	}
	tt := newTester(t, view, 320, 240)
	if !tt.HasText("214") {
		t.Errorf("total missing, texts %q", tt.Texts())
	}
	mustAccess(t, tt, "All contacts, 214")
}

func TestNavItemIsTheDesignHeight(t *testing.T) {
	app := &navApp{selected: "inbox"}
	tt := newTester(t, app.view, 320, 240)
	inbox := mustAccess(t, tt, "Inbox").Bounds
	if inbox.H < theme.NavItemHeight-0.5 || inbox.H > theme.NavItemHeight+0.5 {
		t.Errorf("item is %v px high, want %v", inbox.H, theme.NavItemHeight)
	}
}
