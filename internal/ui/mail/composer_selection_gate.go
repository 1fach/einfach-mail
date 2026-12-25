package mail

import "github.com/egoist/mygo/ui"

// selectionGate says when a selection is finished. Text formatting floats up by
// a selection only then, so it never jumps about under a drag or a held arrow
// key. It follows input events and no timer: a selection is settled once the
// pointer button that made it is up, and once the key that moved it is up.
type selectionGate struct {
	pointerDown *ui.Signal[bool]
	keyBusy     *ui.Signal[bool]
	// dismissed is the selection the person closed the popup on with Escape. It
	// comes back for any other selection.
	dismissed *ui.Signal[[2]int]
	// fromKey is true while the selection was made with the keyboard, which is
	// what the popup announces itself for. Only handlers read it.
	fromKey bool
}

func newSelectionGate() *selectionGate {
	return &selectionGate{
		pointerDown: ui.NewSignal(false),
		keyBusy:     ui.NewSignal(false),
		dismissed:   ui.NewSignal([2]int{-1, -1}),
	}
}

// settled is false from a press of the primary button until its release or
// cancel, which arrive even outside the editor, and from a key that moves the
// selection until any key is up.
func (g *selectionGate) settled() bool {
	return !g.pointerDown.Get() && !g.keyBusy.Get()
}

func (g *selectionGate) pointer(ev ui.PointerEvent) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button == 0 {
			// A key release that went elsewhere must not hold the gate on.
			g.keyBusy.Set(false)
			g.pointerDown.Set(true)
			g.fromKey = false
		}
	case ui.PointerRelease, ui.PointerCancel:
		g.pointerDown.Set(false)
	}
}

// keyDown holds the gate for a key that may extend the selection. A key whose
// release goes elsewhere, as Tab and Escape do, holds nothing.
func (g *selectionGate) keyDown(k ui.Key, m ui.Modifiers) {
	if movesSelection(k, m) {
		g.keyBusy.Set(true)
		g.fromKey = true
	}
}

func (g *selectionGate) keyUp() { g.keyBusy.Set(false) }

// command is a menu command, which is one step: Select All from the Edit menu
// has no key that comes up.
func (g *selectionGate) command() { g.keyBusy.Set(false) }

func (g *selectionGate) dismiss(anchor, caret int) { g.dismissed.Set([2]int{anchor, caret}) }

func (g *selectionGate) isDismissed(anchor, caret int) bool {
	return g.dismissed.Get() == [2]int{anchor, caret}
}

func movesSelection(k ui.Key, m ui.Modifiers) bool {
	switch k {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return true
	case ui.KeyA:
		return m&ui.Ctrl != 0
	}
	return false
}
