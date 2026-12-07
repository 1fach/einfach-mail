package components

import (
	"github.com/egoist/mygo/ui"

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
	// ID is unique among siblings and keys the bar.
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

// InfoBar builds a message with a tone icon on a tinted surface and a border
// of the tone. The bar cannot be dismissed. The message keeps the text color
// of the theme, so it has the contrast of ordinary text on the tint.
func InfoBar(c *ui.Context, s InfoBarSpec) ui.Element {
	p := theme.Of(c)
	colors := p.StatusColors(s.Tone)
	role := ui.RoleStatus
	if s.Alert {
		role = ui.RoleAlert
	}
	// The tint is translucent; composite it so it reads the same over any
	// surface a page puts the bar on.
	fill := colors.Background.Over(p.Content)

	bar := ui.Row(c.Key(s.ID)).
		Padding(theme.SpaceM, theme.SpaceL).
		Gap(theme.SpaceM).
		AlignItems(ui.Center).
		Background(fill).
		Border(1, colors.Border).
		Radius(theme.RadiusCard).
		Role(role)
	if s.AccessibleLabel != "" {
		bar.Label(s.AccessibleLabel)
	}
	return bar.Children(func() {
		ui.Icon(c, glyphFor(s.Tone)).FontSize(theme.Subtitle(c)).TextColor(colors.Icon)
		ui.Text(c, s.Message).Grow(1).TextColor(colors.Text)
		if s.ActionLabel != "" && s.OnAction != nil {
			ui.Button(c.Key(s.ID+"-action"), s.ActionLabel).OnClick(s.OnAction)
		}
	})
}
