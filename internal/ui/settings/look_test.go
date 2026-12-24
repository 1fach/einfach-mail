package settings

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func rgb(c color.RGBA) [3]uint8 { return [3]uint8{c.R, c.G, c.B} }

func TestOnlyTheChosenNotificationShowsAFilledRadioWithADot(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	tt := openNotifications(t, h, 1280, 800)
	tt.Frame()
	p := theme.Of()

	// The mark leads the row, one padding in from its edge.
	markCenter := func(name string) (float32, float32) {
		radio, ok := tt.AccessByRole(ui.RoleRadio, name)
		if !ok {
			t.Fatalf("no radio %q", name)
		}
		return radio.Bounds.X + theme.SpaceL + radioMarkSize/2, radio.Bounds.Y + radio.Bounds.H/2
	}
	img := tt.Image()
	at := func(x, y float32) [3]uint8 { return rgb(img.RGBAAt(int(x), int(y))) }

	x, y := markCenter("Private")
	if at(x, y) != [3]uint8{p.OnPrimary.R, p.OnPrimary.G, p.OnPrimary.B} {
		t.Errorf("the chosen radio has no dot at its center: %v", at(x, y))
	}
	if at(x, y-radioMarkSize/2+2) != [3]uint8{p.Primary.R, p.Primary.G, p.Primary.B} {
		t.Errorf("the chosen radio is not filled with the accent: %v", at(x, y-radioMarkSize/2+2))
	}
	if at(x+radioMarkSize/3, y) != [3]uint8{p.Primary.R, p.Primary.G, p.Primary.B} {
		t.Errorf("the chosen radio is not filled beside its dot: %v", at(x+radioMarkSize/3, y))
	}
	x, y = markCenter("Off")
	if at(x, y) == [3]uint8{p.OnPrimary.R, p.OnPrimary.G, p.OnPrimary.B} || at(x, y-radioMarkSize/2+2) == [3]uint8{p.Primary.R, p.Primary.G, p.Primary.B} {
		t.Errorf("a radio that is not chosen looks chosen")
	}
}

func TestTheChosenAppearanceTileWearsAnAccentRing(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{Theme: ThemeDark}))
	tt := newTester(t, h.build, 1280, 800)
	if err := tt.Click("Appearance"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p := theme.Of()
	accent := [3]uint8{p.Primary.R, p.Primary.G, p.Primary.B}
	img := tt.Image()
	topEdge := func(name string) [3]uint8 {
		radio, ok := tt.AccessByRole(ui.RoleRadio, name)
		if !ok {
			t.Fatalf("no radio %q", name)
		}
		return rgb(img.RGBAAt(int(radio.Bounds.X+radio.Bounds.W/2), int(radio.Bounds.Y)+1))
	}
	if got := topEdge("Dark"); got != accent {
		t.Errorf("the chosen tile has no accent edge: %v", got)
	}
	for _, name := range []string{"System", "Light"} {
		if got := topEdge(name); got == accent {
			t.Errorf("%s is not chosen but has the accent edge", name)
		}
	}
}

func TestTheExperimentalSwitchTrackTurnsAccentWhenOn(t *testing.T) {
	h := newSettingsHarness(NewMemoryStore(AppearanceSettings{}))
	tt := newTester(t, h.build, 1280, 800)
	if err := tt.Click("Experimental"); err != nil {
		t.Fatal(err)
	}
	p := theme.Of()
	accent := [3]uint8{p.Primary.R, p.Primary.G, p.Primary.B}
	// The knob sits at one end, so the far end shows the bare track.
	trackAt := func(onRight bool) [3]uint8 {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
		if !ok {
			t.Fatal("missing the translucent navigation switch")
		}
		x := sw.Bounds.X + 5
		if onRight {
			x = sw.Bounds.X + sw.Bounds.W - 5
		}
		return rgb(tt.Image().RGBAAt(int(x), int(sw.Bounds.Y+sw.Bounds.H/2)))
	}
	if got := trackAt(true); got == accent {
		t.Errorf("the switch is off but its track is the accent")
	}
	sw, _ := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
	tt.ClickAt(ui.Point{X: sw.Bounds.X + sw.Bounds.W/2, Y: sw.Bounds.Y + sw.Bounds.H/2})
	if got := trackAt(false); got != accent {
		t.Errorf("the switch is on but its track is not the accent: %v", got)
	}
}

func TestTheOffSwitchKnobStandsOutFromItsTrackInLightAndDark(t *testing.T) {
	for _, mode := range []ThemePreference{ThemeLight, ThemeDark} {
		h := newSettingsHarness(NewMemoryStore(AppearanceSettings{Theme: mode}))
		tt := newTester(t, h.build, 1280, 800)
		if err := tt.Click("Experimental"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "Translucent navigation pane")
		if !ok || sw.Checked {
			t.Fatalf("theme %v: want the switch off, got %+v", mode, sw)
		}
		img := tt.Image()
		at := func(x float32) s.Color {
			c := img.RGBAAt(int(sw.Bounds.X+x), int(sw.Bounds.Y+sw.Bounds.H/2))
			return s.Color{R: c.R, G: c.G, B: c.B, A: 255}
		}
		knob, track := at(sw.Bounds.H/2), at(sw.Bounds.W-5)
		if ratio := theme.ContrastRatio(knob, track); ratio < 3 {
			t.Errorf("theme %v: the off knob is %.2f:1 on its track, want at least 3:1", mode, ratio)
		}
	}
}
