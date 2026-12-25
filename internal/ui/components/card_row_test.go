package components

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type cardRowApp struct {
	spec     ListOptionSpec
	selected bool
	revision
}

func (a *cardRowApp) view() {
	p := theme.Of()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Content), s.Padding(theme.SpaceXL)).Children(func() {
		spec := a.spec
		spec.ID = "row"
		spec.Label = func() string { return "Card row" }
		spec.Index, spec.Count = func() int { return 0 }, func() int { return 1 }
		spec.Selected = following(&a.revision, func() bool { return a.selected })
		ListOption(spec, func() { ui.Text("Subject").Style(s.Grow(1)) }).Style(s.Width(200))
	})
}

func (a *cardRowApp) choose(tt *ui.Tester, on bool) {
	a.selected = on
	a.commit(tt)
}

func TestListOptionCardRowReservesItsRimSoSelectingMovesNothing(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &cardRowApp{spec: ListOptionSpec{
			Radius: 10, Padding: s.Padding(10, 12, 10, 16), SelectedRim: true, SelectedShadow: true,
		}}
		tt := newTester(t, app.view, 400, 200, a.options())
		row := mustRole(t, tt, ui.RoleListItem, "Card row").Bounds
		text := textBounds(t, tt, "Subject")
		rest := text.X

		// A 1 px rim plus 16 px of start padding put the text 17 px in.
		if want := row.X + 17; !approx(rest, want, 1.5) {
			t.Errorf("the text starts at %v, want about %v", rest, want)
		}
		midY := row.Y + row.H/2
		assertColor(t, "no rim at rest", pixelAt(tt, row.X, midY), p.Content)

		app.choose(tt, true)
		tt.Advance(theme.MotionQuick.Duration)
		if got := mustRole(t, tt, ui.RoleListItem, "Card row").Bounds; got != row {
			t.Errorf("the row moved from %v to %v on selection", row, got)
		}
		if got := textBounds(t, tt, "Subject").X; got != rest {
			t.Errorf("the text moved from %v to %v on selection", rest, got)
		}
		rim := p.Primary.Alpha(selectedRimOpacity)
		if got := pixelAt(tt, row.X, midY); near(got, p.Content) || near(got, p.ListActive.Over(p.Content)) {
			t.Errorf("the selected rim is %+v, want a tint of %+v", got, rim)
		}
		if got := pixelAt(tt, row.X+row.W/2, row.Y+row.H+1); near(got, p.Content) {
			t.Errorf("no shadow under the selected row: %+v", got)
		}
	})
}

func TestListOptionWithoutCardOptionsKeepsItsDefaultLook(t *testing.T) {
	app := &cardRowApp{}
	tt := newTester(t, app.view, 400, 200)
	row := mustRole(t, tt, ui.RoleListItem, "Card row").Bounds
	if want := row.X + theme.SpaceM; !approx(textBounds(t, tt, "Subject").X, want, 1) {
		t.Errorf("the text starts at %v, want %v: the default padding is 12", textBounds(t, tt, "Subject").X, want)
	}
	app.choose(tt, true)
	if below := pixelAt(tt, row.X+row.W/2, row.Y+row.H+1); !near(below, theme.Light().Content) {
		t.Errorf("a plain selected row casts a shadow: %+v", below)
	}
}

func TestCompactGlassPillHas32PxButtonsTwoApartAndNoInnerRim(t *testing.T) {
	actions := func() []GlassPillAction {
		return []GlassPillAction{
			{ID: "bold", Label: "Bold", Icon: icons.TextBold},
			{ID: "italic", Label: "Italic", Icon: icons.TextItalic, Active: true},
		}
	}
	build := func(opts GlassPillOptions) *ui.Tester {
		view := func() {
			ui.Row().Style(s.Padding(theme.SpaceXL)).Children(func() {
				GlassPillGroupWith("format", "Formatting", opts, actions)
			})
		}
		return newTester(t, view, 300, 200)
	}
	tt := build(GlassPillOptions{Compact: true, NoDividers: true})
	first, second := mustAccess(t, tt, "Bold").Bounds, mustAccess(t, tt, "Italic").Bounds
	if first.W != theme.ControlHeight || first.H != theme.ControlHeight {
		t.Errorf("a compact button is %vx%v, want 32 square", first.W, first.H)
	}
	if gap := second.X - (first.X + first.W); gap != 2 {
		t.Errorf("the buttons are %v apart, want 2", gap)
	}
	bar := mustRole(t, tt, ui.RoleToolbar, "Formatting").Bounds
	if !approx(bar.H, glassPillHeight, 0.6) {
		t.Errorf("the compact pill is %v high, want 34", bar.H)
	}
	// The gap between the two buttons is the pill's own fill. A compact pill has
	// no inset rim above it and keeps the soft shadow under it.
	p := theme.Light()
	fill := p.Glass.Pill.Over(p.Content)
	gapX := bar.X + bar.W/2
	if got := pixelAt(tt, gapX, bar.Y+1); !near(got, fill) {
		t.Errorf("the compact pill's top inside edge is %+v, want its plain fill %v with no inner rim", got, fill)
	}
	if got := pixelAt(tt, gapX, bar.Y+bar.H+2); !hasShadowTint(got, p.Content) {
		t.Errorf("no shadow under the compact pill: %+v on %v", got, p.Content)
	}

	plain := build(GlassPillOptions{})
	if b := mustAccess(t, plain, "Bold").Bounds; b.W != glassButtonWidth || b.H != glassButtonHeight {
		t.Errorf("the default pill's button is %vx%v, want %vx%v", b.W, b.H, glassButtonWidth, glassButtonHeight)
	}
}

func TestStrongMenuLabelIsSemibold(t *testing.T) {
	widthOf := func(strong bool) int {
		build := func(m *ui.Menu) {
			MenuItem(m, MenuItemSpec{Label: "Hostname", StrongLabel: strong, Icon: icons.Link})
		}
		view := func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
				row := ui.Row().Key("row").Label("Message row").Style(s.Padding(theme.SpaceM))
				row.PopoverMenu(GlassMenu(build))
				row.Children(func() { ui.Text("Row") })
			})
		}
		tt := newTester(t, view, 700, 500)
		openMenu(t, tt, false)
		label := textBounds(t, tt, "Hostname")
		img := tt.Image()
		bg := img.RGBAAt(int(label.X), int(label.Y))
		first, last := -1, -1
		for x := int(label.X); x < int(label.X+label.W); x++ {
			for y := int(label.Y); y < int(label.Y+label.H); y++ {
				c := img.RGBAAt(x, y)
				if d := int(c.R) - int(bg.R); d > 40 || d < -40 {
					if first < 0 {
						first = x
					}
					last = x
					break
				}
			}
		}
		return last - first + 1
	}
	if strong, plain := widthOf(true), widthOf(false); strong <= plain {
		t.Errorf("the strong label is %d px of ink against %d for the plain one, want it wider", strong, plain)
	}
}

// hasShadowTint reports whether a pixel is darker than the surface it lies on
// by at least 5 on every channel.
func hasShadowTint(got color.RGBA, surface s.Color) bool {
	return int(surface.R)-int(got.R) >= 5 && int(surface.G)-int(got.G) >= 5 && int(surface.B)-int(got.B) >= 5
}
