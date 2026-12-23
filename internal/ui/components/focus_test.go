package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestFocusGroupTargetsAreStablePerKey(t *testing.T) {
	var group FocusGroup[string]
	a, b := group.Target("a"), group.Target("b")
	if a == b {
		t.Error("different keys must have different targets")
	}
	if group.Target("a") != a {
		t.Error("the target of a key must be the same each time")
	}
	group.Forget("a")
	if group.Target("a") == a {
		t.Error("a forgotten key gets a new target")
	}
	group.Forget("missing") // forgetting nothing is harmless
}

func TestFocusGroupFocusedIsFalseForAnUnknownKey(t *testing.T) {
	var group FocusGroup[int]
	focused := true
	newTester(t, func() {
		ui.Watch(func() bool { return group.Focused(7) }, func(on, _ bool) { focused = on })
		ui.Text("x")
	}, 100, 100)
	if focused {
		t.Error("an unknown key cannot have focus")
	}
}

func TestFocusGroupRequestWaitsForTheControlToBeBuilt(t *testing.T) {
	var group FocusGroup[string]
	show := ui.NewSignal(false)
	view := func() {
		ui.Button("Always").Key("always")
		ui.Show(show, func() { group.Target("late").Bind(ui.Button("Late").Key("late")) })
	}
	tt := newTester(t, view, 300, 100)
	group.Focus("late")
	tt.Frame()
	if tt.Focused("Late") {
		t.Fatal("the control is not built yet")
	}
	show.Set(true)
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
	global := Shortcut{Mods: ui.Cmd, Key: ui.KeyK}
	scoped := Shortcut{Mods: ui.Cmd, Key: ui.KeyJ}
	ui.Row().Style(s.Gap(theme.SpaceS)).Children(func() {
		search := ui.Button("Search").Key("search")
		global.Describe(search)
		global.OnWindow(func() { a.window = append(a.window, "search") })

		list := a.focus.Target("list").Bind(ui.Button("List").Key("list"))
		scoped.Describe(list)
		scoped.OnElement(list, func() { a.scoped = append(a.scoped, "list") })

		ui.Button("Other").Key("other")
	})
}

func TestShortcutWindowBindingRunsFromAnywhere(t *testing.T) {
	app := &shortcutApp{}
	tt := newTester(t, app.view, 400, 100)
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

func TestShortcutElementBindingRunsWhileItsControlHasFocus(t *testing.T) {
	app := &shortcutApp{}
	tt := newTester(t, app.view, 400, 100)

	// Elsewhere in the window the command is not taken.
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyJ)
	if len(app.scoped) != 0 {
		t.Fatalf("element shortcut ran with focus elsewhere: %v", app.scoped)
	}

	app.focus.Focus("list")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyJ)
	if !slices.Equal(app.scoped, []string{"list"}) {
		t.Errorf("element shortcut ran %v", app.scoped)
	}
	// Other modifiers or keys do not trigger it.
	tt.Key(0, ui.KeyJ)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyJ)
	if len(app.scoped) != 1 {
		t.Errorf("element shortcut ran for the wrong keys: %v", app.scoped)
	}
}

func TestZeroShortcutBindsNothingAndDescribesNothing(t *testing.T) {
	ran := false
	view := func() {
		var none Shortcut
		btn := ui.Button("Plain")
		none.Describe(btn)
		none.OnWindow(func() { ran = true })
		none.OnElement(btn, func() { ran = true })
		Shortcut{Mods: ui.Cmd, Key: ui.KeyK}.OnWindow(nil)
		Shortcut{Mods: ui.Cmd, Key: ui.KeyK}.OnElement(btn, nil)
	}
	tt := newTester(t, view, 200, 100)
	tt.Key(0, ui.KeyUnknown)
	tt.Key(ui.Cmd, ui.KeyK)
	if ran {
		t.Error("an empty binding ran")
	}
	if got := mustAccess(t, tt, "Plain").KeyShortcuts; got != "" {
		t.Errorf("KeyShortcuts = %q", got)
	}
}

func TestFocusTargetFollowsAControlThatIsBuiltAnew(t *testing.T) {
	var target FocusTarget
	generation := ui.NewSignal(1)
	view := func() {
		ui.Button("Other").Key("other")
		ui.DynamicOn(generation.Get, func(int) { target.Bind(ui.Button("Reply").Key("reply")) })
	}
	tt := newTester(t, view, 300, 100)
	target.Focus()
	tt.Frame()
	if !tt.Focused("Reply") || !target.Focused() {
		t.Fatal("the request did not focus the control")
	}
	generation.Set(2)
	tt.Frame()
	if err := tt.Click("Other"); err != nil {
		t.Fatal(err)
	}
	if target.Focused() {
		t.Error("the target still reports the focus after it moved on")
	}
	target.Focus()
	tt.Frame()
	if !tt.Focused("Reply") {
		t.Error("the target does not reach the control that took the place of the first")
	}
}

func TestFocusTargetLosesTheFocusWithItsControl(t *testing.T) {
	var target FocusTarget
	show := ui.NewSignal(true)
	view := func() {
		ui.Button("Other").Key("other")
		ui.Show(show, func() { target.Bind(ui.Button("Reply").Key("reply")) })
	}
	tt := newTester(t, view, 300, 100)
	target.Focus()
	tt.Frame()
	show.Set(false)
	tt.Frame()
	if target.Focused() {
		t.Fatal("a control that is gone keeps the focus")
	}
	show.Set(true)
	tt.Frame()
	if tt.Focused("Reply") {
		t.Error("the control took the focus as it came back, though nothing asked for it")
	}
}

func TestFocusTargetWaitsWhileItsControlIsDisabled(t *testing.T) {
	var target FocusTarget
	disabled := ui.NewSignal(true)
	tt := newTester(t, func() { target.Bind(ui.Button("Send").Disabled(disabled)) }, 300, 100)
	target.Focus()
	tt.Frame()
	if tt.Focused("Send") {
		t.Fatal("a disabled control took the focus")
	}
	disabled.Set(false)
	tt.Frame()
	tt.Frame()
	if !tt.Focused("Send") {
		t.Error("the request was dropped, want it to wait until the control is enabled")
	}
}

func TestNilFocusTargetBindsNothing(t *testing.T) {
	var none *FocusTarget
	tt := newTester(t, func() { none.Bind(ui.Button("Plain")) }, 200, 100)
	mustRole(t, tt, ui.RoleButton, "Plain")
}
