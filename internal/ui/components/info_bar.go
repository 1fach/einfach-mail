package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// toneGlyphs are small icons, drawn in the tone color. They are decorations:
// the bar's message is what assistive technology reads.
var toneGlyphs = map[theme.Tone]*ui.SVG{
	theme.ToneInfo:    icons.Info,
	theme.ToneSuccess: icons.CheckCircle,
	theme.ToneWarning: icons.Warning,
	theme.ToneError:   icons.XCircle,
}

// glyphFor returns the icon of a tone; an unknown tone reads as informational,
// as its colors do.
func glyphFor(tone theme.Tone) *ui.SVG {
	if g, ok := toneGlyphs[tone]; ok {
		return g
	}
	return toneGlyphs[theme.ToneInfo]
}

// InfoBarSpec describes a tinted message bar that reports the state of an
// operation or a setting.
type InfoBarSpec struct {
	// ID is unique among siblings and keys the bar. It never changes.
	ID string
	// Tone sets the colors and the icon.
	Tone theme.Tone
	// Message is the text of the bar.
	Message string
	// Alert makes the bar an assertive alert that screen readers read at
	// once. Without it the bar is a polite status.
	Alert bool
	// AccessibleLabel names the bar with text other than its message.
	AccessibleLabel string
	// ActionLabel and OnAction add one button after the message, for the
	// single step that resolves the notice. Both must be set.
	ActionLabel string
	OnAction    func()
}

func (b InfoBarSpec) hasAction() bool { return b.ActionLabel != "" && b.OnAction != nil }

func (b InfoBarSpec) role() ui.AccessRole {
	if b.Alert {
		return ui.RoleAlert
	}
	return ui.RoleStatus
}

// InfoBar builds a message with a tone icon on a tinted surface and a border
// of the tone. The bar cannot be dismissed. The message keeps the text color
// of the theme, so it has the contrast of ordinary text on the tint.
//
// The bar stays in place while what spec returns changes, so a screen reader
// hears the new message. Show an optional notice with [ui.Show].
func InfoBar(spec func() InfoBarSpec) ui.Element {
	tone := func() theme.Tone { return spec().Tone }
	bar := ui.Row().Key(ui.Untrack(spec).ID).
		Label(func() string { return spec().AccessibleLabel }).
		Style(
			s.Padding(theme.SpaceM, theme.SpaceL), s.Gap(theme.SpaceM), s.Align(s.Center),
			s.BorderWidth(1), s.Radius(theme.RadiusCard),
			s.Background(func() s.Color { return infoBarFill(tone()) }),
			s.BorderColor(func() s.Color { return theme.Of().StatusColors(tone()).Border }),
		)
	follow(func() ui.AccessRole { return spec().role() }, func(role ui.AccessRole) { bar.Role(role) })
	return bar.Children(func() {
		ui.Icon(func() *ui.SVG { return glyphFor(tone()) }).Style(
			s.FontSize(theme.Subtitle),
			s.TextColor(func() s.Color { return theme.Of().StatusColors(tone()).Icon }),
		)
		ui.Text(func() string { return spec().Message }).Style(
			s.Grow(1),
			s.TextColor(func() s.Color { return theme.Of().StatusColors(tone()).Text }),
		)
		ui.Show(func() bool { return spec().hasAction() }, func() {
			ui.Button(func() string { return spec().ActionLabel }).
				Key(ui.Untrack(spec).ID + "-action").
				OnClick(func() {
					if now := spec(); now.hasAction() {
						now.OnAction()
					}
				})
		})
	})
}

// infoBarFills holds the fill of each tone. The tint is translucent; it is
// composited so it reads the same over any surface a page puts the bar on.
var infoBarFills = func() map[theme.Tone]s.Color {
	p := theme.Of()
	fills := map[theme.Tone]s.Color{}
	for tone := range toneGlyphs {
		fills[tone] = p.StatusColors(tone).Background.Over(p.Content)
	}
	return fills
}()

func infoBarFill(tone theme.Tone) s.Color {
	if fill, ok := infoBarFills[tone]; ok {
		return fill
	}
	return infoBarFills[theme.ToneInfo]
}
