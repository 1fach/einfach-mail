package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	Selected *int
	Segments []PillSegment
}

// PillSegmented builds the segmented control and returns its track, whose
// Changed reports a new choice. A click chooses a segment, and the arrows move
// the choice while the control has the keyboard focus. Assistive technology
// sees a radio group named by Label of radio buttons named by their labels.
func PillSegmented(s PillSegmentedSpec) ui.Element {
	p := theme.Of()
	chosen := s.Selected
	if chosen == nil {
		chosen = new(int)
	}
	seg := ui.SegmentedBase(chosen).Key(s.ID)
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .AlignItems is an attribute now: put s.Align(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	seg.Group.
		Label(s.Label).
		Height(theme.Scaled(theme.ControlHeight)).
		Shrink(0).
		AlignItems(style.Center).
		Padding(pillTrackPadding).
		Gap(pillSegmentGap).
		Radius(theme.RadiusPill).
		Background(p.Active).
		Children(func() {
			for i, segment := range s.Segments {
				pillSegment(p, seg, i, segment, *chosen == i)
			}
		})
	return seg.Group
}

func pillSegment(p theme.Palette, seg ui.SegmentedParts, i int, segment PillSegment, selected bool) {
	// TODO(mygo 1.0): .Segment() takes no index in 1.0: the first call makes segment 0, the next segment 1, so call it in their order (it was i)
	el := seg.Segment().
		Label(segment.Label).
		Height(theme.Scaled(theme.ControlHeightSmall)).
		Radius(theme.RadiusPill).
		Disabled(segment.Disabled).
		AlignItems(style.Center).
		Justify(style.Center)
	if segment.Icon != nil {
		// TODO(mygo 1.0): Width reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
		el.Width()
	} else {
		el.PaddingX(theme.SpaceM)
	}
	tooltip := segment.Tooltip
	if tooltip == "" && segment.Icon != nil {
		tooltip = segment.Label
	}
	if tooltip != "" {
		el.Tooltip(tooltip)
	}

	ink := p.TextMuted
	switch {
	case segment.Disabled:
		ink = p.TextDisabled
	case selected:
		el.Background(p.SegmentThumb).
			Shadow(0, 1, 2, 0, p.ShadowKey).
			Shadow(0, 2, 8, 0, p.ShadowAmbient)
		ink = p.Text
	case el.Hovered():
		ink = p.Text
	}
	el.Children(func() {
		if segment.Icon != nil {
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(segment.Icon).Style(style.FontSize(theme.Scaled(pillIconSize)), style.TextColor(ink))
			return
		}
		// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		text := ui.Text(segment.Label).Style(style.SingleLine(true), style.FontSize(theme.Body()), style.TextColor(ink))
		if selected {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
			text.Bold()
		}
	})
}
