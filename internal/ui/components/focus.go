package components

import "github.com/egoist/mygo/ui"

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// FocusGroup keeps one persistent [ui.Handle] for each key of a set of
// controls, so app code can move focus to a control, or ask whether it has
// focus, without storing an element. Keep a FocusGroup in app state, never
// in a view function: a handle's identity must last across builds. The zero
// value is ready to use.
type FocusGroup[K comparable] struct {
	handles map[K]*ui.Handle
}

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// Handle returns the handle for key, creating it on first use. Pass it to a
// widget's Focus field, or bind it with [ui.Element.Bind].
func (g *FocusGroup[K]) Handle(key K) *ui.Handle {
	if h, ok := g.handles[key]; ok {
		return h
	}
	if g.handles == nil {
		g.handles = map[K]*ui.Handle{}
	}
	h := &ui.Handle{}
	g.handles[key] = h
	return h
}

// Focus requests keyboard focus for the control bound to key. The request
// waits while the control is not built. It is safe to call from an input
// callback; the window must be the group's only open window.
func (g *FocusGroup[K]) Focus(key K) {
	g.Handle(key).Focus()
}

// Focused reports whether the control bound to key has keyboard focus in the
// window of c.
func (g *FocusGroup[K]) Focused(key K) bool {
	h, ok := g.handles[key]
	return ok && h.Focused()
}

// Forget drops the handle of a key whose control is gone for good, such as a
// removed folder. A key that comes back gets a new handle.
func (g *FocusGroup[K]) Forget(key K) {
	delete(g.handles, key)
}

// Shortcut is a key pressed with exactly the given modifiers. The zero value
// means no shortcut.
type Shortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
}

// IsZero reports whether s is no shortcut.
func (s Shortcut) IsZero() bool { return s.Key == ui.KeyUnknown }

// Text writes the shortcut as a menu draws it, such as "Ctrl+K", or "" for no
// shortcut.
func (s Shortcut) Text() string { return ui.ShortcutText(s.Mods, s.Key) }

// Describe tells assistive technology which key activates e. It returns e
// unchanged for no shortcut.
func (s Shortcut) Describe(e ui.Element) ui.Element {
	if s.IsZero() {
		return e
	}
	return e.KeyShortcuts(s.Mods, s.Key)
}

// OnWindow runs fn when the shortcut is pressed while focus is anywhere in
// the window, or nowhere. Call it from the view that builds the control the
// shortcut stands for.
func (s Shortcut) OnWindow(fn func()) {
	c := ui.Current()
	if s.IsZero() || fn == nil {
		return
	}
	// TODO(mygo 1.0): c.OnWindowShortcut is gone: ui.Shortcut(mods, key, fn), for as long as the component is shown
	c.OnWindowShortcut(s.Mods, s.Key, fn)
}

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// OnHandle runs fn when the shortcut is pressed while the control bound to h,
// or something inside it, has focus. The control must be built and enabled in
// the current pass.
func (s Shortcut) OnHandle(h *ui.Handle, fn func()) {
	if s.IsZero() || h == nil || fn == nil {
		return
	}
	h.OnShortcut(s.Mods, s.Key, fn)
}
