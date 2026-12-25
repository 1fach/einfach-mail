package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	pillTrackPadding     float32 = 2
	pillRoomyPadding     float32 = 3
	pillRoomyHeight      float32 = 38
	pillSegmentGap       float32 = 2
	pillIconSegmentWidth float32 = 36
	pillIconSize         float32 = 16
)

// PillSegment with an Icon is icon-only: its Label is then its accessible name
// and tooltip.
type PillSegment struct {
	Label string
	Icon  *ui.SVG
	// Tooltip replaces the label on an icon-only segment. A text segment has a
	// tooltip only when this is set.
	Tooltip  string
	Disabled bool
}

type PillSegmentedSpec struct {
	ID    string
	Label string
	// Selected is written by the control, so keep it in app state.
	Selected *ui.Signal[int]
	Segments func() []PillSegment
	// Hug sizes the track to its segments, as for a switch with no labels. By
	// default it fills the width it is given.
	Hug bool
	// SegmentWidth gives every text segment one width, which stays at least as
	// wide as its label. Zero sizes each segment to its label.
	SegmentWidth float32
	// Roomy makes a taller track, for a switch that sits beside inputs.
	Roomy bool
}

func (g PillSegment) tooltip() string {
	if g.Tooltip == "" && g.Icon != nil {
		return g.Label
	}
	return g.Tooltip
}

// PillSegmented returns its track, whose OnChange reports a new choice of the
// user. Assistive technology sees a radio group of radio buttons.
func PillSegmented(spec PillSegmentedSpec) ui.Element {
	parts := ui.SegmentedBase(orFirst(spec.Selected))
	var fit s.Attr
	if spec.Hug {
		fit = s.AlignSelf(s.Start)
	}
	return parts.Group.Key(spec.ID).
		Label(spec.Label).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Align(s.Center),
			s.Padding(pillTrackPadding), s.Gap(pillSegmentGap), roomy(spec),
			s.Radius(theme.RadiusPill), s.Background(theme.Of().Active), fit,
		).
		Children(func() {
			eachPlace(spec.Segments, func(_ int, segment func() PillSegment) {
				pillSegment(parts.Segment(), segment, spec)
			})
		})
}

func orFirst(selected *ui.Signal[int]) *ui.Signal[int] {
	if selected == nil {
		return ui.NewSignal(0)
	}
	return selected
}

func roomy(spec PillSegmentedSpec) s.Attr {
	if !spec.Roomy {
		return s.Of()
	}
	return s.Of(s.Height(theme.Length(pillRoomyHeight)), s.Padding(pillRoomyPadding))
}

// segmentHeight fills the track: a roomy track of 38 with 3 px of padding holds
// a thumb of 32.
func segmentHeight(spec PillSegmentedSpec) func() float32 {
	if spec.Roomy {
		return theme.Length(theme.ControlHeight)
	}
	return theme.Length(theme.ControlHeightSmall)
}

func pillSegment(el ui.Element, segment func() PillSegment, spec PillSegmentedSpec) {
	p := theme.Of()
	iconOnly := func() bool { return segment().Icon != nil }
	el.
		Label(func() string { return segment().Label }).
		Tooltip(func() string { return segment().tooltip() }).
		Disabled(func() bool { return segment().Disabled }).
		Style(
			s.Height(segmentHeight(spec)), s.Radius(theme.RadiusPill),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(0, theme.SpaceM), sharedWidth(spec.SegmentWidth),
			s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.TextMuted),
			s.Dynamic(func() s.Attr {
				if iconOnly() {
					return s.Of(s.Padding(0), s.Width(theme.Length(pillIconSegmentWidth)))
				}
				return s.Of()
			}),
			s.When(func() bool { return !segment().Disabled }, s.Hover(s.TextColor(p.Text)), s.Checked(raisedPill(p))),
			s.Disabled(s.TextColor(p.TextDisabled)),
		).
		Children(func() {
			ui.Show(iconOnly, func() {
				ui.Icon(func() *ui.SVG { return segment().Icon }).Style(s.FontSize(theme.Length(pillIconSize)))
			}, func() {
				ui.Text(func() string { return segment().Label }).Style(s.SingleLine(true))
			})
		})
}

// sharedWidth gives a text segment the width of the widest, where the spec asks
// for one. Otherwise a segment keeps the width of its label.
func sharedWidth(width float32) s.Attr {
	if width == 0 {
		return s.Of()
	}
	return s.MinWidth(theme.Length(width))
}

func raisedPill(p theme.Palette) s.Attr {
	return s.Of(
		s.Background(p.SegmentThumb), s.TextColor(p.Text), s.FontWeight(s.Semibold),
		s.Shadow(
			s.BoxShadow{Y: 1, Blur: 2, Color: p.ShadowKey},
			s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
		),
	)
}
