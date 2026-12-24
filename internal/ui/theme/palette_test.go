package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
)

func paletteName(p Palette) string {
	if p.dark {
		return "dark"
	}
	return "light"
}

func TestForPicksThePaletteByAppearance(t *testing.T) {
	if got := For(false); got.dark || got.Window != Light().Window {
		t.Errorf("For(false) = dark %v window %+v", got.dark, got.Window)
	}
	if got := For(true); !got.dark || got.Window != Dark().Window {
		t.Errorf("For(true) = dark %v window %+v", got.dark, got.Window)
	}
}

func TestPaletteTextAndControlsKeepTheirContrast(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		t.Run(paletteName(p), func(t *testing.T) {
			surfaces := map[string]s.Color{
				"window":     p.Window,
				"chrome":     p.Chrome,
				"navigation": p.Navigation,
				"list":       p.List,
				"content":    p.Content,
				"card":       p.Card,
				"elevated":   p.Elevated,
				"muted":      p.Muted,
				"input":      p.Input,
				"list head":  p.ListHead,
			}
			for surface, bg := range surfaces {
				assertContrast(t, "text on "+surface, p.Text, bg, 4.5)
				assertContrast(t, "muted text on "+surface, p.TextMuted, bg, 4.5)
				assertContrast(t, "subtle text on "+surface, p.TextSubtle, bg, 4.5)
			}
			assertContrast(t, "accent text on content", p.TextAccent, p.Content, 4.5)
			assertContrast(t, "accent text on card", p.TextAccent, p.Card, 4.5)
			assertContrast(t, "accent text on navigation", p.TextAccent, p.Navigation, 4.5)
			assertContrast(t, "text on selected row", p.Text, p.ListActive.Over(p.Content), 4.5)
			assertContrast(t, "text on selected list row", p.Text, p.ListActive.Over(p.List), 4.5)
			assertContrast(t, "muted text on selected navigation item", p.TextMuted, p.ListActive.Over(p.Navigation), 4.5)
			assertContrast(t, "subtle text on hovered row", p.TextSubtle, p.ListHover.Over(p.List), 4.5)
			assertContrast(t, "on-primary on primary", p.OnPrimary, p.Primary, 4.5)
			assertContrast(t, "on-primary on primary hover", p.OnPrimary, p.PrimaryHover, 4.5)
			assertContrast(t, "on-primary on primary pressed", p.OnPrimary, p.PrimaryPressed, 4.5)
			assertContrast(t, "caption glyph on close hover", p.OnCaptionClose, p.CaptionClose, 4.5)
			assertContrast(t, "text on button", p.Text, p.Card, 4.5)
			assertContrast(t, "text on hovered button", p.Text, p.ListHover.Over(p.Card), 4.5)
			assertContrast(t, "text on pressed button", p.Text, p.Active.Over(p.Card), 4.5)
			assertContrast(t, "control outline on content", p.ControlBorder, p.Content, 3)
			assertContrast(t, "control outline on card", p.ControlBorder, p.Card, 3)
			assertContrast(t, "control outline on input", p.ControlBorder, p.Input, 3)
			assertContrast(t, "control outline on navigation", p.ControlBorder, p.Navigation, 3)
			assertContrast(t, "focus ring on content", p.Ring, p.Content, 3)
			assertContrast(t, "focus ring on navigation", p.Ring, p.Navigation, 3)
			assertContrast(t, "focus ring on chrome", p.Ring, p.Chrome, 3)
			assertContrast(t, "calendar primary over the selected row", p.CalendarPrimary, p.ListActive.Over(p.Content), 3)
			assertContrast(t, "calendar primary on content", p.CalendarPrimary, p.Content, 3)
			for tone, status := range map[string]Status{
				"info": p.Info, "success": p.Success, "warning": p.Warning, "danger": p.Danger,
			} {
				assertContrast(t, tone+" icon on content", status.Base, p.Content, 3)
				assertContrast(t, tone+" icon on navigation", status.Base, p.Navigation, 3)
				assertContrast(t, tone+" on-base text", status.OnBase, status.Base, 4.5)
			}
			for tone, soft := range map[string]s.Color{
				"info": p.InfoSoft, "success": p.SuccessSoft, "warning": p.WarningSoft, "danger": p.DangerSoft,
			} {
				assertContrast(t, "text on "+tone+" tint", p.Text, soft.Over(p.Content), 4.5)
			}
			for folder, hue := range map[string]s.Color{
				"inbox": p.Folder.Inbox, "drafts": p.Folder.Drafts, "sent": p.Folder.Sent, "archive": p.Folder.Archive,
				"junk": p.Folder.Junk, "deleted": p.Folder.Deleted, "custom": p.Folder.Custom,
			} {
				assertContrast(t, folder+" folder hue on navigation", hue, p.Navigation, 3)
			}
			for i, tone := range p.Avatar {
				assertContrast(t, "avatar ink on fill "+string(rune('0'+i)), tone.Ink, tone.Fill, 4.5)
			}
		})
	}
}

func assertContrast(t *testing.T, name string, fg, bg s.Color, min float64) {
	t.Helper()
	if got := ContrastRatio(fg, bg); got < min {
		t.Errorf("%s: contrast %.2f:1, want at least %.1f:1", name, got, min)
	}
}

func TestContrastRatioMatchesWCAGReferenceValues(t *testing.T) {
	black, white := s.RGB(0, 0, 0), s.RGB(255, 255, 255)
	tests := []struct {
		name   string
		fg, bg s.Color
		want   float64
	}{
		{name: "black on white", fg: black, bg: white, want: 21},
		{name: "white on black", fg: white, bg: black, want: 21},
		{name: "same color", fg: white, bg: white, want: 1},
		{name: "translucent black over white is gray", fg: s.RGBA(0, 0, 0, 0.5), bg: white, want: 4.0},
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
