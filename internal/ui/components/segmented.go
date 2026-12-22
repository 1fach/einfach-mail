package components

import (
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
func PillSegmented(c *ui.Context, s PillSegmentedSpec) ui.Element {
	p := theme.Of(c)
	chosen := s.Selected
	if chosen == nil {
		chosen = new(int)
	}
	seg := ui.SegmentedBase(c.Key(s.ID), chosen, len(s.Segments))
	seg.Track.
		Label(s.Label).
		Height(theme.Scaled(c, theme.ControlHeight)).
		Shrink(0).
		AlignItems(ui.Center).
		Padding(pillTrackPadding).
		Gap(pillSegmentGap).
		Radius(theme.RadiusPill).
		Background(p.Active).
		Children(func() {
			for i, segment := range s.Segments {
				pillSegment(c, p, seg, i, segment, *chosen == i)
			}
		})
	return seg.Track
}

func pillSegment(c *ui.Context, p theme.Palette, seg ui.SegmentedParts, i int, segment PillSegment, selected bool) {
	el := seg.Segment(i).
		Label(segment.Label).
		Height(theme.Scaled(c, theme.ControlHeightSmall)).
		Radius(theme.RadiusPill).
		Disabled(segment.Disabled).
		AlignItems(ui.Center).
		Justify(ui.Center)
	if segment.Icon != nil {
		el.Width(theme.Scaled(c, pillIconSegmentWidth))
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
			ui.Icon(c, segment.Icon).FontSize(theme.Scaled(c, pillIconSize)).TextColor(ink)
			return
		}
		text := ui.Text(c, segment.Label).SingleLine().FontSize(theme.Body(c)).TextColor(ink)
		if selected {
			text.Bold()
		}
	})
}
