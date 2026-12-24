package account

import (
	"context"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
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
	var check func(context.Context) error
	if v.hooks.SignOutBlock != nil {
		check = v.hooks.SignOutBlock()
	}
	if check == nil {
		v.commit(func() { v.openRemoval(prompt) })
		return
	}
	v.askSeq++
	asked := v.askSeq
	v.commit(func() { v.busy = true })
	go func() {
		blocked := check(context.Background())
		v.postUI(func() {
			v.busy = false
			switch {
			case asked != v.askSeq:
			case blocked != nil:
				v.cacheRemovalError = blocked
			case v.removalPromptFor() == prompt:
				v.openRemoval(prompt)
			}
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
		panel.Key("remove-confirm-modal").Role(ui.RoleAlertDialog).Label(prompt.heading())
		dialogHeading(prompt.heading())
		ui.Text(removalBody)
		dialogButtons(func() {
			ui.Button("Cancel").Key("cancel-removal").
				AutoFocus().
				OnClick(v.DeclineRemoval)
			dangerSoftButton("confirm-removal", prompt.action()).
				OnClick(v.ConfirmRemoval)
		})
	})
	ui.Watch(v.removalPrompt.Get, func(shown, _ removalPrompt) {
		if shown == (removalPrompt{}) {
			v.DeclineRemoval()
		}
	})
}

// dangerSoftButton is the action of a confirmation that removes data: red text
// on a pale red fill, so it never looks like the default.
func dangerSoftButton(key, label string) ui.Element {
	p := theme.Of()
	fill := s.Background(p.DangerSoft.Over(p.Card))
	return ui.Button(label).Key(key).
		Style(fill, s.TextColor(p.Danger.Base), s.BorderWidth(1), s.BorderColor(p.Danger.Base.Alpha(0.4)),
			s.Hover(fill), s.Pressed(fill))
}
