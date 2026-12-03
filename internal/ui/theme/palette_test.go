package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPaletteTokensMatchTheFluentThemeFile(t *testing.T) {
	tests := []struct {
		name    string
		palette Palette
		want    map[string]struct{ got, want ui.Color }
	}{
		{
			name:    "light",
			palette: Light(),
			want: map[string]struct{ got, want ui.Color }{
				"window":      {Light().Window, ui.Hex("#F9F9F9")},
				"navigation":  {Light().Navigation, ui.Hex("#F3F3F3")},
				"card":        {Light().Card, ui.Hex("#FFFFFF")},
				"elevated":    {Light().Elevated, ui.Hex("#FCFCFC")},
				"divider":     {Light().Divider, ui.Hex("#E5E5E5")},
				"control":     {Light().ControlBorder, ui.Hex("#8A8A8A")},
				"text":        {Light().Text, ui.Hex("#1B1B1B")},
				"muted":       {Light().TextMuted, ui.Hex("#5F5F5F")},
				"primary":     {Light().Primary, ui.Hex("#005FB8")},
				"ring":        {Light().Ring, ui.Hex("#00264D")},
				"list active": {Light().ListActive, ui.Hex("#005FB81F")},
				"overlay":     {Light().Overlay, ui.Hex("#0000004D")},
				"warning":     {Light().Warning.Base, ui.Hex("#9D5D00")},
				"danger":      {Light().Danger.Base, ui.Hex("#C42B1C")},
			},
		},
		{
			name:    "dark",
			palette: Dark(),
			want: map[string]struct{ got, want ui.Color }{
				"window":      {Dark().Window, ui.Hex("#282828")},
				"navigation":  {Dark().Navigation, ui.Hex("#202020")},
				"card":        {Dark().Card, ui.Hex("#2F2F2F")},
				"elevated":    {Dark().Elevated, ui.Hex("#2C2C2C")},
				"divider":     {Dark().Divider, ui.Hex("#3B3B3B")},
				"control":     {Dark().ControlBorder, ui.Hex("#9A9A9A")},
				"text":        {Dark().Text, ui.Hex("#FFFFFF")},
				"muted":       {Dark().TextMuted, ui.Hex("#C8C8C8")},
				"primary":     {Dark().Primary, ui.Hex("#60CDFF")},
				"ring":        {Dark().Ring, ui.Hex("#70D3FF")},
				"list active": {Dark().ListActive, ui.Hex("#60CDFF24")},
				"overlay":     {Dark().Overlay, ui.Hex("#0000004D")},
				"warning":     {Dark().Warning.Base, ui.Hex("#FCE100")},
				"danger":      {Dark().Danger.Base, ui.Hex("#FF99A4")},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.palette.Dark != (tc.name == "dark") {
				t.Errorf("Dark = %v", tc.palette.Dark)
			}
			for token, pair := range tc.want {
				if pair.got != pair.want {
					t.Errorf("%s = %+v, want %+v", token, pair.got, pair.want)
				}
			}
		})
	}
}

func TestForPicksThePaletteByAppearance(t *testing.T) {
	if got := For(false); got.Dark || got.Window != Light().Window {
		t.Errorf("For(false) = dark %v window %+v", got.Dark, got.Window)
	}
	if got := For(true); !got.Dark || got.Window != Dark().Window {
		t.Errorf("For(true) = dark %v window %+v", got.Dark, got.Window)
	}
}

func TestPaletteTextAndControlsKeepTheirContrast(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		name := "light"
		if p.Dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			surfaces := map[string]ui.Color{
				"window":     p.Window,
				"navigation": p.Navigation,
				"content":    p.Content,
				"card":       p.Card,
				"elevated":   p.Elevated,
			}
			for surface, bg := range surfaces {
				assertContrast(t, "text on "+surface, p.Text, bg, 4.5)
				assertContrast(t, "muted text on "+surface, p.TextMuted, bg, 4.5)
			}
			assertContrast(t, "accent text on content", p.TextAccent, p.Content, 4.5)
			assertContrast(t, "text on selected row", p.Text, p.ListActive.Over(p.Content), 4.5)
			assertContrast(t, "muted text on selected navigation item", p.TextMuted, p.ListActive.Over(p.Navigation), 4.5)
			assertContrast(t, "on-primary on primary", p.OnPrimary, p.Primary, 4.5)
			assertContrast(t, "on-primary on primary hover", p.OnPrimary, p.PrimaryHover, 4.5)
			assertContrast(t, "on-primary on primary pressed", p.OnPrimary, p.PrimaryPressed, 4.5)
			assertContrast(t, "control outline on content", p.ControlBorder, p.Content, 3)
			assertContrast(t, "control outline on card", p.ControlBorder, p.Card, 3)
			assertContrast(t, "focus ring on content", p.Ring, p.Content, 3)
			assertContrast(t, "focus ring on navigation", p.Ring, p.Navigation, 3)
			for tone, status := range map[string]Status{
				"info": p.Info, "success": p.Success, "warning": p.Warning, "danger": p.Danger,
			} {
				assertContrast(t, tone+" icon on content", status.Base, p.Content, 3)
				assertContrast(t, tone+" on-base text", status.OnBase, status.Base, 4.5)
			}
		})
	}
}

func assertContrast(t *testing.T, name string, fg, bg ui.Color, min float64) {
	t.Helper()
	if got := ContrastRatio(fg, bg); got < min {
		t.Errorf("%s: contrast %.2f:1, want at least %.1f:1", name, got, min)
	}
}

func TestContrastRatioMatchesWCAGReferenceValues(t *testing.T) {
	black, white := ui.RGB(0, 0, 0), ui.RGB(255, 255, 255)
	tests := []struct {
		name   string
		fg, bg ui.Color
		want   float64
	}{
		{name: "black on white", fg: black, bg: white, want: 21},
		{name: "white on black", fg: white, bg: black, want: 21},
		{name: "same color", fg: white, bg: white, want: 1},
		{name: "translucent black over white is gray", fg: ui.RGBA(0, 0, 0, 0.5), bg: white, want: 4.0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ContrastRatio(tc.fg, tc.bg)
			if got < tc.want-0.05 || got > tc.want+0.05 {
				t.Errorf("ContrastRatio = %.3f, want %.2f", got, tc.want)
			}
		})
	}
}
