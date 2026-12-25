package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (p Palette) UITheme() *ui.Theme {
	t := ui.LightTheme()
	if p.dark {
		t = ui.DarkTheme()
	}
	t.Dark = p.dark
	t.Background = p.Content
	t.Font = fontFamily
	// The design's button is a card-colored face that washes with the hover and
	// active tints. MyGo uses Surface for inputs too, and Border for both, so
	// the outline stays the 3:1 ControlBorder.
	t.Surface = p.Card
	t.SurfaceHover = p.ListHover.Over(p.Card)
	t.SurfacePressed = p.Active.Over(p.Card)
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

// fontFamily is the design's type family. MyGo falls back to the system font
// where it is not installed.
const fontFamily = "Adwaita Sans"

type Appearance int

const (
	AppearanceSystem Appearance = iota
	AppearanceLight
	AppearanceDark
)

// IsDark reports whether the window shows the dark theme. Read it in a binding,
// which follows it. Colors need no such check: those of [Of] follow the theme.
func IsDark() bool { return ui.Current().Theme().Dark }

// Install gives the window the Hybrid theme and returns its tokens. Call it
// once, at the top of the root view. While translucent is true and the window
// shows a vibrancy material, the root is transparent so the material shows
// behind the navigation surface. Content panes stay opaque.
func Install(appearance func() Appearance, translucent func() bool) Palette {
	c := ui.Current()
	started := false
	ui.Effect(func() {
		if started {
			// A new appearance or text size shows in one frame, whatever fades or
			// moves. The first run is the window's start and no change.
			c.DisableAnimations()
		}
		started = true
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

// Translucent is true only when the user enabled it and the window has a
// vibrancy material. Read it in a binding, which follows the material.
func Translucent(enabled bool) bool {
	return enabled && ui.Current().Vibrancy().Get()
}

// NavigationTint is the navigation fill over a vibrancy material: translucent
// enough to show it while the text stays readable. Without a material use the
// opaque Navigation.
func (p Palette) NavigationTint() s.Color {
	return p.Navigation.Alpha(NavigationTintOpacity)
}

type Tone int

const (
	ToneInfo Tone = iota
	ToneSuccess
	ToneWarning
	ToneError
)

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

type StatusColors struct {
	// Background is a light tint of the tone, drawn behind the message.
	// It is translucent, so composite it over the surface it sits on.
	Background s.Color
	Border     s.Color
	Icon       s.Color
	// Text is the primary text color, which keeps its contrast on the tint.
	Text s.Color
}

func (p Palette) StatusColors(tone Tone) StatusColors {
	status, soft := p.Info, p.InfoSoft
	switch tone {
	case ToneSuccess:
		status, soft = p.Success, p.SuccessSoft
	case ToneWarning:
		status, soft = p.Warning, p.WarningSoft
	case ToneError:
		status, soft = p.Danger, p.DangerSoft
	case ToneInfo:
	}
	return StatusColors{
		Background: soft,
		Border:     status.Base,
		Icon:       status.Base,
		Text:       p.Text,
	}
}
