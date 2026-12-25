package mail

import (
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

// dialogSignal returns the open signal of a dialog that shows while open holds.
// Escape, a press outside and a closing button run dismissed, which decides: if
// open still holds, the dialog stays.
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

// dialog builds its content anew each time it opens, in the panel every
// dialog of the app shares.
func (v *View) dialog(id string, open func() bool, dismissed, build func()) {
	ui.Dialog(v.dialogSignal(open, dismissed), func(panel ui.Element) {
		components.ConfirmPanel(panel).Key(id)
		build()
	})
}

// confirmAction is the button of a confirmation that does the work.
type confirmAction struct {
	label string
	// destructive gives the button the soft red of an action that removes data.
	destructive bool
	onClick     func()
}

// confirmSpec is a question before a write. Escape, a press outside and the
// cancel button run dismissed, as for [View.dialogSignal].
type confirmSpec struct {
	open      func() bool
	dismissed func()
	title     func() string
	message   func() string
	cancel    string
	action    confirmAction
}

// confirm asks before a write, in the look of the app's other confirmations.
// Cancel has the focus, and so does a plain action, as Enter then does what the
// question says. A removal never has it. The action runs only from its own
// button.
func (v *View) confirm(q confirmSpec) {
	title, message, action := q.title, q.message, q.action
	shown := v.dialogSignal(q.open, q.dismissed)
	ui.Dialog(shown, func(panel ui.Element) {
		components.ConfirmPanel(panel).Role(ui.RoleAlertDialog).Label(live(v, title)).Description(live(v, message))
		components.DialogHeading(live(v, title))
		components.DialogBody(live(v, message))
		components.DialogButtons(func() {
			cancelButton := components.DialogCancelButton(q.cancel).OnClick(func() { shown.Set(false) })
			var do ui.Element
			if action.destructive {
				do = components.DialogDangerButton(action.label)
				cancelButton.AutoFocus()
			} else {
				do = components.DialogPrimaryButton(action.label).AutoFocus()
			}
			do.OnClick(func() {
				shown.Set(false)
				action.onClick()
			})
		})
	})
}

// alert puts the focus on the last button that is not destructive.
func (v *View) alert(open func() bool, dismissed func(), title, message func() string, buttons ...ui.AlertButton) {
	ui.AlertDialog(v.dialogSignal(open, dismissed), live(v, title), live(v, message), buttons...)
}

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
