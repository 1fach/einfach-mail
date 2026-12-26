package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// confirmWidth is the width of a confirmation at the usual text size.
const confirmWidth float32 = 440

// UnsavedMessageNotice explains that confirming closes an unsaved composer
// without saving it, as a sign-out does.
const UnsavedMessageNotice = "The message you are writing is closed and not saved."

// UnsavedEventNotice explains that confirming closes an event being edited
// without saving it. Shared by Sign out and Window close, as UnsavedMessageNotice.
const UnsavedEventNotice = "The event you are editing is closed and not saved."

// UnsavedMailAndEventNotice is UnsavedMessageNotice for a message and an event
// that both hold unsaved input.
const UnsavedMailAndEventNotice = "The message and event you are working on are closed and not saved."

// KeptMessageNotice explains that closing the window ends the app, which keeps
// the message being written in its encrypted cache for the next start.
const KeptMessageNotice = "The message you are writing is kept on this computer. Einfach Mail offers it again when it starts."

// KeptMailAndUnsavedEventNotice is the window-close question for a message that
// the next start offers again and an event that is closed and not saved.
const KeptMailAndUnsavedEventNotice = "The message you are writing is kept on this computer, but the event you are editing is closed and not saved."

// dialogRise is how far below its place a dialog's panel starts.
const dialogRise float32 = 6

var dialogMotion = theme.OpenClose(ui.Transition{Opacity: true, Pose: true})

// DialogMotion brings the panel of a ui.Dialog or ui.DialogFor in with a fade
// and a small rise, and takes it out with a fade. MyGo fades the scrim with the
// panel, and what leaves takes no input and no focus. Where the desktop asks
// for less motion the panel does not rise.
func DialogMotion() s.Attr {
	return s.Of(ui.Animate(dialogMotion), s.Enter(s.Opacity(0), s.Y(dialogRise)), s.Exit(s.Opacity(0)))
}

// ConfirmPanel gives the panel of a small confirmation, one that a ui.DialogFor
// shows over a window, its size, padding, corners, gap and hairline.
func ConfirmPanel(panel ui.Element) ui.Element {
	return panel.Style(
		s.Width(theme.Length(confirmWidth)), s.MaxWidth(s.Fill),
		s.Padding(theme.SpaceXL), s.Gap(theme.SpaceM),
		s.Radius(theme.RadiusL), s.BorderWidth(1), s.BorderColor(theme.Of().HairlineStrong),
		DialogMotion(),
	)
}

// DialogHeading is the question a confirmation asks, which names the dialog. A
// title that follows state is a function, as for [ui.Text].
func DialogHeading[T ui.StringValue](title T) ui.Element {
	return ui.Text(title).
		Style(s.FontSize(theme.Subhead), s.FontWeight(s.Semibold)).
		Role(ui.RoleHeading).
		Level(2)
}

// DialogBodyLook is the text of a confirmation under its question.
func DialogBodyLook() s.Attr {
	return s.Of(s.FontSize(theme.Body), s.LineHeight(theme.LineBody))
}

// DialogBody is a paragraph under the question. Use [Sentence] with
// [DialogBodyLook] when a name in it is strong.
func DialogBody[T ui.StringValue](text T) ui.Element {
	return ui.Text(text).Style(DialogBodyLook())
}

// DialogButtons is the row of a confirmation's buttons, the action last.
func DialogButtons(build func()) {
	ui.Row().Style(s.Gap(theme.SpaceS), s.Wrap(true), s.Justify(s.End), s.PaddingTop(theme.SpaceS)).Children(build)
}

// dialogButtonLook gives the buttons of a confirmation one height, so Cancel and
// the action sit level whatever their labels. The design draws a 1 px border
// inside the padding, and MyGo draws it outside, so the padding is one less.
func dialogButtonLook(weight s.Weight, pad float32) s.Attr {
	return s.Of(
		s.Height(theme.Length(theme.ControlHeight)), s.Padding(0, pad-1),
		s.FontSize(theme.Body), s.FontWeight(weight), theme.QuickColors,
	)
}

// DialogCancelButton is the button that keeps everything as it is. A label that
// follows state is a function, as for [ui.Button].
func DialogCancelButton[T ui.StringValue](label T) ui.Element {
	return ui.Button(label).Style(dialogButtonLook(s.Medium, theme.SpaceM), s.BorderColor(theme.Of().HairlineStrong))
}

// DialogPrimaryButton is the action of a confirmation. A label that follows
// state is a function, as for [ui.PrimaryButton].
func DialogPrimaryButton[T ui.StringValue](label T) ui.Element {
	return ui.PrimaryButton(label).Style(dialogButtonLook(s.Semibold, theme.SpaceL))
}

// DialogDangerButton is the action of a confirmation that removes data: red
// text on a pale red fill, so it never looks like the default.
func DialogDangerButton(label string) ui.Element {
	p := theme.Of()
	fill := s.Background(p.DangerSoft.Over(p.Card))
	return ui.Button(label).
		Style(fill, dialogButtonLook(s.Semibold, theme.SpaceL), s.TextColor(p.Danger.Base), s.BorderWidth(1),
			s.BorderColor(p.Danger.Base.Alpha(0.4)), s.Hover(fill), s.Pressed(fill))
}
