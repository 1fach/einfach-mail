package components

import "github.com/egoist/mygo/ui"

// FocusTarget lets app code move the keyboard focus to one control, or ask
// whether it has the focus, without storing an element. Keep it in app state:
// it outlives the control, which may be built anew. The zero value is ready to
// use. Do not copy a FocusTarget after its first use.
type FocusTarget struct {
	focused *ui.Signal[bool]
}

func (t *FocusTarget) signal() *ui.Signal[bool] {
	if t.focused == nil {
		t.focused = ui.NewSignal(false)
	}
	return t.focused
}

// Bind makes e the control of the target and returns it. A nil target binds
// nothing. Only one control of a window is bound to a target at a time.
func (t *FocusTarget) Bind(e ui.Element) ui.Element {
	if t == nil {
		return e
	}
	return e.FocusBind(t.signal(), true)
}

// Focus moves the keyboard focus to the control. The request waits while the
// control is not built, hidden or disabled. Call it from a handler.
func (t *FocusTarget) Focus() { t.signal().Set(true) }

// Focused reports whether the control, or something inside it, has the keyboard
// focus or is about to get it, as [FocusTarget.Focus] asked. A binding that
// reads it follows it.
func (t *FocusTarget) Focused() bool { return t.signal().Get() }

// FocusGroup keeps one [FocusTarget] for each key of a set of controls, such as
// the rows of a list. Keep it in app state. The zero value is ready to use.
type FocusGroup[K comparable] struct {
	targets map[K]*FocusTarget
}

// Target returns the target for key, creating it on first use. Pass it to a
// widget's Focus field, or bind it with [FocusTarget.Bind].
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

// Focus moves the keyboard focus to the control of key, as [FocusTarget.Focus]
// does.
func (g *FocusGroup[K]) Focus(key K) { g.Target(key).Focus() }

// Focused reports whether the control of key has the keyboard focus, as
// [FocusTarget.Focused] does.
func (g *FocusGroup[K]) Focused(key K) bool { return g.Target(key).Focused() }

// Forget drops the target of a key whose control is gone for good, such as a
// removed folder. A key that comes back gets a new target.
func (g *FocusGroup[K]) Forget(key K) { delete(g.targets, key) }

// Shortcut is a key pressed with exactly the given modifiers. The zero value
// means no shortcut.
type Shortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// IsZero reports whether k is no shortcut.
func (k Shortcut) IsZero() bool { return k.Key == ui.KeyUnknown }

// Text writes the shortcut as a menu draws it, such as "Ctrl+K", or "" for no
// shortcut.
func (k Shortcut) Text() string {
	if k.IsZero() {
		return ""
	}
	return ui.ShortcutText(k.Mods, k.Key)
}

// Describe tells assistive technology which key activates e. It returns e
// unchanged for no shortcut.
func (k Shortcut) Describe(e ui.Element) ui.Element {
	if k.IsZero() {
		return e
	}
	return e.KeyShortcuts(k.Mods, k.Key)
}

// OnWindow runs fn when the shortcut is pressed while focus is anywhere in the
// window, or nowhere, for as long as the view calling it lasts.
func (k Shortcut) OnWindow(fn func()) {
	if k.IsZero() || fn == nil {
		return
	}
	ui.Shortcut(k.Mods, k.Key, fn)
}

// OnElement runs fn when the shortcut is pressed while e, or something inside
// it, has the focus.
func (k Shortcut) OnElement(e ui.Element, fn func()) {
	if k.IsZero() || fn == nil {
		return
	}
	e.OnShortcut(k.Mods, k.Key, fn)
}

// whileEnabled is OnWindow while enabled holds. Otherwise the key is left to
// whatever else wants it.
func (k Shortcut) whileEnabled(enabled func() bool, fn func()) {
	ui.Show(ui.NewMemo(enabled), func() { k.OnWindow(fn) })
}
