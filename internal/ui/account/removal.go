package account

import (
	"context"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/components"
)

type removalKind int

const (
	removalNone removalKind = iota
	// removalSignOut ends a connected account's sign-in.
	removalSignOut
	// removalSavedSignIn removes a saved sign-in that could not be restored.
	removalSavedSignIn
)

// removalPrompt is the confirmation before the saved sign-in and the local
// account data leave the device. It is comparable, so a dialog follows it.
type removalPrompt struct {
	kind removalKind
	// account names the account being signed out.
	account string
}

func (p removalPrompt) heading() string {
	if p.kind == removalSavedSignIn {
		return "Remove the saved sign-in?"
	}
	return "Sign out of " + p.account + "?"
}

func (p removalPrompt) action() string {
	if p.kind == removalSavedSignIn {
		return "Remove"
	}
	return "Sign out"
}

const removalBody = "The saved sign-in, the local mail and calendar, and your signature are removed from this device."

// unsavedMessageNotice is added while a composer holds input that is not saved.
const unsavedMessageNotice = "The message you are writing is closed and not saved."

func (v *View) holdsUnsavedInput() bool {
	return v.hooks.UnsavedInput != nil && v.hooks.UnsavedInput()
}

// removalPromptFor is the confirmation the current status offers, or the zero
// value when it offers none.
func (v *View) removalPromptFor() removalPrompt {
	if v.signOutLabel() == "" {
		return removalPrompt{}
	}
	if acc, ok := v.status.connectedAccount(); ok {
		return removalPrompt{kind: removalSignOut, account: acc.Profile.Label()}
	}
	return removalPrompt{kind: removalSavedSignIn}
}

// AskSignOut is what Sign out, Retry sign out and Remove saved sign-in do.
// Nothing is removed until the person confirms. An unresolved send that blocks
// the removal is said on the card, and no confirmation opens.
func (v *View) AskSignOut() {
	prompt := v.removalPromptFor()
	if prompt.kind == removalNone || !v.canSignOut() {
		return
	}
	check := v.signOutCheck()
	if check == nil {
		v.commit(func() { v.openRemoval(prompt) })
		return
	}
	v.askSeq++
	asked := v.askSeq
	v.runSignOutCheck(check, func(blocked error) {
		switch {
		case asked != v.askSeq:
		case blocked != nil:
			v.cacheRemovalError = blocked
		case v.removalPromptFor() == prompt:
			v.openRemoval(prompt)
		}
	})
}

// signOutCheck is the workspace's check for a refusal that is already known, or
// nil when it has none.
func (v *View) signOutCheck() func(context.Context) error {
	if v.hooks.SignOutBlock == nil {
		return nil
	}
	return v.hooks.SignOutBlock()
}

// runSignOutCheck runs check off the main thread, keeps the view busy meanwhile
// and calls decide with its result on the main thread.
func (v *View) runSignOutCheck(check func(context.Context) error, decide func(blocked error)) {
	v.commit(func() { v.busy = true })
	go func() {
		blocked := check(context.Background())
		v.postUI(func() {
			v.busy = false
			decide(blocked)
		})
	}()
}

// openRemoval shows the confirmation. A block said before is old by now, and
// the removal says it again if it still holds.
func (v *View) openRemoval(prompt removalPrompt) {
	v.cacheRemovalError = nil
	v.removal = prompt
}

// ConfirmRemoval signs out once. The dialog is gone before the removal starts,
// so a second press finds nothing to confirm.
func (v *View) ConfirmRemoval() {
	if v.removal.kind == removalNone {
		return
	}
	v.commit(func() { v.removal = removalPrompt{} })
	v.RequestSignOut()
}

// DeclineRemoval closes the confirmation and changes nothing. A check that is
// still running no longer opens one, so Settings can close at any time.
func (v *View) DeclineRemoval() {
	v.askSeq++
	if v.removal.kind == removalNone {
		return
	}
	v.commit(func() { v.removal = removalPrompt{} })
}

// buildRemovalDialog asks before Sign out or Remove saved sign-in removes
// anything. Cancel has the focus, and Escape or a press outside declines.
func (v *View) buildRemovalDialog() {
	ui.DialogFor(v.removalPrompt, func(prompt removalPrompt, panel ui.Element) {
		components.ConfirmPanel(panel).Key("remove-confirm-modal").Role(ui.RoleAlertDialog).Label(prompt.heading())
		components.DialogHeading(prompt.heading())
		components.DialogBody(removalBody)
		ui.Show(v.holdsUnsavedInput, func() { components.DialogBody(unsavedMessageNotice) })
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("cancel-removal").
				AutoFocus().
				OnClick(v.DeclineRemoval)
			components.DialogDangerButton(prompt.action()).Key("confirm-removal").
				OnClick(v.ConfirmRemoval)
		})
	})
	ui.Watch(v.removalPrompt.Get, func(shown, _ removalPrompt) {
		if shown == (removalPrompt{}) {
			v.DeclineRemoval()
		}
	})
}
