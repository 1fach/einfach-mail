package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

// dialogSignal returns the open signal of a dialog that shows while open holds.
// Escape, a press outside and a button that closes the dialog run dismissed,
// which decides: a dialog dismissed leaves open stays as it was.
func (v *View) dialogSignal(open func() bool, dismissed func()) *ui.Signal[bool] {
	shown := ui.NewSignal(false)
	isOpen, dismiss := live(v, open), v.act(dismissed)
	ui.Watch(derive(v, open).Get, func(on, _ bool) { shown.Set(on) })
	ui.Watch(shown.Get, func(on, _ bool) {
		if on || !isOpen() {
			return
		}
		dismiss()
		shown.Set(isOpen())
	})
	return shown
}

// dialog shows a modal dialog while open holds. build makes its content each
// time it opens.
func (v *View) dialog(id string, open func() bool, dismissed, build func()) {
	build = v.here(build)
	ui.Dialog(v.dialogSignal(open, dismissed), func(panel ui.Element) {
		panel.Key(id)
		build()
	})
}

// alert asks for confirmation while open holds. The focus is on the last button
// that is not destructive.
func (v *View) alert(open func() bool, dismissed func(), title, message func() string, buttons ...ui.AlertButton) {
	ui.AlertDialog(v.dialogSignal(open, dismissed), live(v, title), live(v, message), buttons...)
}

func dialogHeading(title string) {
	ui.Text(title).
		Style(s.FontSize(theme.Subtitle), s.FontWeight(s.Bold)).
		Role(ui.RoleHeading).Level(2)
}

func dialogButtons(build func()) {
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End)).Children(build)
}

// notice shows the bar that spec gives while spec reports true. The bar's action
// runs as a handler.
func (v *View) notice(spec func() (components.InfoBarSpec, bool)) {
	v.show(func() bool {
		_, visible := spec()
		return visible
	}, func() {
		var last components.InfoBarSpec
		components.InfoBar(live(v, func() components.InfoBarSpec {
			if bar, visible := spec(); visible {
				bar.OnAction = v.act(bar.OnAction)
				last = bar
			}
			return last
		}))
	})
}
