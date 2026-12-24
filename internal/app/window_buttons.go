package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

// desktopButtons is what the desktop says about the buttons of its title
// bars. mygo.Theme is the one in the app.
type desktopButtons interface {
	WindowButtons() mygo.WindowButtons
	OnUpdated(fn func()) (off func())
}

// windowButtonsState is the caption buttons a window draws. It starts with all
// three.
type windowButtonsState struct {
	*ui.Signal[components.CaptionButtons]
}

func newWindowButtonsState() *windowButtonsState {
	return &windowButtonsState{ui.NewSignal(components.CaptionButtons{Minimize: true, Maximize: true, Close: true})}
}

// captionButtonsOf keeps the buttons our title bar has. It draws them at the
// right in its own order, wherever the desktop puts them.
func captionButtonsOf(wb mygo.WindowButtons) components.CaptionButtons {
	return components.CaptionButtons{
		Minimize: wb.Has("minimize"),
		Maximize: wb.Has("maximize"),
		Close:    wb.Has("close"),
	}
}

// sync takes the desktop's buttons now. Call it before the window's view
// exists, so the first frame is right.
func (s *windowButtonsState) sync(desktop desktopButtons) {
	s.Set(captionButtonsOf(desktop.WindowButtons()))
}

// follow keeps the state in line with the desktop until off is called. The
// desktop tells on the main thread, so the change reaches the view through
// win.
func (s *windowButtonsState) follow(win interface{ Update(fn func()) }, desktop desktopButtons) (off func()) {
	return desktop.OnUpdated(func() {
		buttons := captionButtonsOf(desktop.WindowButtons())
		win.Update(func() { s.Set(buttons) })
	})
}

// buttonsWindow is a window whose title bar draws the desktop's buttons.
type buttonsWindow interface {
	Update(fn func())
	OnClosed(fn func()) (off func())
}

// openFollowingDesktop opens a window whose title bar has the desktop's
// buttons from its first frame and follows them until the window closes.
func openFollowingDesktop[W buttonsWindow](buttons *windowButtonsState, desktop desktopButtons, open func() W) W {
	buttons.sync(desktop)
	win := open()
	win.OnClosed(buttons.follow(win, desktop))
	return win
}
