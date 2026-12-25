package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// The design's switch in device-independent pixels at the usual text size.
const (
	switchWidth  float32 = 40
	switchHeight float32 = 24
	switchKnob   float32 = 20
	// switchDisabledOpacity dims a switch that cannot change. WCAG exempts
	// such a control from the 3:1 rule.
	switchDisabledOpacity float32 = 0.5
)

// Switch draws the design's switch: a 40 by 24 track with a 20 px knob, which
// sits at the start while off. The off knob is TextSubtle, not the design's
// control border, which is 2.97:1 on the track in light and 2.43:1 in dark, under
// the 3:1 a control needs. Name it with Label, as the switch has no text of its
// own. Assistive technology sees a switch.
func Switch(on *ui.Signal[bool]) ui.Element {
	p := theme.Of()
	isOn := func() bool { return on.Get() }
	return ui.SwitchBase(on).
		Style(
			s.Width(theme.Length(switchWidth)), s.Height(theme.Length(switchHeight)), s.NoShrink(true),
			s.Radius(theme.RadiusPill), s.Align(s.Center), s.Padding(theme.Length(2)),
			s.Background(p.Active), s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
			s.When(isOn, s.Background(p.Primary), s.BorderColor(p.Primary), s.Justify(s.End)),
			s.Disabled(s.Opacity(switchDisabledOpacity)),
		).
		Children(func() {
			knob := theme.Length(switchKnob)
			ui.Box().Style(
				s.Width(knob), s.Height(knob), s.Radius(theme.RadiusPill), s.Background(p.TextSubtle),
				s.When(isOn, s.Background(p.OnPrimary)),
			)
		})
}
