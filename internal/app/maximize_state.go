package app

import "github.com/egoist/mygo/ui"

type maximizeSource interface {
	IsMaximized() bool
	OnMaximize(fn func()) (off func())
	OnUnmaximize(fn func()) (off func())
	OnRestore(fn func()) (off func())
	Update(fn func())
}

// maximizeState is false until the window exists.
type maximizeState struct{ *ui.Signal[bool] }

func newMaximizeState() *maximizeState { return &maximizeState{ui.NewSignal(false)} }

// follow keeps the state in line with win, which may start maximized.
func (m *maximizeState) follow(win maximizeSource) {
	update := func() { win.Update(func() { m.Set(win.IsMaximized()) }) }
	win.OnMaximize(update)
	win.OnUnmaximize(update)
	win.OnRestore(update)
	update()
}
