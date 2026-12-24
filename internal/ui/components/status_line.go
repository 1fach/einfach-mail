package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const statusLineGlyphSize float32 = 16

type StatusLineSpec struct {
	// ID is unique among siblings. It never changes.
	ID   string
	Tone theme.Tone
	// Busy shows a ring in place of the tone's glyph, for work that goes on.
	Busy    bool
	Message string
	// Alert makes screen readers read the line at once. Otherwise it is a polite
	// status.
	Alert bool
}

func (l StatusLineSpec) role() ui.AccessRole {
	if l.Alert {
		return ui.RoleAlert
	}
	return ui.RoleStatus
}

// StatusLine is one line of status inside the card or beside the field it is
// about: a glyph of the tone, or a ring while work goes on, and the message.
// The text keeps the primary color so it reads at 4.5:1 on the surface in both
// appearances, and only the glyph carries the tone. It stays in place while
// what spec returns changes, so a screen reader hears the new message, and its
// accessible name is the visible message. Show an optional line with [ui.Show].
func StatusLine(spec func() StatusLineSpec) ui.Element {
	tone := func() theme.Tone { return spec().Tone }
	line := ui.Row().Key(ui.Untrack(spec).ID).
		Label(func() string { return spec().Message }).
		Style(s.Gap(theme.SpaceM), s.Align(s.Center), s.NoShrink(true))
	follow(func() ui.AccessRole { return spec().role() }, func(role ui.AccessRole) { line.Role(role) })
	return line.Children(func() {
		size := theme.Length(statusLineGlyphSize)
		ui.Show(func() bool { return spec().Busy }, func() {
			ui.Spinner().Label("In progress").Style(
				s.Width(size), s.Height(size), s.NoShrink(true), s.TextColor(theme.Of().TextSubtle),
			)
		})
		ui.Show(func() bool { return !spec().Busy }, func() {
			ui.Icon(func() *ui.SVG { return glyphFor(tone()) }).Style(
				s.FontSize(size), s.NoShrink(true),
				s.TextColor(func() s.Color { return theme.Of().StatusColors(tone()).Icon }),
			)
		})
		ui.Text(func() string { return spec().Message }).Style(
			s.Grow(1), s.Shrink(1), s.MinWidth(0), s.FontSize(theme.Label), s.TextColor(theme.Of().Text),
		)
	})
}
