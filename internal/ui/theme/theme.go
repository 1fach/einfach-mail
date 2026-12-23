package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// UITheme returns a MyGo theme built from the palette. Widgets that read
	// c.Theme() take their colors, corner radius, spacing unit, font size and
	// focus ring from it.
)

func (p Palette) UITheme() *ui.Theme {
	t := ui.LightTheme()
	if p.Dark {
		t = ui.DarkTheme()
	}
	t.Dark = p.Dark
	t.Background = p.Content
	t.Surface = p.Secondary
	t.SurfaceHover = p.SecondaryHover
	t.SurfacePressed = p.SecondaryPressed
	t.Border = p.ControlBorder
	t.Text = p.Text
	t.TextMuted = p.TextMuted
	t.Accent = p.Primary
	t.AccentHover = p.PrimaryHover
	t.AccentPressed = p.PrimaryPressed
	t.AccentText = p.OnPrimary
	t.Danger = p.Danger.Base
	t.Warning = p.Warning.Base
	t.Success = p.Success.Base
	t.Selection = p.Primary.Alpha(0.3)
	t.Focus = p.Ring
	t.FocusRingWidth = FocusRingWidth
	t.FocusRingOffset = FocusRingOffset
	t.Radius = RadiusControl
	t.Spacing = SpaceXS
	t.FontSize = fontBody
	return t
}

// Of returns the palette of the theme the view is built with, so a component
// follows the light or dark appearance of the window, or of the [ui.Themed]
// region it sits in.
func Of() Palette {
	c := ui.Current()
	return For(c.Theme().Dark)
}

// Install gives the window the Fluent theme for its current appearance and
// text size, and returns its palette. Call it at the top of the root view, on
// every build: MyGo restores the system theme at the start of each frame, so
// the call follows a change of the system's light or dark setting and of its
// text size.
//
// When translucent is true and the window shows a vibrancy material
// (Context.Vibrancy), the root is made transparent so that the material shows
// behind the navigation surface. Content panes stay opaque.
func Install(translucent bool) Palette {
	c := ui.Current()
	p := Of()
	c.SetTheme(p.UITheme().WithPreferences(textSize()))
	if Translucent(translucent) {
		c.Root().Style(s.Background(s.Transparent))
	}
	return p
}

// Translucent reports whether the navigation surface should let the window's
// vibrancy material show: the user enabled it and the window has a material.
func Translucent(enabled bool) bool {
	c := ui.Current()
	// TODO(mygo 1.0): c.Vibrancy() returns a ui.Reader[bool] in 1.0: read it with Get in a binding to follow it
	return enabled && c.Vibrancy()
}

// NavigationTint returns the navigation fill for a window that shows a vibrancy
// material: the Navigation color at [NavigationTintOpacity], so the material
// shows through while the text stays readable. Without a material use the
// opaque Navigation field.
func (p Palette) NavigationTint() s.Color {
	return p.Navigation.Alpha(NavigationTintOpacity)
}

// Tone is the meaning a status message carries.
type Tone int

// Tones of a status message.
const (
	ToneInfo Tone = iota
	ToneSuccess
	ToneWarning
	ToneError
)

// String returns the lower-case name of the tone.
func (t Tone) String() string {
	switch t {
	case ToneInfo:
		return "info"
	case ToneSuccess:
		return "success"
	case ToneWarning:
		return "warning"
	case ToneError:
		return "error"
	default:
		return "unknown"
	}
}

// StatusColors are the colors of one status message.
type StatusColors struct {
	// Background is a light tint of the tone, drawn behind the message.
	// It is translucent; composite it over the surface it sits on.
	Background s.Color
	// Border and Icon are the full-strength tone.
	Border s.Color
	Icon   s.Color
	// Text is the primary text color, which keeps its contrast on the tint.
	Text s.Color
}

// StatusColors returns the colors for tone. An unknown tone reads as
// informational.
func (p Palette) StatusColors(tone Tone) StatusColors {
	status := p.Info
	switch tone {
	case ToneSuccess:
		status = p.Success
	case ToneWarning:
		status = p.Warning
	case ToneError:
		status = p.Danger
	case ToneInfo:
	}
	return StatusColors{
		Background: status.Base.Alpha(StatusTintOpacity),
		Border:     status.Base,
		Icon:       status.Base,
		Text:       p.Text,
	}
}

// textSize is the part of the desktop's preferences the app follows: the text
// size. The accent and the high contrast setting stay with the Fluent palette.
func textSize() ui.Preferences {
	c := ui.Current()
	return ui.Preferences{TextScale: c.Preferences().TextScale}
}
