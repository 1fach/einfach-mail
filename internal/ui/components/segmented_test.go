package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type segmentedApp struct {
	selected    int
	iconOnly    bool
	disableLast bool
	changes     int
}

func (a *segmentedApp) view() {
	segments := []PillSegment{{Label: "Plain text"}, {Label: "Rich text"}, {Label: "Markdown", Disabled: a.disableLast}}
	if a.iconOnly {
		segments = []PillSegment{
			{Label: "List view", Icon: icons.Menu},
			{Label: "Grid view", Icon: icons.GridFour, Tooltip: "Show as a grid"},
			{Label: "Agenda", Icon: icons.Calendar, Disabled: a.disableLast},
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
		selected := ui.NewSignal(a.selected)
		ui.Watch(selected.Get, func(i, _ int) { a.selected = i })
		PillSegmented(PillSegmentedSpec{ID: "mode", Label: "Format", Selected: selected, Segments: Fixed(segments)}).
			OnChange(func() { a.changes++ })
		ui.Button("After").Key("after")
	})
}

func radio(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	return mustRole(t, tt, ui.RoleRadio, name)
}

func TestPillSegmentedIsARadioGroupOfRadioButtons(t *testing.T) {
	app := &segmentedApp{selected: 1}
	tt := newTester(t, app.view, 500, 200)
	mustRole(t, tt, ui.RoleRadioGroup, "Format")
	for i, name := range []string{"Plain text", "Rich text", "Markdown"} {
		info := radio(t, tt, name)
		if info.Checked != (i == 1) {
			t.Errorf("%s: checked = %v, want %v", name, info.Checked, i == 1)
		}
	}
}

func TestPillSegmentedTrackAndSegmentsKeepTheirMetrics(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &segmentedApp{}
		tt := newTester(t, app.view, 500, 200, a.options())
		track := mustRole(t, tt, ui.RoleRadioGroup, "Format").Bounds
		if !approx(track.H, a.scaled(theme.ControlHeight), 1) {
			t.Errorf("track height = %v, want %v", track.H, a.scaled(theme.ControlHeight))
		}
		for _, name := range []string{"Plain text", "Rich text"} {
			b := radio(t, tt, name).Bounds
			if !approx(b.H, a.scaled(theme.ControlHeightSmall), 1) {
				t.Errorf("%s height = %v, want %v", name, b.H, a.scaled(theme.ControlHeightSmall))
			}
		}
	})
}

func TestPillSegmentedRaisedThumbSitsUnderTheChosenSegment(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &segmentedApp{selected: 0}
		tt := newTester(t, app.view, 500, 200, a.options())
		first, second := radio(t, tt, "Plain text").Bounds, radio(t, tt, "Rich text").Bounds
		track := mustRole(t, tt, ui.RoleRadioGroup, "Format").Bounds

		// A strip of the segment left of its label, clear of text.
		assertColor(t, "thumb under the chosen segment", pixelAt(tt, first.X+first.W/2, first.Y+3), p.SegmentThumb)
		assertColor(t, "track under an unchosen segment", pixelAt(tt, second.X+second.W/2, second.Y+3), p.Active.Over(p.Content))
		assertColor(t, "track padding", pixelAt(tt, track.X+track.W/2, track.Y+0.5), p.Active.Over(p.Content))

		if err := tt.Click("Rich text"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(2 * theme.MotionMove.Duration)
		assertColor(t, "thumb after a click", pixelAt(tt, second.X+second.W/2, second.Y+3), p.SegmentThumb)
		assertColor(t, "track after the thumb left", pixelAt(tt, first.X+first.W/2, first.Y+3), p.Active.Over(p.Content))
	})
}

func TestPillSegmentedSegmentTextKeepsItsContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		track := p.Active.Over(p.Content)
		if got := theme.ContrastRatio(p.TextMuted, track); got < 4.5 {
			t.Errorf("dark=%v: unchosen label on the track %.2f:1", dark, got)
		}
		if got := theme.ContrastRatio(p.Text, track); got < 4.5 {
			t.Errorf("dark=%v: hovered label on the track %.2f:1", dark, got)
		}
		if got := theme.ContrastRatio(p.Text, p.SegmentThumb); got < 4.5 {
			t.Errorf("dark=%v: chosen label on the thumb %.2f:1", dark, got)
		}
	}
}

func TestPillSegmentedClickWritesTheChoiceAndReportsIt(t *testing.T) {
	app := &segmentedApp{}
	tt := newTester(t, app.view, 500, 200)
	if err := tt.Click("Rich text"); err != nil {
		t.Fatal(err)
	}
	if app.selected != 1 || app.changes != 1 {
		t.Errorf("selected %d after a click on Rich text, changes %d", app.selected, app.changes)
	}
	if !radio(t, tt, "Rich text").Checked || radio(t, tt, "Plain text").Checked {
		t.Error("the radio state did not follow the click")
	}
}

func TestPillSegmentedIsOneTabStopAndArrowsMoveTheChoice(t *testing.T) {
	app := &segmentedApp{selected: 1}
	tt := newTester(t, app.view, 500, 200)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Rich text") {
		t.Fatal("Tab should land on the chosen segment")
	}
	tt.Key(0, ui.KeyLeft)
	if app.selected != 0 {
		t.Errorf("Left chose %d, want 0", app.selected)
	}
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyRight)
	if app.selected != 2 {
		t.Errorf("Right twice chose %d, want 2", app.selected)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("After") {
		t.Error("Tab did not leave the control for the next one")
	}
}

func TestPillSegmentedDisabledSegmentCannotBeChosen(t *testing.T) {
	app := &segmentedApp{disableLast: true}
	tt := newTester(t, app.view, 500, 200)
	if !radio(t, tt, "Markdown").Disabled {
		t.Fatal("the segment is not disabled for assistive technology")
	}
	_ = tt.Click("Markdown")
	if app.selected != 0 {
		t.Errorf("a disabled segment was chosen: %d", app.selected)
	}
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
	if app.selected != 1 {
		t.Fatalf("Right from the first segment chose %d, want 1", app.selected)
	}
	tt.Key(0, ui.KeyRight)
	if app.selected != 0 {
		t.Errorf("the arrows reached a disabled segment: chose %d, want 0", app.selected)
	}
}

func TestPillSegmentedIconOnlySegmentsHaveNamesAndTooltips(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		app := &segmentedApp{iconOnly: true}
		tt := newTester(t, app.view, 500, 200, a.options())
		list := radio(t, tt, "List view")
		if list.Description != "List view" {
			t.Errorf("tooltip defaults to the label, got %q", list.Description)
		}
		if got := radio(t, tt, "Grid view").Description; got != "Show as a grid" {
			t.Errorf("custom tooltip = %q", got)
		}
		if !approx(list.Bounds.W, a.scaled(pillIconSegmentWidth), 1) {
			t.Errorf("icon segment width = %v, want %v", list.Bounds.W, a.scaled(pillIconSegmentWidth))
		}
		if err := tt.Click("Grid view"); err != nil {
			t.Fatal(err)
		}
		if app.selected != 1 || !radio(t, tt, "Grid view").Checked {
			t.Errorf("selected %d after clicking the Grid view icon", app.selected)
		}
	})
}

func TestPillSegmentedWithoutASelectionBindingStillBuilds(t *testing.T) {
	view := func() {
		PillSegmented(PillSegmentedSpec{ID: "mode", Label: "Format", Segments: Fixed([]PillSegment{{Label: "One"}, {Label: "Two"}})})
	}
	tt := newTester(t, view, 300, 100)
	if !radio(t, tt, "One").Checked {
		t.Error("the first segment should read as chosen without a binding")
	}
}

func TestPillSegmentedLabelsKeepTheirWidthInANarrowColumn(t *testing.T) {
	labels := []string{"Day", "Week", "Month", "Agenda"}
	widths := func(column float32) []float32 {
		view := func() {
			segments := make([]PillSegment, len(labels))
			for i, l := range labels {
				segments[i] = PillSegment{Label: l}
			}
			ui.Column().Style(s.Width(column), s.Padding(theme.SpaceXL)).Children(func() {
				PillSegmented(PillSegmentedSpec{ID: "range", Label: "Range", Segments: Fixed(segments)})
			})
		}
		tt := newTester(t, view, 800, 300)
		got := make([]float32, len(labels))
		for i, l := range labels {
			got[i] = radio(t, tt, l).Bounds.W
		}
		return got
	}
	roomy := widths(600)
	for i, got := range widths(160) {
		if got < roomy[i]-0.01 {
			t.Errorf("segment %q is %v px wide in a narrow column, %v px when it fits", labels[i], got, roomy[i])
		}
	}
}

func TestPillSegmentedEqualWidthSegmentsAreAnOption(t *testing.T) {
	view := func() {
		segments := []PillSegment{{Label: "Basic"}, {Label: "NTLM"}, {Label: "Bearer"}}
		ui.Column().Style(s.Padding(theme.SpaceXL)).Children(func() {
			PillSegmented(PillSegmentedSpec{ID: "auth", Label: "Auth", Hug: true, SegmentWidth: 96, Segments: Fixed(segments)})
		})
	}
	tt := newTester(t, view, 600, 300)
	for _, l := range []string{"Basic", "NTLM", "Bearer"} {
		if got := radio(t, tt, l).Bounds.W; got != 96 {
			t.Errorf("segment %q is %v px wide, want the shared 96", l, got)
		}
	}
}

func TestARoomyPillTrackHolds32TallSegmentsAndAPlainOne28Tall(t *testing.T) {
	for _, tc := range []struct {
		roomy        bool
		track, thumb float32
	}{{true, 38, 32}, {false, 32, 28}} {
		view := func() {
			segments := []PillSegment{{Label: "Basic"}, {Label: "NTLM"}}
			ui.Column().Style(s.Padding(theme.SpaceXL)).Children(func() {
				PillSegmented(PillSegmentedSpec{ID: "auth", Label: "Auth", Hug: true, Roomy: tc.roomy, Segments: Fixed(segments)})
			})
		}
		tt := newTester(t, view, 600, 300)
		track, _ := tt.AccessByRole(ui.RoleRadioGroup, "Auth")
		if got := radio(t, tt, "Basic").Bounds.H; got != tc.thumb || track.Bounds.H != tc.track {
			t.Errorf("roomy=%v: track %v and segment %v px tall, want %v and %v", tc.roomy, track.Bounds.H, got, tc.track, tc.thumb)
		}
	}
}
