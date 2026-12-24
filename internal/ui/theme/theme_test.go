package theme

import (
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func system() Appearance { return AppearanceSystem }

func opaque() bool { return false }

type installView struct {
	appearance *ui.Signal[Appearance]
	theme      ui.Theme
}

func newInstallView() *installView {
	return &installView{appearance: ui.NewSignal(AppearanceSystem)}
}

func (v *installView) build() {
	c := ui.Current()
	Install(v.appearance.Get, opaque)
	ui.Text(func() string {
		v.theme = *c.Theme()
		return "content"
	})
}

// assertShows relies on the window's root showing the content color.
func (v *installView) assertShows(t *testing.T, tt *ui.Tester, when string, want Palette) {
	t.Helper()
	if v.theme.Dark != want.dark || v.theme.Background != want.Content {
		t.Errorf("%s: theme dark=%v background=%+v, want dark=%v", when, v.theme.Dark, v.theme.Background, want.dark)
	}
	if px := tt.Image().RGBAAt(2, 2); px.R != want.Content.R || px.G != want.Content.G || px.B != want.Content.B {
		t.Errorf("%s: root pixel %+v, want %+v", when, px, want.Content)
	}
}

func TestInstallFollowsTheSystemAppearance(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(paletteName(For(dark)), func(t *testing.T) {
			v := newInstallView()
			tt := ui.NewTesterWith(v.build, 400, 300, ui.TesterOptions{Dark: dark})
			v.assertShows(t, tt, "at start", For(dark))
			tt.SetDark(!dark)
			v.assertShows(t, tt, "after the system switched", For(!dark))
			tt.SetDark(dark)
			v.assertShows(t, tt, "after the system switched back", For(dark))
		})
	}
}

func TestAnUnfocusedWindowKeepsTheAccent(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(paletteName(For(dark)), func(t *testing.T) {
			tt := ui.NewTesterWith(func() {
				Install(system, opaque)
				ui.Column().Style(style.Padding(20), style.Gap(8), style.Align(style.Start)).Children(func() {
					ui.PrimaryButton("New mail")
					ui.Link("Open release checklist", "")
				})
			}, 300, 120, ui.TesterOptions{Dark: dark})
			focused := slices.Clone(tt.Image().Pix)
			tt.SetWindowActive(false)
			tt.Frame()
			if !slices.Equal(tt.Image().Pix, focused) {
				t.Error("the primary button or the link changes when the window loses the focus")
			}
		})
	}
}

func TestInstallFollowsTheAppearanceSetting(t *testing.T) {
	v := newInstallView()
	tt := ui.NewTester(v.build, 400, 300)
	v.appearance.Set(AppearanceDark)
	tt.Frame()
	v.assertShows(t, tt, "set to dark", Dark())
	v.appearance.Set(AppearanceLight)
	tt.Frame()
	tt.SetDark(true)
	v.assertShows(t, tt, "set to light on a dark system", Light())
	v.appearance.Set(AppearanceSystem)
	tt.Frame()
	v.assertShows(t, tt, "following the dark system again", Dark())
	if u, w := tt.Untracked(), tt.OwnedWrites(); len(u)+len(w) > 0 {
		t.Errorf("untracked reads %v, writes in bindings %v", u, w)
	}
}

func TestUIThemeCarriesThePaletteIntoMyGo(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		name := "light"
		if p.dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			got := p.UITheme()
			checks := []struct {
				token     string
				got, want style.Color
			}{
				{"background", got.Background, p.Content},
				{"text", got.Text, p.Text},
				{"muted", got.TextMuted, p.TextMuted},
				{"accent", got.Accent, p.Primary},
				{"accent text", got.AccentText, p.OnPrimary},
				{"danger", got.Danger, p.Danger.Base},
				{"warning", got.Warning, p.Warning.Base},
				{"success", got.Success, p.Success.Base},
				{"focus", got.Focus, p.Ring},
				{"border", got.Border, p.ControlBorder},
				{"button surface", got.Surface, p.Card},
				{"button hover", got.SurfaceHover, p.ListHover.Over(p.Card)},
				{"button pressed", got.SurfacePressed, p.Active.Over(p.Card)},
			}
			for _, check := range checks {
				if check.got != check.want {
					t.Errorf("%s = %+v, want %+v", check.token, check.got, check.want)
				}
			}
			if got.Dark != p.dark {
				t.Errorf("Dark = %v, want %v", got.Dark, p.dark)
			}
			if got.Font != "Adwaita Sans" {
				t.Errorf("Font = %q, want the design's Adwaita Sans", got.Font)
			}
			if got.Radius != RadiusControl || got.Spacing != SpaceXS || got.FontSize != fontBody {
				t.Errorf("metrics radius=%v spacing=%v font=%v", got.Radius, got.Spacing, got.FontSize)
			}
			if got.FocusRingWidth != FocusRingWidth || got.FocusRingOffset != FocusRingOffset {
				t.Errorf("focus ring %v/%v", got.FocusRingWidth, got.FocusRingOffset)
			}
		})
	}
}

func TestUIThemeIsAFreshCopyEachTime(t *testing.T) {
	a, b := Light().UITheme(), Light().UITheme()
	a.Radius = 99
	if b.Radius == 99 {
		t.Fatal("two themes share state: changing one changed the other")
	}
}

func TestTokensFollowAThemedRegion(t *testing.T) {
	view := func() {
		Install(system, opaque)
		ui.Row().Children(func() {
			ui.Box().Style(style.Width(100), style.Height(100), style.Background(Of().List))
			ui.Themed(Dark().UITheme()).Children(func() {
				ui.Box().Style(style.Width(100), style.Height(100), style.Background(Of().List))
			})
		})
	}
	img := ui.NewTester(view, 200, 100).Image()
	for _, tc := range []struct {
		name string
		x    int
		want style.Color
	}{{"window", 50, Light().List}, {"dark region", 150, Dark().List}} {
		if px := img.RGBAAt(tc.x, 50); px.R != tc.want.R || px.G != tc.want.G || px.B != tc.want.B {
			t.Errorf("%s: pixel %+v, want %+v", tc.name, px, tc.want)
		}
	}
}

func TestTranslucentNavigationNeedsBothTheSettingAndAMaterial(t *testing.T) {
	tests := []struct {
		name     string
		enabled  bool
		vibrancy bool
		want     bool
	}{
		{name: "enabled with a material", enabled: true, vibrancy: true, want: true},
		{name: "enabled without a material", enabled: true, vibrancy: false, want: false},
		{name: "disabled with a material", enabled: false, vibrancy: true, want: false},
		{name: "disabled without a material", enabled: false, vibrancy: false, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			view := func() {
				ui.Text(func() string {
					got = Translucent(tc.enabled)
					return "x"
				})
			}
			tt := ui.NewTester(view, 200, 100)
			tt.SetVibrancy(tc.vibrancy)
			tt.Frame()
			if got != tc.want {
				t.Errorf("Translucent = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNavigationTintLetsAMaterialShowThroughWithReadableText(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		tinted := p.NavigationTint()
		if tinted.A == 0 || tinted.A >= 255 {
			t.Errorf("tint alpha = %d, want translucent but visible", tinted.A)
		}
		if tinted.R != p.Navigation.R || tinted.G != p.Navigation.G || tinted.B != p.Navigation.B {
			t.Errorf("tint %+v changed the hue of %+v", tinted, p.Navigation)
		}
		if p.Navigation.A != 255 {
			t.Errorf("the opaque navigation color has alpha %d", p.Navigation.A)
		}
		// Navigation text keeps its contrast over the tint on the material of
		// its own appearance: white for light, black for dark.
		material := style.RGB(255, 255, 255)
		if p.dark {
			material = style.RGB(0, 0, 0)
		}
		if got := ContrastRatio(p.Text, tinted.Over(material)); got < 4.5 {
			t.Errorf("dark=%v: text over the tinted surface %.2f:1", p.dark, got)
		}
	}
}

func TestInstallMakesTheRootTransparentOnlyForTranslucentVibrancy(t *testing.T) {
	tests := []struct {
		name            string
		translucent     bool
		vibrancy        bool
		wantTransparent bool
	}{
		{name: "translucent with a material", translucent: true, vibrancy: true, wantTransparent: true},
		{name: "translucent without a material", translucent: true, vibrancy: false, wantTransparent: false},
		{name: "opaque with a material", translucent: false, vibrancy: true, wantTransparent: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			view := func() {
				Install(system, func() bool { return tc.translucent })
				ui.Text("x")
			}
			tt := ui.NewTester(view, 200, 100)
			tt.SetVibrancy(tc.vibrancy)
			tt.Frame()
			px := tt.Image().RGBAAt(2, 2)
			transparent := px.A < 255
			if transparent != tc.wantTransparent {
				t.Errorf("pixel alpha = %d, transparent = %v, want %v", px.A, transparent, tc.wantTransparent)
			}
		})
	}
}

func TestStatusColors(t *testing.T) {
	p := Light()
	tests := []struct {
		name string
		tone Tone
		want Status
		soft style.Color
	}{
		{name: "info", tone: ToneInfo, want: p.Info, soft: p.InfoSoft},
		{name: "success", tone: ToneSuccess, want: p.Success, soft: p.SuccessSoft},
		{name: "warning", tone: ToneWarning, want: p.Warning, soft: p.WarningSoft},
		{name: "error", tone: ToneError, want: p.Danger, soft: p.DangerSoft},
		{name: "unknown reads as info", tone: Tone(99), want: p.Info, soft: p.InfoSoft},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := p.StatusColors(tc.tone)
			if got.Icon != tc.want.Base || got.Border != tc.want.Base {
				t.Errorf("icon %+v border %+v, want %+v", got.Icon, got.Border, tc.want.Base)
			}
			if got.Text != p.Text {
				t.Errorf("text %+v, want the primary text color", got.Text)
			}
			if got.Background != tc.soft {
				t.Errorf("background %+v, want the tone's soft token %+v", got.Background, tc.soft)
			}
		})
	}
}

func TestStatusTextKeepsItsContrastOnEveryTint(t *testing.T) {
	for _, p := range []Palette{Light(), Dark()} {
		for _, tone := range []Tone{ToneInfo, ToneSuccess, ToneWarning, ToneError} {
			colors := p.StatusColors(tone)
			bg := colors.Background.Over(p.Content)
			if got := ContrastRatio(colors.Text, bg); got < 4.5 {
				t.Errorf("dark=%v %v: text on tint %.2f:1", p.dark, tone, got)
			}
			if got := ContrastRatio(colors.Border, bg); got < 3 {
				t.Errorf("dark=%v %v: border on tint %.2f:1", p.dark, tone, got)
			}
		}
	}
}

func TestToneString(t *testing.T) {
	tests := map[Tone]string{
		ToneInfo: "info", ToneSuccess: "success", ToneWarning: "warning", ToneError: "error", Tone(42): "unknown",
	}
	for tone, want := range tests {
		if got := tone.String(); got != want {
			t.Errorf("Tone(%d).String() = %q, want %q", int(tone), got, want)
		}
	}
}

func TestScalesAreOrderedAndOnTheGrid(t *testing.T) {
	spaces := []float32{SpaceXS, SpaceS, SpaceM, SpaceL, SpaceXL, SpaceXXL}
	for i, s := range spaces {
		if int(s)%4 != 0 {
			t.Errorf("space %v is off the 4 px grid", s)
		}
		if i > 0 && s <= spaces[i-1] {
			t.Errorf("space scale not increasing at %v", s)
		}
	}
	if !(RadiusXS < RadiusS && RadiusS < RadiusM && RadiusM < RadiusL && RadiusL < RadiusPill) {
		t.Error("radii are not ordered xs < s < m < l < pill")
	}
	if !(RadiusControl < RadiusCard && RadiusCard < RadiusPill) {
		t.Error("radii are not ordered control < card < pill")
	}
	if !(fontMicro < fontCaption && fontCaption < fontLabel && fontLabel < fontBody && fontBody < fontBodyLarge &&
		fontBodyLarge < fontSubhead && fontSubhead < fontSubtitle && fontSubtitle < fontTitle) {
		t.Error("type sizes are not ordered")
	}
}

func TestRadiiAndLayoutMetricsMatchTheLengthTokens(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want float32
	}{
		{"RadiusXS", RadiusXS, 6},
		{"RadiusS", RadiusS, 8},
		{"RadiusM", RadiusM, 12},
		{"RadiusL", RadiusL, 16},
		{"RadiusControl", RadiusControl, 8},
		{"RadiusCard", RadiusCard, 12},
		{"RadiusPill", RadiusPill, 999},
		{"TitleBarHeight", TitleBarHeight, 44},
		{"CaptionButtonWidth", CaptionButtonWidth, 46},
		{"PaneHeaderHeight", PaneHeaderHeight, 52},
		{"AppRailWidth", AppRailWidth, 56},
		{"AppRailItemSize", AppRailItemSize, 40},
		{"SidebarWidth", SidebarWidth, 248},
		{"MenuWidth", MenuWidth, 248},
		{"MenuRowHeight", MenuRowHeight, 30},
		{"ControlHeight", ControlHeight, 32},
		{"ControlHeightSmall", ControlHeightSmall, 28},
		{"NavItemHeight", NavItemHeight, 34},
		{"AvatarSmall", AvatarSmall, 28},
		{"AvatarMedium", AvatarMedium, 32},
		{"AvatarLarge", AvatarLarge, 40},
		{"AvatarXL", AvatarXL, 64},
		{"ListWidth", ListWidth, 392},
		{"DetailsWidth", DetailsWidth, 296},
		{"WindowRadius", WindowRadius, 12},
		{"RadiusRailItem", RadiusRailItem, 10},
		{"RadiusBanner", RadiusBanner, 10},
		{"IconM", IconM, 20},
		{"IconS", IconS, 16},
		{"IconXS", IconXS, 14},
		{"Space5", Space5, 20},
		{"Space10", Space10, 40},
		{"LineTight", LineTight, 1.2},
		{"LineBody", LineBody, 1.45},
		{"LineReading", LineReading, 1.6},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}

func TestInstallScalesTheFontWithTheDesktopTextSize(t *testing.T) {
	tests := []struct {
		scale float32
		want  float32
	}{
		{scale: 1, want: 14},
		{scale: 1.25, want: 17.5},
		{scale: 1.5, want: 21},
	}
	for _, tc := range tests {
		t.Run(fmt.Sprintf("%vx", tc.scale), func(t *testing.T) {
			v := newInstallView()
			tt := ui.NewTesterWith(v.build, 400, 300, ui.TesterOptions{
				Preferences: ui.Preferences{TextScale: tc.scale},
			})
			if v.theme.FontSize != tc.want {
				t.Errorf("theme font size = %v, want %v", v.theme.FontSize, tc.want)
			}
			tt.SetPreferences(ui.Preferences{TextScale: 1})
			if v.theme.FontSize != 14 {
				t.Errorf("theme font size after the desktop returned to 1x = %v, want 14", v.theme.FontSize)
			}
			tt.SetPreferences(ui.Preferences{TextScale: tc.scale})
			if v.theme.FontSize != tc.want {
				t.Errorf("theme font size after the desktop moved back to %vx = %v, want %v", tc.scale, v.theme.FontSize, tc.want)
			}
		})
	}
}

func TestTypeTokensFollowTheTextSize(t *testing.T) {
	for _, scale := range []float32{1, 1.25, 1.5} {
		t.Run(fmt.Sprintf("%vx", scale), func(t *testing.T) {
			var micro, caption, label, body, bodyLarge, subhead, subtitle, title, length float32
			view := func() {
				Install(system, opaque)
				ui.Text(func() string {
					caption, body, subtitle, title = Caption(), Body(), Subtitle(), Title()
					bodyLarge, subhead = BodyLarge(), Subhead()
					micro, label = Micro(), Label()
					length = Scaled(48)
					return "x"
				})
			}
			ui.NewTesterWith(view, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale}})
			for _, tc := range []struct {
				token     string
				got, want float32
			}{
				{"micro", micro, 11 * scale},
				{"caption", caption, 12 * scale},
				{"label", label, 13 * scale},
				{"body", body, 14 * scale},
				{"body large", bodyLarge, 15 * scale},
				{"subhead", subhead, 17 * scale},
				{"subtitle", subtitle, 20 * scale},
				{"title", title, 24 * scale},
				{"a 48px length", length, 48 * scale},
			} {
				if tc.got != tc.want {
					t.Errorf("%s = %v, want %v", tc.token, tc.got, tc.want)
				}
			}
		})
	}
}

func TestInstallLeavesAccentAndContrastToThePalette(t *testing.T) {
	v := newInstallView()
	ui.NewTesterWith(v.build, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{
		TextScale:    1.5,
		Accent:       style.Hex("#ff00ff"),
		HighContrast: true,
	}})
	want := Light().UITheme()
	if v.theme.Accent != want.Accent || v.theme.Border != want.Border || v.theme.TextMuted != want.TextMuted {
		t.Errorf("accent %+v border %+v muted %+v, want the palette's %+v %+v %+v",
			v.theme.Accent, v.theme.Border, v.theme.TextMuted, want.Accent, want.Border, want.TextMuted)
	}
}
