package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// UITheme returns a MyGo theme built from the light or the dark palette.
// Widgets take their colors, corner radius, spacing unit, font size and focus
// ring from it.
func (p Palette) UITheme() *ui.Theme {
	t := ui.LightTheme()
	if p.dark {
		t = ui.DarkTheme()
	}
	t.Dark = p.dark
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
	// MyGo fades the accent to gray in an unfocused window. Here it stays:
	// beside a tiled window, faded buttons and links would look disabled.
	t.InactiveAccent = p.Primary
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

// Appearance is whether the interface is light or dark.
type Appearance int

// Appearances of the interface. The zero value follows the system.
const (
	AppearanceSystem Appearance = iota
	AppearanceLight
	AppearanceDark
)

// IsDark reports whether the window shows the dark theme. Read it in a binding,
// which follows it. Colors need no such check: those of [Of] follow the theme.
func IsDark() bool { return ui.Current().Theme().Dark }

// Install gives the window the Hybrid theme and returns its tokens. Call it
// once, at the top of the root view. The window then follows appearance, the
// system's light or dark setting, the desktop's text size and translucent.
//
// While translucent is true and the window shows a vibrancy material, the root
// is transparent so that the material shows behind the navigation surface.
// Content panes stay opaque.
func Install(appearance func() Appearance, translucent func() bool) Palette {
	c := ui.Current()
	ui.Effect(func() {
		size := ui.Preferences{TextScale: c.Preferences().TextScale}
		light, dark := Light().UITheme().WithPreferences(size), Dark().UITheme().WithPreferences(size)
		// SetThemes, unlike SetTheme, keeps following the system's setting.
		switch appearance() {
		case AppearanceLight:
			c.SetThemes(light, light)
		case AppearanceDark:
			c.SetThemes(dark, dark)
		case AppearanceSystem:
			c.SetThemes(light, dark)
		}
	})
	c.Root().Style(s.Dynamic(func() s.Attr {
		if Translucent(translucent()) {
			return s.Background(s.Transparent)
		}
		return s.Attr{}
	}))
	return Of()
}

// Translucent reports whether the navigation surface should let the window's
// vibrancy material show: the user enabled it and the window has a material.
// Read it in a binding, which follows the material.
func Translucent(enabled bool) bool {
	return enabled && ui.Current().Vibrancy().Get()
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
