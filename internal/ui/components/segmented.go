package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const (
	// pillTrackPadding is the room between the track and its thumb, and
	// pillSegmentGap the room between two segments.
	pillTrackPadding float32 = 2
	pillSegmentGap   float32 = 2
	// pillIconSegmentWidth is the width of an icon-only segment and
	// pillIconSize its glyph.
	pillIconSegmentWidth float32 = 36
	pillIconSize         float32 = 16
)

// PillSegment is one choice of a [PillSegmentedSpec]. A segment with an icon is
// icon-only: its Label is then its accessible name and its tooltip.
type PillSegment struct {
	// Label is the segment's text, or the name of an icon-only segment.
	Label string
	// Icon, when set, makes the segment icon-only.
	Icon *ui.SVG
	// Tooltip replaces the label as the tooltip of an icon-only segment. A
	// text segment has no tooltip unless it sets one.
	Tooltip  string
	Disabled bool
}

// PillSegmentedSpec describes a mode switch: a pill track with a raised pill
// under the chosen segment.
type PillSegmentedSpec struct {
	// ID is unique among siblings and keys the control.
	ID string
	// Label names the group for assistive technology.
	Label string
	// Selected is the index of the chosen segment. The control writes a new
	// choice to it, so keep it in app state.
	Selected *ui.Signal[int]
	Segments func() []PillSegment
}

func (g PillSegment) tooltip() string {
	if g.Tooltip == "" && g.Icon != nil {
		return g.Label
	}
	return g.Tooltip
}

// PillSegmented builds the segmented control and returns its track, whose
// OnChange reports a new choice of the user. A click chooses a segment, and the
// arrows move the choice while the control has the keyboard focus. Assistive
// technology sees a radio group named by Label of radio buttons named by their
// labels.
func PillSegmented(spec PillSegmentedSpec) ui.Element {
	parts := ui.SegmentedBase(orFirst(spec.Selected))
	return parts.Group.Key(spec.ID).
		Label(spec.Label).
		Style(
			s.Height(theme.Length(theme.ControlHeight)), s.NoShrink(true), s.Align(s.Center),
			s.Padding(pillTrackPadding), s.Gap(pillSegmentGap),
			s.Radius(theme.RadiusPill), s.Background(theme.Of().Active),
		).
		Children(func() {
			eachPlace(spec.Segments, func(_ int, segment func() PillSegment) { pillSegment(parts.Segment(), segment) })
		})
}

// orFirst returns selected, or a choice of the first item for a control whose
// caller keeps none.
func orFirst(selected *ui.Signal[int]) *ui.Signal[int] {
	if selected == nil {
		return ui.NewSignal(0)
	}
	return selected
}

func pillSegment(el ui.Element, segment func() PillSegment) {
	p := theme.Of()
	iconOnly := func() bool { return segment().Icon != nil }
	el.
		Label(func() string { return segment().Label }).
		Tooltip(func() string { return segment().tooltip() }).
		Disabled(func() bool { return segment().Disabled }).
		Style(
			s.Height(theme.Length(theme.ControlHeightSmall)), s.Radius(theme.RadiusPill),
			s.Align(s.Center), s.Justify(s.Center), s.Padding(0, theme.SpaceM),
			s.FontSize(theme.Body), s.TextColor(p.TextMuted),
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

// raisedPill is the look of the chosen segment.
func raisedPill(p theme.Palette) s.Attr {
	return s.Of(
		s.Background(p.SegmentThumb), s.TextColor(p.Text), s.FontWeight(s.Bold),
		s.Shadow(
			s.BoxShadow{Y: 1, Blur: 2, Color: p.ShadowKey},
			s.BoxShadow{Y: 2, Blur: 8, Color: p.ShadowAmbient},
		),
	)
}
