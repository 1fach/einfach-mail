package components

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// colorAt is the pixel under the point as a color to compare ink with.
func colorAt(tt *ui.Tester, x, y float32) s.Color {
	px := pixelAt(tt, x, y)
	return s.Color{R: px.R, G: px.G, B: px.B, A: 255}
}

// hasInkLike is [hasInkNear] for a thin stroke, whose antialiased pixels are
// never quite its color: a pixel within a distance of it counts.
func hasInkLike(tt *ui.Tester, r ui.Rect, want s.Color, distance int) bool {
	img := tt.Image()
	abs := func(a, b uint8) int {
		if a > b {
			return int(a - b)
		}
		return int(b - a)
	}
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			got := img.RGBAAt(x, y)
			if abs(got.R, want.R)+abs(got.G, want.G)+abs(got.B, want.B) <= distance {
				return true
			}
		}
	}
	return false
}

// firstInkX is the first column at or after x0 with ink in the area.
func firstInkX(tt *ui.Tester, r ui.Rect, x0 float32, bg s.Color) float32 {
	img := tt.Image()
	for x := int(x0); x < int(r.X+r.W); x++ {
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			if !near(img.RGBAAt(x, y), bg) {
				return float32(x)
			}
		}
	}
	return -1
}

func TestPaneActionHasTheGlassRimTheGlowAndASemiboldLabel(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		view := func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(40)).Children(func() {
				PaneAction(PaneActionSpec{ID: "compose", Label: Fixed("New mail"), Icon: testIcon})
			})
		}
		tt := newTester(t, view, 300, 200, a.options())
		b := mustAccess(t, tt, "New mail").Bounds
		if !approx(b.H, a.scaled(36), 0.6) {
			t.Errorf("the action is %v high, want 36", b.H)
		}
		assertColor(t, "rim", pixelAt(tt, b.X+b.W/2, b.Y), p.Glass.Rim.Alpha(0.35).Over(p.Primary))
		tinted := func(c s.Color) int { return int(c.B) - int(c.R) }
		below, far := colorAt(tt, b.X+b.W/2, b.Y+b.H+4), colorAt(tt, b.X+b.W/2, b.Y+b.H+30)
		if tinted(below) <= tinted(far) {
			t.Errorf("under the action %+v is no bluer than far from it %+v, want its accent glow", below, far)
		}
	})
}

func TestPaneActionLabelIsSemibold(t *testing.T) {
	p := theme.Light()
	view := func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(40)).Children(func() {
			PaneAction(PaneActionSpec{ID: "compose", Label: Fixed("New mail")})
		})
	}
	tt := newTester(t, view, 300, 200)
	b := mustAccess(t, tt, "New mail").Bounds
	inside := ui.Rect{X: b.X + 4, Y: b.Y + 4, W: b.W - 8, H: b.H - 8}
	got := inkWidth(tt, inside, p.Primary)
	want := sampleInkWidth(t, "New mail", s.FontSize(theme.Body), s.FontWeight(s.Semibold), s.TextColor(p.Text))
	if got != want {
		t.Errorf("the label's letters are %d px wide, want %d, those of Semibold", got, want)
	}
}

func TestToolbarIconButtonIsA36PxSquareThatWashesOnHover(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		view := func() {
			ui.Row().Style(s.Padding(theme.SpaceXL)).Children(func() {
				ToolbarIconButton(Fixed(GlassPillAction{ID: "sidebar", Label: "Hide sidebar", Icon: icons.SidebarCollapse}), theme.IconM)
			})
		}
		tt := newTester(t, view, 300, 200, a.options())
		b := mustAccess(t, tt, "Hide sidebar").Bounds
		if !approx(b.W, a.scaled(36), 0.6) || !approx(b.H, a.scaled(36), 0.6) {
			t.Errorf("the button is %vx%v, want 36 square", b.W, b.H)
		}
		inside := func() (float32, float32) { return b.X + 3, b.Y + b.H/2 }
		x, y := inside()
		assertColor(t, "no surface at rest", pixelAt(tt, x, y), p.Content)
		tt.MoveTo(center(b))
		tt.Frame()
		assertColor(t, "hover wash", pixelAt(tt, x, y), p.ListHover.Over(p.Content))
		corner := pixelAt(tt, b.X, b.Y)
		if !near(corner, p.Content) {
			t.Errorf("the corner is %+v, want it cut by an 8 px radius", corner)
		}
	})
}

func glassGroup(actions ...GlassPillAction) func() {
	return func() {
		ui.Row().Key("row").Style(s.Padding(theme.SpaceXL)).Children(func() {
			GlassPillGroup("group", "Actions", Fixed(actions))
		})
	}
}

func TestGlassPillOfOneActionHasA28PxButton(t *testing.T) {
	one := glassGroup(GlassPillAction{ID: "sync", Label: "Sync", Icon: icons.Sync})
	two := glassGroup(
		GlassPillAction{ID: "sync", Label: "Sync", Icon: icons.Sync},
		GlassPillAction{ID: "flag", Label: "Flag", Icon: icons.Flag},
	)
	solo := newTester(t, one, 300, 200)
	pair := newTester(t, two, 300, 200)
	if b := mustAccess(t, solo, "Sync").Bounds; b.W != theme.ControlHeightSmall {
		t.Errorf("the only button is %v wide, want 28", b.W)
	}
	if b := mustAccess(t, pair, "Sync").Bounds; b.W != 36 {
		t.Errorf("a button among two is %v wide, want 36", b.W)
	}
	group, both := mustRole(t, solo, ui.RoleToolbar, "Actions").Bounds, mustRole(t, pair, ui.RoleToolbar, "Actions").Bounds
	if group.W >= both.W/2+10 {
		t.Errorf("the pill of one action is %v wide against %v for two, want it close to a circle", group.W, both.W)
	}
}

func TestGlassPillGroupWithNoDividersLeavesOutTheRuleBetweenActions(t *testing.T) {
	p := theme.Light()
	actions := func() []GlassPillAction {
		return []GlassPillAction{
			{ID: "bold", Label: "Bold", Icon: icons.TextBold},
			{ID: "italic", Label: "Italic", Icon: icons.TextItalic},
		}
	}
	rule := func(opts GlassPillOptions) bool {
		view := func() {
			ui.Row().Style(s.Padding(theme.SpaceXL)).Children(func() {
				GlassPillGroupWith("format", "Formatting", opts, actions)
			})
		}
		tt := newTester(t, view, 300, 200)
		first, second := mustAccess(t, tt, "Bold").Bounds, mustAccess(t, tt, "Italic").Bounds
		gap := first.X + first.W
		img := tt.Image()
		for x := int(gap); x < int(second.X); x++ {
			if near(img.RGBAAt(x, int(first.Y+first.H/2)), p.HairlineStrong.Over(p.Glass.Pill.Over(p.Content))) {
				return true
			}
		}
		return false
	}
	if !rule(GlassPillOptions{}) {
		t.Fatal("the default pill draws no rule between its actions")
	}
	if rule(GlassPillOptions{NoDividers: true}) {
		t.Error("a pill with NoDividers still draws a rule")
	}
}

func TestToastTextIs13PxAndTheCloseButtonIsSevenFromTheEnd(t *testing.T) {
	app := &feedbackApp{}
	tt := newTester(t, app.view, 800, 400)
	app.show(tt, StatusToastSpec{Kind: StatusSuccess, Message: "Folder moved", ActionLabel: "Undo", OnAction: app.action()})
	p := theme.Light()
	pill := status(t, tt).Bounds
	chip := mustRole(t, tt, ui.RoleButton, "Undo").Bounds
	closeBtn := mustRole(t, tt, ui.RoleButton, "Dismiss").Bounds

	// The title lies between the 16 px glyph and the action.
	titleArea := ui.Rect{X: pill.X + 14 + 16 + 8, Y: pill.Y + 4, W: chip.X - 8 - (pill.X + 14 + 16 + 8), H: pill.H - 8}
	title := inkWidth(tt, titleArea, colorAt(tt, titleArea.X, titleArea.Y))
	if want := sampleInkWidth(t, "Folder moved", s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(p.Text)); title < want-1 || title > want+1 {
		t.Errorf("the title's letters are %d px wide, want %d, those of 13 px Medium", title, want)
	}
	// The area stops 8 px in from each end, so the chip's rounded ends never
	// count as ink, whatever width the host's font gives the label.
	label := ui.Rect{X: chip.X + 8, Y: chip.Y + 4, W: chip.W - 16, H: chip.H - 8}
	action := inkWidth(tt, label, colorAt(tt, chip.X+chip.W/2, chip.Y+2))
	if want := sampleInkWidth(t, "Undo", s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(p.Text)); action < want-1 || action > want+1 {
		t.Errorf("the action's letters are %d px wide, want %d, those of 13 px Semibold", action, want)
	}
	if gap := pill.X + pill.W - (closeBtn.X + closeBtn.W); !approx(gap, 8, 0.6) {
		t.Errorf("the close button is %v px from the pill's end, want 7 of padding and the 1 px rim", gap)
	}
}

func TestInlineLoadingIsACenteredColumnOfASpinnerAndItsLabel(t *testing.T) {
	view := func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
			InlineLoading("Loading message")
		})
	}
	tt := newTester(t, view, 400, 300)
	spinner := mustRole(t, tt, ui.RoleProgress, "In progress").Bounds
	label := textBounds(t, tt, "Loading message")
	if !approx(spinner.H, 20, 0.6) || !approx(spinner.W, 20, 0.6) {
		t.Errorf("the spinner is %vx%v, want 20 square", spinner.W, spinner.H)
	}
	if !approx(spinner.X+spinner.W/2, label.X+label.W/2, 1) {
		t.Errorf("the spinner is centered at %v and the label at %v", spinner.X+spinner.W/2, label.X+label.W/2)
	}
	if gap := label.Y - (spinner.Y + spinner.H); gap < 9 || gap > 12 {
		t.Errorf("the label is %v px under the spinner, want a 10 px gap", gap)
	}
}

func TestModalPanelIsTheGlassModalSurface(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		var frame ModalFrame
		view := func() {
			ui.Text("Workspace")
			Modal(&frame, ModalSpec{
				ID: "dialog", Label: "Preferences", Width: 400, Height: 300,
				Content: func(ModalPanel) { ui.Text("Body") },
			})
		}
		tt := newTester(t, view, 800, 600, a.options())
		dialog := mustRole(t, tt, ui.RoleDialog, "Preferences").Bounds
		got := pixelAt(tt, dialog.X+dialog.W-30, dialog.Y+dialog.H-30)
		want := p.Glass.Modal.Over(p.Overlay.Over(p.Content))
		if !near(got, want) {
			t.Errorf("the panel fill is %+v, want the glass modal %+v over the scrim", got, want)
		}
	})
}

func TestInsetGroupGlassIsAPillSurface(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		view := func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
				InsetGroup(InsetGroupSpec{ID: "settings", Label: "Appearance", Glass: true, Rows: Fixed([]InsetRow{
					{ID: "one", Build: func() { ui.Box().Style(s.Height(40)) }},
				})})
			})
		}
		tt := newTester(t, view, 400, 300, a.options())
		b := mustRole(t, tt, ui.RoleGroup, "Appearance").Bounds
		fill := p.Glass.Pill.Over(p.Content)
		assertColor(t, "fill", pixelAt(tt, b.X+b.W/2, b.Y+b.H/2), fill)
		assertColor(t, "rim", pixelAt(tt, b.X+b.W/2, b.Y), p.Glass.PillRim.Over(fill))
	})
}

// fillRows counts the rows of the column at x that show the fill, from y0 down.
func fillRows(tt *ui.Tester, x, y0, y1 float32, fill s.Color) int {
	img := tt.Image()
	n := 0
	for y := int(y0); y < int(y1); y++ {
		if near(img.RGBAAt(int(x), y), fill) {
			n++
		}
	}
	return n
}

func TestCategoryChipIsABorderlessWashOf20Px(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		colors := p.CategoryColors(7)
		view := func() {
			ui.Row().Style(s.Padding(theme.SpaceXL), s.Gap(theme.SpaceL), s.Align(s.Start)).Children(func() {
				CategoryChip(CategoryChipSpec{Label: "Planning", Colors: colors})
				CategoryChip(CategoryChipSpec{Label: "Reading", Colors: colors, Height: 22})
			})
		}
		tt := newTester(t, view, 400, 200, a.options())
		fill := colors.Fill.Over(p.Content)
		label := textBounds(t, tt, "Planning")
		reader := textBounds(t, tt, "Reading")
		// The column just before the label, past the dot, is the chip's full height.
		for _, tc := range []struct {
			name   string
			label  ui.Rect
			height float32
		}{{"list chip", label, 20}, {"reader chip", reader, 22}} {
			x := tc.label.X - 3
			rows := fillRows(tt, x, tc.label.Y-30, tc.label.Y+tc.label.H+30, fill)
			if want := int(a.scaled(tc.height)); rows < want-1 || rows > want+1 {
				t.Errorf("%s is %d px high, want %d with no border rows", tc.name, rows, want)
			}
			if border := pixelAt(tt, x, tc.label.Y+tc.label.H/2-a.scaled(tc.height)/2); !near(border, fill) {
				t.Errorf("%s: the top row is %+v, want the wash with no border", tc.name, border)
			}
		}
		dotX := label.X - 6 - 3
		dotY := label.Y + label.H/2
		assertColor(t, "dot", pixelAt(tt, dotX, dotY), colors.Dot)
		if near(pixelAt(tt, dotX+4, dotY), colors.Dot) || near(pixelAt(tt, dotX-4, dotY), colors.Dot) {
			t.Error("the dot is wider than 6 px")
		}
		if !hasInkLike(tt, label, p.Text, 60) {
			t.Errorf("the label is not in the text color %+v", p.Text)
		}
	})
}

type iconMenuApp struct{ chosen []string }

func (a *iconMenuApp) build(m *ui.Menu) {
	choose := func(name string) func() { return func() { a.chosen = append(a.chosen, name) } }
	MenuItem(m, MenuItemSpec{Label: "Preview", Icon: icons.Eye, OnClick: choose("preview")})
	MenuItem(m, MenuItemSpec{Label: "Delete", Icon: icons.Trash, Danger: true, OnClick: choose("delete")})
	MenuItem(m, MenuItemSpec{Label: "Move", Icon: icons.FolderMove, Disabled: true, OnClick: choose("move")})
}

func (a *iconMenuApp) view() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
		row := ui.Row().Key("row").Label("Message row").Style(s.Padding(theme.SpaceM))
		row.PopoverMenu(GlassMenu(a.build))
		row.Children(func() { ui.Text("Quarterly planning") })
	})
}

// iconArea is where an item draws its 16 px icon: after the row's 8 px of
// start padding.
func iconArea(item ui.Rect) ui.Rect {
	return ui.Rect{X: item.X + 8, Y: item.Y, W: 16, H: item.H}
}

func TestMenuItemsDrawA16PxIconBeforeTheLabel(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &iconMenuApp{}
		tt := newTester(t, app.view, 700, 500, a.options())
		openMenu(t, tt, false)

		fill := p.Glass.Menu.Over(p.Content)
		for name, want := range map[string]s.Color{"Preview": p.TextMuted, "Delete": p.Danger.Base, "Move": p.TextDisabled} {
			item := mustRole(t, tt, ui.RoleMenuItem, name).Bounds
			if !hasInkLike(tt, iconArea(item), want, 90) {
				t.Errorf("%s has no icon in %+v", name, want)
			}
			// 8 px of padding, a 16 px icon and a 10 px gap come before the label.
			from := item.X + 8 + a.scaled(16) + 4
			if got, wantX := firstInkX(tt, item, from, fill), item.X+8+a.scaled(16)+10; got < wantX-1 || got > wantX+3 {
				t.Errorf("%s's label starts at %v, want about %v", name, got, wantX)
			}
		}
		if !mustRole(t, tt, ui.RoleMenuItem, "Move").Disabled {
			t.Error("Move is not disabled for assistive technology")
		}
	})
}

func TestMenuItemIconFollowsTheHighlightAndTheItemStaysChoosable(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &iconMenuApp{}
		tt := newTester(t, app.view, 700, 500, a.options())
		openMenu(t, tt, false)

		tt.Key(0, ui.KeyDown)
		item := mustRole(t, tt, ui.RoleMenuItem, "Preview").Bounds
		// MyGo draws the highlight, a solid accent, so the icon takes the
		// highlight's text color to stay legible on it.
		assertColor(t, "MyGo's highlight", pixelAt(tt, item.X+item.W-6, item.Y+item.H/2), p.Primary)
		if !hasInkLike(tt, iconArea(item), p.OnPrimary, 90) {
			t.Errorf("the highlighted item's icon is not in %+v", p.OnPrimary)
		}
		tt.Key(0, ui.KeyEnter)
		if len(app.chosen) != 1 || app.chosen[0] != "preview" {
			t.Errorf("chosen = %v, want the highlighted item", app.chosen)
		}
	})
}

func TestGlassMenuPanelHasATenPixelRadiusAndTheGlassEdge(t *testing.T) {
	forEachAppearance(t, func(t *testing.T, a appearance) {
		p := a.palette()
		app := &iconMenuApp{}
		tt := newTester(t, app.view, 700, 500, a.options())
		panel := openMenu(t, tt, false).Bounds
		fill := p.Glass.Menu.Over(p.Content)
		assertColor(t, "edge", pixelAt(tt, panel.X+panel.W/2, panel.Y), p.Glass.Edge.Over(fill))
		// 4 px along and 1 px down crosses the rim of a 10 px corner. A 12 px
		// corner leaves that pixel outside, and an 8 px one inside the fill.
		corner := pixelAt(tt, panel.X+4, panel.Y+1)
		if near(corner, p.Content) || near(corner, fill) {
			t.Errorf("the corner pixel is %+v, want the rim of a 10 px radius", corner)
		}
	})
}

func TestPillSegmentedHugsItsSegmentsOnRequest(t *testing.T) {
	width := func(hug bool) float32 {
		view := func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
				PillSegmented(PillSegmentedSpec{
					ID: "view", Label: "View", Hug: hug,
					Segments: Fixed([]PillSegment{{Label: "List", Icon: icons.Menu}, {Label: "Grid", Icon: icons.GridFour}}),
				})
			})
		}
		tt := newTester(t, view, 500, 200)
		return mustRole(t, tt, ui.RoleRadioGroup, "View").Bounds.W
	}
	hugging, filling := width(true), width(false)
	if want := float32(2*36 + 2 + 2*2); !approx(hugging, want, 1) {
		t.Errorf("a hugging track is %v wide, want %v", hugging, want)
	}
	if filling <= hugging+100 {
		t.Errorf("the default track is %v wide, want it to fill the 452 px it is given", filling)
	}
}

func TestPillSegmentedLabelsAre13PxMediumAndTheChosenOneSemibold(t *testing.T) {
	p := theme.Light()
	view := func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.SpaceXL)).Children(func() {
			selected := ui.NewSignal(0)
			PillSegmented(PillSegmentedSpec{
				ID: "mode", Label: "Mode", Selected: selected, Hug: true,
				Segments: Fixed([]PillSegment{{Label: "Plain text"}, {Label: "Rich text"}}),
			})
		})
	}
	tt := newTester(t, view, 500, 200)
	letters := func(name string, bg s.Color) int {
		b := mustRole(t, tt, ui.RoleRadio, name).Bounds
		return inkWidth(tt, ui.Rect{X: b.X + 4, Y: b.Y + 4, W: b.W - 8, H: b.H - 8}, bg)
	}
	chosen, resting := letters("Plain text", p.SegmentThumb), letters("Rich text", p.Active.Over(p.Content))
	wantChosen := sampleInkWidth(t, "Plain text", s.FontSize(theme.Label), s.FontWeight(s.Semibold), s.TextColor(p.Text))
	wantResting := sampleInkWidth(t, "Rich text", s.FontSize(theme.Label), s.FontWeight(s.Medium), s.TextColor(p.Text))
	if chosen < wantChosen-1 || chosen > wantChosen+1 {
		t.Errorf("the chosen label's letters are %d px wide, want %d, those of 13 px Semibold", chosen, wantChosen)
	}
	if resting < wantResting-1 || resting > wantResting+1 {
		t.Errorf("the other label's letters are %d px wide, want %d, those of 13 px Medium", resting, wantResting)
	}
}

// A weight of 700 is one the design never uses, so a bold label is a mistake.
func TestComponentsNeverSetTheBoldWeight(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(src), "\n") {
			if strings.Contains(line, "s.Bold") || strings.Contains(line, "style.Bold") {
				t.Errorf("%s:%d sets the Bold weight, use s.Semibold or s.Medium", file, n+1)
			}
		}
	}
}
