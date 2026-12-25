package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// confirmWidth is the width of a confirmation at the usual text size.
const confirmWidth float32 = 440

// ConfirmPanel gives the panel of a small confirmation, one that a ui.DialogFor
// shows over a window, its size, padding, corners, gap and hairline.
func ConfirmPanel(panel ui.Element) ui.Element {
	return panel.Style(
		s.Width(theme.Length(confirmWidth)), s.MaxWidth(s.Fill),
		s.Padding(theme.SpaceXL), s.Gap(theme.SpaceM),
		s.Radius(theme.RadiusL), s.BorderWidth(1), s.BorderColor(theme.Of().HairlineStrong),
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
	ui.Row().Style(s.Gap(theme.SpaceS), s.Justify(s.End), s.PaddingTop(theme.SpaceS)).Children(build)
}

// DialogCancelButton is the button that keeps everything as it is. A label that
// follows state is a function, as for [ui.Button].
func DialogCancelButton[T ui.StringValue](label T) ui.Element {
	return ui.Button(label).Style(s.FontWeight(s.Medium), s.BorderColor(theme.Of().HairlineStrong))
}

// DialogPrimaryButton is the action of a confirmation. A label that follows
// state is a function, as for [ui.PrimaryButton].
func DialogPrimaryButton[T ui.StringValue](label T) ui.Element {
	return ui.PrimaryButton(label).Style(s.FontWeight(s.Semibold))
}

// DialogDangerButton is the action of a confirmation that removes data: red
// text on a pale red fill, so it never looks like the default.
func DialogDangerButton(label string) ui.Element {
	p := theme.Of()
	fill := s.Background(p.DangerSoft.Over(p.Card))
	return ui.Button(label).
		Style(fill, s.FontWeight(s.Semibold), s.TextColor(p.Danger.Base), s.BorderWidth(1),
			s.BorderColor(p.Danger.Base.Alpha(0.4)), s.Hover(fill), s.Pressed(fill))
}
