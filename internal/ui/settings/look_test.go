package settings

import (
	"image/color"
	"testing"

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
