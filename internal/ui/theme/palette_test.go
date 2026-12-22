package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// token is one palette color and the hex value the design's token file gives it.
type token struct {
	name string
	got  ui.Color
	want string
}

func paletteTokens(p Palette) []token {
	if p.Dark {
		return []token{
			{"window", p.Window, "#111214"},
			{"chrome", p.Chrome, "#111214"},
			{"navigation", p.Navigation, "#18191C"},
			{"list", p.List, "#1A1B1E"},
			{"content", p.Content, "#1F2125"},
			{"card", p.Card, "#1F2125"},
			{"elevated", p.Elevated, "#272A2F"},
			{"segment thumb", p.SegmentThumb, "#3A3D44"},
			{"muted", p.Muted, "#161719"},
			{"input", p.Input, "#141517"},
			{"list head", p.ListHead, "#18191C"},
			{"list hover", p.ListHover, "#FFFFFF0A"},
			{"list active", p.ListActive, "#1F6BE033"},
			{"active", p.Active, "#FFFFFF14"},
			{"overlay", p.Overlay, "#0000008C"},
			{"divider", p.Divider, "#FFFFFF12"},
			{"hairline strong", p.HairlineStrong, "#FFFFFF21"},
			{"control border", p.ControlBorder, "#70747C"},
			{"shadow key", p.ShadowKey, "#00000080"},
			{"shadow ambient", p.ShadowAmbient, "#00000059"},
			{"text", p.Text, "#ECECEE"},
			{"text muted", p.TextMuted, "#C0C3C9"},
			{"text subtle", p.TextSubtle, "#8F939B"},
			{"text disabled", p.TextDisabled, "#62656C"},
			{"text accent", p.TextAccent, "#7CB2FF"},
			{"secondary", p.Secondary, "#272A2F"},
			{"secondary hover", p.SecondaryHover, "#2F3339"},
			{"secondary pressed", p.SecondaryPressed, "#383C44"},
			{"primary", p.Primary, "#1F6BE0"},
			{"primary hover", p.PrimaryHover, "#2672E6"},
			{"primary pressed", p.PrimaryPressed, "#1859C0"},
			{"on primary", p.OnPrimary, "#FFFFFF"},
			{"ring", p.Ring, "#7CB2FF"},
			{"caption close", p.CaptionClose, "#C42B1C"},
			{"on caption close", p.OnCaptionClose, "#FFFFFF"},
			{"calendar primary", p.CalendarPrimary, "#4B93FF"},
			{"info", p.Info.Base, "#7CB2FF"},
			{"on info", p.Info.OnBase, "#111214"},
			{"success", p.Success.Base, "#5FD08F"},
			{"on success", p.Success.OnBase, "#111214"},
			{"warning", p.Warning.Base, "#F0C255"},
			{"on warning", p.Warning.OnBase, "#111214"},
			{"danger", p.Danger.Base, "#FF8A80"},
			{"on danger", p.Danger.OnBase, "#111214"},
			{"info soft", p.InfoSoft, "#1F6BE026"},
			{"success soft", p.SuccessSoft, "#5FD08F1F"},
			{"warning soft", p.WarningSoft, "#F0C2551F"},
			{"danger soft", p.DangerSoft, "#FF8A801F"},
			{"glass toolbar", p.Glass.Toolbar, "#1F2125CC"},
			{"glass banner", p.Glass.Banner, "#1C2533CC"},
			{"glass modal", p.Glass.Modal, "#1F2125F0"},
			{"glass menu", p.Glass.Menu, "#272A2FE6"},
			{"glass rim", p.Glass.Rim, "#FFFFFF1A"},
			{"glass edge", p.Glass.Edge, "#00000080"},
			{"glass pill", p.Glass.Pill, "#2A2D33B8"},
			{"glass pill rim", p.Glass.PillRim, "#FFFFFF17"},
			{"folder inbox", p.Folder.Inbox, "#4B93FF"},
			{"folder drafts", p.Folder.Drafts, "#F06FB4"},
			{"folder sent", p.Folder.Sent, "#45B8F0"},
			{"folder archive", p.Folder.Archive, "#9D86FF"},
			{"folder junk", p.Folder.Junk, "#F2B33D"},
			{"folder deleted", p.Folder.Deleted, "#FF7A6B"},
			{"folder custom", p.Folder.Custom, "#A3A7AF"},
			{"avatar blue", p.Avatar[0].Fill, "#1E3550"},
			{"avatar blue ink", p.Avatar[0].Ink, "#A9D0FF"},
			{"avatar violet", p.Avatar[1].Fill, "#312A50"},
			{"avatar violet ink", p.Avatar[1].Ink, "#CDBDFF"},
			{"avatar amber", p.Avatar[2].Fill, "#433219"},
			{"avatar amber ink", p.Avatar[2].Ink, "#F6CF8F"},
			{"avatar teal", p.Avatar[3].Fill, "#183A36"},
			{"avatar teal ink", p.Avatar[3].Ink, "#93E0D1"},
		}
	}
	return []token{
		{"window", p.Window, "#ECEEF1"},
		{"chrome", p.Chrome, "#ECEEF1"},
		{"navigation", p.Navigation, "#F5F6F8"},
		{"list", p.List, "#FBFBFC"},
		{"content", p.Content, "#FFFFFF"},
		{"card", p.Card, "#FFFFFF"},
		{"elevated", p.Elevated, "#FFFFFF"},
		{"segment thumb", p.SegmentThumb, "#FFFFFF"},
		{"muted", p.Muted, "#F3F4F6"},
		{"input", p.Input, "#FFFFFF"},
		{"list head", p.ListHead, "#F5F6F8"},
		{"list hover", p.ListHover, "#1418200A"},
		{"list active", p.ListActive, "#1F6BE01A"},
		{"active", p.Active, "#14182012"},
		{"overlay", p.Overlay, "#1418203D"},
		{"divider", p.Divider, "#14182014"},
		{"hairline strong", p.HairlineStrong, "#14182026"},
		{"control border", p.ControlBorder, "#80848C"},
		{"shadow key", p.ShadowKey, "#14182024"},
		{"shadow ambient", p.ShadowAmbient, "#1418200F"},
		{"text", p.Text, "#17181B"},
		{"text muted", p.TextMuted, "#43464D"},
		{"text subtle", p.TextSubtle, "#5F636B"},
		{"text disabled", p.TextDisabled, "#9A9EA6"},
		{"text accent", p.TextAccent, "#1559C4"},
		{"secondary", p.Secondary, "#F1F2F4"},
		{"secondary hover", p.SecondaryHover, "#E6E8EC"},
		{"secondary pressed", p.SecondaryPressed, "#DCE0E6"},
		{"primary", p.Primary, "#1F6BE0"},
		{"primary hover", p.PrimaryHover, "#1859C0"},
		{"primary pressed", p.PrimaryPressed, "#144BA3"},
		{"on primary", p.OnPrimary, "#FFFFFF"},
		{"ring", p.Ring, "#0F3D8A"},
		{"caption close", p.CaptionClose, "#C42B1C"},
		{"on caption close", p.OnCaptionClose, "#FFFFFF"},
		{"calendar primary", p.CalendarPrimary, "#1F6BE0"},
		{"info", p.Info.Base, "#1559C4"},
		{"on info", p.Info.OnBase, "#FFFFFF"},
		{"success", p.Success.Base, "#1A7F37"},
		{"on success", p.Success.OnBase, "#FFFFFF"},
		{"warning", p.Warning.Base, "#8A5A00"},
		{"on warning", p.Warning.OnBase, "#FFFFFF"},
		{"danger", p.Danger.Base, "#B42318"},
		{"on danger", p.Danger.OnBase, "#FFFFFF"},
		{"info soft", p.InfoSoft, "#1F6BE01A"},
		{"success soft", p.SuccessSoft, "#1A7F371A"},
		{"warning soft", p.WarningSoft, "#D4A0171F"},
		{"danger soft", p.DangerSoft, "#B423181A"},
		{"glass toolbar", p.Glass.Toolbar, "#FFFFFFCC"},
		{"glass banner", p.Glass.Banner, "#EDF3FCCC"},
		{"glass modal", p.Glass.Modal, "#FFFFFFEB"},
		{"glass menu", p.Glass.Menu, "#FCFCFDE6"},
		{"glass rim", p.Glass.Rim, "#FFFFFFCC"},
		{"glass edge", p.Glass.Edge, "#1418201F"},
		{"glass pill", p.Glass.Pill, "#F1F2F4CC"},
		{"glass pill rim", p.Glass.PillRim, "#14182014"},
		{"folder inbox", p.Folder.Inbox, "#1F6FE0"},
		{"folder drafts", p.Folder.Drafts, "#C2307F"},
		{"folder sent", p.Folder.Sent, "#0B84C6"},
		{"folder archive", p.Folder.Archive, "#6A4FD6"},
		{"folder junk", p.Folder.Junk, "#B56A00"},
		{"folder deleted", p.Folder.Deleted, "#D6453A"},
		{"folder custom", p.Folder.Custom, "#6B6F78"},
		{"avatar blue", p.Avatar[0].Fill, "#DCEBFA"},
		{"avatar blue ink", p.Avatar[0].Ink, "#0A4F94"},
		{"avatar violet", p.Avatar[1].Fill, "#EAE3FA"},
		{"avatar violet ink", p.Avatar[1].Ink, "#5B34B0"},
		{"avatar amber", p.Avatar[2].Fill, "#FBEBD3"},
		{"avatar amber ink", p.Avatar[2].Ink, "#8A4B00"},
		{"avatar teal", p.Avatar[3].Fill, "#D7F1EC"},
		{"avatar teal ink", p.Avatar[3].Ink, "#0F6B5C"},
	}
}

func paletteName(p Palette) string {
	if p.Dark {
		return "dark"
	}
	return "light"
}

func TestPaletteTokensMatchTheHybridTokenFiles(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		t.Run(paletteName(p), func(t *testing.T) {
			for _, tok := range paletteTokens(p) {
				if want := ui.Hex(tok.want); tok.got != want {
					t.Errorf("%s = %+v, want %s (%+v)", tok.name, tok.got, tok.want, want)
				}
			}
		})
	}
}

func TestPaletteWindowAndChromeAreOneSurface(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		if p.Window != p.Chrome {
			t.Errorf("%s: window %+v and chrome %+v differ", paletteName(p), p.Window, p.Chrome)
		}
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
		t.Run(paletteName(p), func(t *testing.T) {
			surfaces := map[string]ui.Color{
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
			assertContrast(t, "text on secondary", p.Text, p.Secondary, 4.5)
			assertContrast(t, "text on secondary hover", p.Text, p.SecondaryHover, 4.5)
			assertContrast(t, "text on secondary pressed", p.Text, p.SecondaryPressed, 4.5)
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
			for tone, soft := range map[string]ui.Color{
				"info": p.InfoSoft, "success": p.SuccessSoft, "warning": p.WarningSoft, "danger": p.DangerSoft,
			} {
				assertContrast(t, "text on "+tone+" tint", p.Text, soft.Over(p.Content), 4.5)
			}
			for folder, hue := range map[string]ui.Color{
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

func TestPrimaryHoverKeepsWhiteTextReadableInTheDarkPalette(t *testing.T) {
	// The design's #3B7FF0 hover drops white text to 3.83:1.
	d := Dark()
	if got := ContrastRatio(d.OnPrimary, ui.Hex("#3B7FF0")); got >= 4.5 {
		t.Fatalf("the rejected hover now passes at %.2f:1; revisit the palette note", got)
	}
	if d.PrimaryHover == ui.Hex("#3B7FF0") {
		t.Error("the dark hover is the design's #3B7FF0, which fails 4.5:1 with white text")
	}
}

func TestFocusRingDiffersFromThePrimaryAccent(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		if p.Ring == p.Primary {
			t.Errorf("%s: the focus ring is the primary color, so it would vanish on primary controls", paletteName(p))
		}
	}
}

func TestGlassFillsAreTranslucentAndSurfacesAreOpaque(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		for name, fill := range map[string]ui.Color{
			"toolbar": p.Glass.Toolbar, "banner": p.Glass.Banner, "modal": p.Glass.Modal,
			"menu": p.Glass.Menu, "pill": p.Glass.Pill,
		} {
			if fill.A == 0 || fill.A == 255 {
				t.Errorf("%s glass %s alpha = %d, want translucent but visible", paletteName(p), name, fill.A)
			}
		}
		for name, surface := range map[string]ui.Color{
			"window": p.Window, "navigation": p.Navigation, "list": p.List,
			"content": p.Content, "card": p.Card, "elevated": p.Elevated,
		} {
			if surface.A != 255 {
				t.Errorf("%s %s alpha = %d, want opaque", paletteName(p), name, surface.A)
			}
		}
	}
}

func TestAvatarTonesAreDistinct(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		seen := map[ui.Color]int{}
		for i, tone := range p.Avatar {
			if other, dup := seen[tone.Fill]; dup {
				t.Errorf("%s: avatar tones %d and %d share a fill", paletteName(p), other, i)
			}
			seen[tone.Fill] = i
		}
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
