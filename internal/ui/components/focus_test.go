package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestFocusGroupHandlesAreStablePerKey(t *testing.T) {
	var group FocusGroup[string]
	a, b := group.Handle("a"), group.Handle("b")
	if a == b {
		t.Error("different keys must have different handles")
	}
	if group.Handle("a") != a {
		t.Error("the handle of a key must be the same each time")
	}
	group.Forget("a")
	if group.Handle("a") == a {
		t.Error("a forgotten key gets a new handle")
	}
	group.Forget("missing") // forgetting nothing is harmless
}

func TestFocusGroupFocusedIsFalseForAnUnknownKey(t *testing.T) {
	var group FocusGroup[int]
	var focused bool
	tt := ui.NewTester(func() {
		focused = group.Focused(7)
		ui.Text("x")
	}, 100, 100)
	if focused {
		t.Error("an unknown key cannot have focus")
	}
	if len(group.handles) != 0 {
		t.Error("asking about an unknown key must not create a handle")
	}
	_ = tt
}

func TestFocusGroupRequestWaitsForTheControlToBeBuilt(t *testing.T) {
	var group FocusGroup[string]
	show := false
	view := func() {
		theme.Install(false)
		ui.Button("Always").Key("always")
		if show {
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			ui.Button("Late").Key("late").Bind(group.Handle("late"))
		}
	}
	tt := ui.NewTester(view, 300, 100)
	group.Focus("late")
	tt.Frame()
	if tt.Focused("Late") {
		t.Fatal("the control is not built yet")
	}
	show = true
	tt.Frame()
	if !tt.Focused("Late") {
		t.Error("the pending request should focus the control once it is built")
	}
}

func TestShortcutText(t *testing.T) {
	if got := (Shortcut{}).Text(); got != "" {
		t.Errorf("zero shortcut text = %q, want empty", got)
	}
	if !(Shortcut{}).IsZero() || (Shortcut{Key: ui.KeyK}).IsZero() {
		t.Error("IsZero mismatch")
	}
	want := ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyP)
	if got := (Shortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyP}).Text(); got != want || got == "" {
		t.Errorf("Text = %q, want %q", got, want)
	}
}

type shortcutApp struct {
	focus  FocusGroup[string]
	window []string
	scoped []string
}

func (a *shortcutApp) view() {
	theme.Install(false)
	global := Shortcut{Mods: ui.Cmd, Key: ui.KeyK}
	scoped := Shortcut{Mods: ui.Cmd, Key: ui.KeyJ}
	ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
		search := ui.Button("Search").Key("search")
		global.Describe(search)
		global.OnWindow(func() { a.window = append(a.window, "search") })

		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		list := ui.Button("List").Key("list").Bind(a.focus.Handle("list"))
		scoped.Describe(list)
		scoped.OnHandle(a.focus.Handle("list"), func() { a.scoped = append(a.scoped, "list") })

		ui.Button("Other").Key("other")
	})
}

func TestShortcutWindowBindingRunsFromAnywhere(t *testing.T) {
	app := &shortcutApp{}
	tt := ui.NewTester(app.view, 400, 100)
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyK)
	if !slices.Equal(app.window, []string{"search"}) {
		t.Errorf("window shortcut ran %v", app.window)
	}
	if got := mustAccess(t, tt, "Search").KeyShortcuts; got != (Shortcut{Mods: ui.Cmd, Key: ui.KeyK}).Text() {
		t.Errorf("KeyShortcuts = %q", got)
	}
}

func TestShortcutHandleBindingRunsWhileItsControlHasFocus(t *testing.T) {
	app := &shortcutApp{}
	tt := ui.NewTester(app.view, 400, 100)

	// Elsewhere in the window the command is not taken.
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyJ)
	if len(app.scoped) != 0 {
		t.Fatalf("handle shortcut ran with focus elsewhere: %v", app.scoped)
	}

	app.focus.Focus("list")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyJ)
	if !slices.Equal(app.scoped, []string{"list"}) {
		t.Errorf("handle shortcut ran %v", app.scoped)
	}
	// Other modifiers or keys do not trigger it.
	tt.Key(0, ui.KeyJ)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	if len(app.scoped) != 1 {
		t.Errorf("handle shortcut ran for the wrong keys: %v", app.scoped)
	}
}

func TestZeroShortcutBindsNothingAndDescribesNothing(t *testing.T) {
	ran := false
	view := func() {
		var none Shortcut
		btn := ui.Button("Plain")
		none.Describe(btn)
		none.OnWindow(func() { ran = true })
		// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
		none.OnHandle(&ui.Handle{}, func() { ran = true })
		Shortcut{Mods: ui.Cmd, Key: ui.KeyK}.OnWindow(nil)
		Shortcut{Mods: ui.Cmd, Key: ui.KeyK}.OnHandle(nil, func() { ran = true })
	}
	tt := ui.NewTester(view, 200, 100)
	tt.Key(0, ui.KeyUnknown)
	tt.Key(ui.Cmd, ui.KeyK)
	if ran {
		t.Error("an empty binding ran")
	}
	if got := mustAccess(t, tt, "Plain").KeyShortcuts; got != "" {
		t.Errorf("KeyShortcuts = %q", got)
	}
}
