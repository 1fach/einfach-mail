package components

import "github.com/egoist/mygo/ui"

// FocusTarget moves or reads keyboard focus without storing an element. Keep it
// in app state, since the control may be built anew. The zero value is ready to
// use. Do not copy it after first use.
type FocusTarget struct {
	focused *ui.Signal[bool]
}

func (t *FocusTarget) signal() *ui.Signal[bool] {
	if t.focused == nil {
		t.focused = ui.NewSignal(false)
	}
	return t.focused
}

// Bind makes e the control of the target, and a nil target binds nothing. A
// window binds one control to a target at a time.
func (t *FocusTarget) Bind(e ui.Element) ui.Element {
	if t == nil {
		return e
	}
	return e.FocusBind(t.signal(), true)
}

// Focus waits while the control is not built, hidden or disabled. Call it from
// a handler.
func (t *FocusTarget) Focus() { t.signal().Set(true) }

// Focused is also true for focus inside the control, or requested by
// [FocusTarget.Focus]. A binding that reads it follows it.
func (t *FocusTarget) Focused() bool { return t.signal().Get() }

// FocusGroup holds a [FocusTarget] per key. Keep it in app state. The zero
// value is ready to use.
type FocusGroup[K comparable] struct {
	targets map[K]*FocusTarget
}

func (g *FocusGroup[K]) Target(key K) *FocusTarget {
	if t, ok := g.targets[key]; ok {
		return t
	}
	if g.targets == nil {
		g.targets = map[K]*FocusTarget{}
	}
	t := &FocusTarget{}
	g.targets[key] = t
	return t
}

func (g *FocusGroup[K]) Focus(key K) { g.Target(key).Focus() }

func (g *FocusGroup[K]) Focused(key K) bool { return g.Target(key).Focused() }

// Forget drops the target of a control that is gone for good, such as a removed
// folder's.
func (g *FocusGroup[K]) Forget(key K) { delete(g.targets, key) }

// Shortcut is a key with exactly the given modifiers. The zero value means no
// shortcut.
type Shortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func (k Shortcut) IsZero() bool { return k.Key == ui.KeyUnknown }

func (k Shortcut) Text() string {
	if k.IsZero() {
		return ""
	}
	return ui.ShortcutText(k.Mods, k.Key)
}

func (k Shortcut) Describe(e ui.Element) ui.Element {
	if k.IsZero() {
		return e
	}
	return e.KeyShortcuts(k.Mods, k.Key)
}

// OnWindow runs fn wherever the focus is in the window, or with none, for as
// long as the calling view lasts.
func (k Shortcut) OnWindow(fn func()) {
	if k.IsZero() || fn == nil {
		return
	}
	ui.Shortcut(k.Mods, k.Key, fn)
}

func (k Shortcut) OnElement(e ui.Element, fn func()) {
	if k.IsZero() || fn == nil {
		return
	}
	e.OnShortcut(k.Mods, k.Key, fn)
}

// whileEnabled leaves the key to others while enabled is false.
func (k Shortcut) whileEnabled(enabled func() bool, fn func()) {
	ui.Show(ui.NewMemo(enabled), func() { k.OnWindow(fn) })
}
