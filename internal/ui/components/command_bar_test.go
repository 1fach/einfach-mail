package components

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type commandApp struct {
	ran             []string
	deleteDisabled  bool
	replyShortcut   Shortcut
	deleteSecondary bool
	focus           FocusGroup[string]
}

func (a *commandApp) view(c *ui.Context) {
	theme.Install(c, false)
	run := func(name string) func() { return func() { a.ran = append(a.ran, name) } }
	CommandBar(c, CommandBarSpec{
		ID:    "bar",
		Label: "Message actions",
		Commands: []Command{
			{ID: "archive", Label: "Archive", Icon: testIcon, Secondary: true, OnClick: run("archive")},
			{ID: "reply", Label: "Reply", Icon: testIcon, Shortcut: a.replyShortcut, Focus: a.focus.Handle("reply"), OnClick: run("reply")},
			{ID: "delete", Label: "Delete", Icon: testIcon, Disabled: a.deleteDisabled, Secondary: a.deleteSecondary, Tooltip: "Move to Deleted Items", OnClick: run("delete")},
		},
	})
}

func TestCommandBarIsANamedToolbarOfButtons(t *testing.T) {
	app := &commandApp{}
	tt := ui.NewTester(app.view, 600, 100)
	if _, ok := tt.AccessByRole(ui.RoleToolbar, "Message actions"); !ok {
		t.Fatalf("no toolbar named Message actions; texts %q", tt.Texts())
	}
	for _, name := range []string{"Archive", "Reply", "Delete"} {
		if got := mustAccess(t, tt, name); got.Role != ui.RoleButton {
			t.Errorf("%s role = %v, want a button", name, got.Role)
		}
	}
	if got := mustAccess(t, tt, "Delete").Description; got != "Move to Deleted Items" {
		t.Errorf("custom tooltip = %q", got)
	}
	if got := mustAccess(t, tt, "Archive").Description; got != "Archive" {
		t.Errorf("default tooltip = %q, want the label", got)
	}
}

func TestCommandBarPlacesSecondaryCommandsLast(t *testing.T) {
	app := &commandApp{}
	tt := ui.NewTester(app.view, 600, 100)
	archive, reply := mustAccess(t, tt, "Archive").Bounds, mustAccess(t, tt, "Reply").Bounds
	if archive.X <= reply.X {
		t.Errorf("secondary Archive at x=%v should follow the primary Reply at x=%v", archive.X, reply.X)
	}
}

func TestCommandBarClickDisabledAndKeyboard(t *testing.T) {
	app := &commandApp{deleteDisabled: true}
	tt := ui.NewTester(app.view, 600, 100)
	if err := tt.Click("Reply"); err != nil {
		t.Fatal(err)
	}
	_ = tt.Click("Delete")
	if !slices.Equal(app.ran, []string{"reply"}) {
		t.Errorf("ran = %v, want only reply: Delete is disabled", app.ran)
	}
	if !mustAccess(t, tt, "Delete").Disabled {
		t.Error("Delete should be disabled for assistive technology")
	}

	// The toolbar is one Tab stop; Right and Left move among its buttons, and
	// Home and End jump to the ends.
	app.focus.Focus("reply")
	tt.Frame()
	if !tt.Focused("Reply") {
		t.Fatal("Reply should have focus")
	}
	tt.Key(0, ui.KeyEnter)
	if !slices.Equal(app.ran, []string{"reply", "reply"}) {
		t.Errorf("Enter on Reply: ran = %v", app.ran)
	}
	tt.Key(0, ui.KeyRight)
	if tt.Focused("Reply") {
		t.Error("Right should move focus off Reply")
	}
	tt.Key(0, ui.KeyHome)
	if !tt.Focused("Reply") {
		t.Error("Home should return to the first command, Reply")
	}
	tt.Key(0, ui.KeyEnd)
	if !tt.Focused("Archive") {
		t.Error("End should reach the last command, Archive")
	}
}

func TestCommandBarShortcutRunsFromAnywhereAndIsAnnounced(t *testing.T) {
	app := &commandApp{replyShortcut: Shortcut{Mods: ui.Cmd, Key: ui.KeyR}}
	tt := ui.NewTester(app.view, 600, 100)
	reply := mustAccess(t, tt, "Reply")
	if reply.KeyShortcuts == "" || reply.Description != "Reply ("+app.replyShortcut.Text()+")" {
		t.Errorf("Reply shortcut = %q, tooltip %q", reply.KeyShortcuts, reply.Description)
	}
	tt.Key(ui.Cmd, ui.KeyR)
	if !slices.Equal(app.ran, []string{"reply"}) {
		t.Errorf("ran = %v after the shortcut", app.ran)
	}
}

func TestCommandBarShortcutOfADisabledCommandDoesNothing(t *testing.T) {
	app := &commandApp{}
	disabledShortcut := false
	view := func(c *ui.Context) {
		theme.Install(c, false)
		CommandBar(c, CommandBarSpec{ID: "bar", Label: "Actions", Commands: []Command{{
			ID: "go", Label: "Go", Disabled: disabledShortcut,
			Shortcut: Shortcut{Mods: ui.Cmd, Key: ui.KeyG},
			OnClick:  func() { app.ran = append(app.ran, "go") },
		}}})
	}
	tt := ui.NewTester(view, 400, 100)
	disabledShortcut = true
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyG)
	if len(app.ran) != 0 {
		t.Errorf("a disabled command ran from its shortcut: %v", app.ran)
	}
}

func TestCommandBarOverflowsSecondaryCommandsFirst(t *testing.T) {
	tests := []struct {
		name        string
		width       int
		wantVisible []string
		wantMenu    []string
	}{
		{name: "wide shows everything", width: 600, wantVisible: []string{"Reply", "Delete", "Archive"}},
		{name: "compact moves the secondary command", width: 260, wantVisible: []string{"Reply", "Delete"}, wantMenu: []string{"Archive"}},
		{name: "very narrow keeps the first primary command", width: 150, wantVisible: []string{"Reply"}, wantMenu: []string{"Delete", "Archive"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app := &commandApp{}
			tt := ui.NewTester(app.view, tc.width, 100)
			for _, name := range []string{"Reply", "Delete", "Archive"} {
				visible := false
				if info, ok := tt.Access(name); ok && !info.Offscreen && info.Bounds.W > 0 {
					visible = true
				}
				if want := slices.Contains(tc.wantVisible, name); visible != want {
					t.Errorf("%s visible = %v, want %v", name, visible, want)
				}
			}
			if len(tc.wantMenu) == 0 {
				if _, ok := tt.Access("More"); ok {
					t.Error("no overflow menu is needed")
				}
				return
			}
			if err := tt.Click("More"); err != nil {
				t.Fatal(err)
			}
			if got := tt.Menu(); !slices.Equal(got, tc.wantMenu) {
				t.Errorf("overflow menu = %q, want %q", got, tc.wantMenu)
			}
			if err := tt.ChooseMenuItem(tc.wantMenu[0]); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(app.ran, []string{map[string]string{"Archive": "archive", "Delete": "delete"}[tc.wantMenu[0]]}) {
				t.Errorf("choosing %q ran %v", tc.wantMenu[0], app.ran)
			}
		})
	}
}

func TestCommandBarSecondaryFlagMovesACommandToTheEnd(t *testing.T) {
	app := &commandApp{deleteSecondary: true}
	tt := ui.NewTester(app.view, 600, 100)
	reply, archive, del := mustAccess(t, tt, "Reply").Bounds, mustAccess(t, tt, "Archive").Bounds, mustAccess(t, tt, "Delete").Bounds
	if !(reply.X < archive.X && archive.X < del.X) {
		t.Errorf("order reply %v archive %v delete %v: secondaries keep their relative order after the primary", reply.X, archive.X, del.X)
	}
}
