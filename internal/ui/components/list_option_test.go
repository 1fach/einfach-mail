package components

import (
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

func TestListNavigationTarget(t *testing.T) {
	tests := []struct {
		name     string
		move     ListNavigation
		selected int
		count    int
		want     int
		wantOK   bool
	}{
		{name: "next in the middle", move: ListNext, selected: 1, count: 4, want: 2, wantOK: true},
		{name: "previous in the middle", move: ListPrevious, selected: 2, count: 4, want: 1, wantOK: true},
		{name: "next stops at the end", move: ListNext, selected: 3, count: 4, want: 3, wantOK: true},
		{name: "previous stops at the start", move: ListPrevious, selected: 0, count: 4, want: 0, wantOK: true},
		{name: "first", move: ListFirst, selected: 2, count: 4, want: 0, wantOK: true},
		{name: "last", move: ListLast, selected: 1, count: 4, want: 3, wantOK: true},
		{name: "next with no selection lands on the first", move: ListNext, selected: NoSelection, count: 4, want: 0, wantOK: true},
		{name: "previous with no selection lands on the last", move: ListPrevious, selected: NoSelection, count: 4, want: 3, wantOK: true},
		{name: "empty list: next", move: ListNext, selected: NoSelection, count: 0, wantOK: false},
		{name: "empty list: last", move: ListLast, selected: 0, count: 0, wantOK: false},
		{name: "single option", move: ListNext, selected: 0, count: 1, want: 0, wantOK: true},
		{name: "unknown move", move: ListNavigation(99), selected: 0, count: 3, wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.move.Target(tc.selected, tc.count)
			if ok != tc.wantOK || (ok && got != tc.want) {
				t.Errorf("Target(%d, %d) = %d, %v; want %d, %v", tc.selected, tc.count, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// listApp is a listbox whose selection, focus and items live here.
type listApp struct {
	items     []string
	selected  int
	activated []string
	focus     FocusGroup[string]
	fill      *OptionFill
	pressed   int
}

func newListApp() *listApp {
	return &listApp{items: []string{"Alpha", "Beta", "Gamma", "Delta"}, selected: 1}
}

func (a *listApp) navigate(move ListNavigation) {
	if target, ok := move.Target(a.selected, len(a.items)); ok {
		a.selected = target
		a.focus.Focus(a.items[target])
	}
}

func (a *listApp) view() {
	theme.Install(false)
	// TODO(mygo 1.0): Width reads ui.Current() itself in 1.0, where this call gave it a context taken elsewhere: call it while that window's view, handlers or effects run, or keep the context in a parameter of another type
	// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
	ui.Column().Width().Style(s.Padding(theme.SpaceS), s.Gap(theme.SpaceS)).Children(func() {
		ui.Button("Before").Key("before")
		ListBox(ListBoxSpec{ID: "list", Label: "Messages", OnNavigate: a.navigate}, func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, item := range a.items {
				ListOption(ListOptionSpec{
					ID:       item,
					Index:    i,
					Count:    len(a.items),
					Selected: i == a.selected,
					TabStop:  i == a.selected || (a.selected == NoSelection && i == 0),
					Fill:     a.fill,
					Focus:    a.focus.Handle(item),
					OnActivate: func() {
						a.activated = append(a.activated, item)
						a.selected = i
					},
				}, func() { ui.Text(item) })
			}
		})
		ui.Button("After").Key("after")
	})
}

func TestListBoxExposesOptionsWithPlaceAndSelection(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	if _, ok := tt.AccessByRole(ui.RoleListBox, "Messages"); !ok {
		t.Fatalf("no listbox named Messages; texts %q", tt.Texts())
	}
	for i, name := range app.items {
		opt := mustRole(t, tt, ui.RoleOption, name)
		if opt.PosInSet != i+1 || opt.SetSize != len(app.items) {
			t.Errorf("%s is option %d of %d, want %d of %d", name, opt.PosInSet, opt.SetSize, i+1, len(app.items))
		}
		if opt.Selected != (i == app.selected) {
			t.Errorf("%s selected = %v", name, opt.Selected)
		}
	}
}

func TestListBoxArrowKeysMoveSelectionAndFocus(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	app.focus.Focus("Beta")
	tt.Frame()
	if !tt.Focused("Beta") {
		t.Fatal("Beta should have focus")
	}
	steps := []struct {
		key         ui.Key
		wantFocused string
	}{
		{ui.KeyDown, "Gamma"},
		{ui.KeyDown, "Delta"},
		{ui.KeyDown, "Delta"}, // stops at the end
		{ui.KeyUp, "Gamma"},
		{ui.KeyHome, "Alpha"},
		{ui.KeyUp, "Alpha"}, // stops at the start
		{ui.KeyEnd, "Delta"},
	}
	for _, step := range steps {
		tt.Key(0, step.key)
		if !tt.Focused(step.wantFocused) {
			t.Fatalf("after %v focus is not on %s", step.key, step.wantFocused)
		}
		if !mustRole(t, tt, ui.RoleOption, step.wantFocused).Selected {
			t.Errorf("after %v %s is not selected", step.key, step.wantFocused)
		}
	}
	for _, other := range []string{"Alpha", "Beta", "Gamma"} {
		if mustRole(t, tt, ui.RoleOption, other).Selected {
			t.Errorf("%s stayed selected", other)
		}
	}
}

func TestListBoxIsOneTabStop(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	if err := tt.Click("Before"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Beta") {
		t.Fatal("Tab from Before should enter the list at the selected option")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("After") {
		t.Error("Tab inside the list should leave it, not step through every option")
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if !tt.Focused("Beta") {
		t.Error("Shift+Tab should return to the selected option")
	}
}

func TestListBoxWithNoSelectionEntersAtTheFirstOption(t *testing.T) {
	app := newListApp()
	app.selected = NoSelection
	tt := ui.NewTester(app.view, 400, 400)
	_ = tt.Click("Before")
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("Alpha") {
		t.Error("Tab should enter an empty selection at the first option")
	}
	tt.Key(0, ui.KeyDown)
	if !tt.Focused("Alpha") {
		t.Error("Down with no selection lands on the first option")
	}
}

func TestListOptionActivatesByClickEnterAndSpace(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	if err := tt.Click("Gamma"); err != nil {
		t.Fatal(err)
	}
	app.focus.Focus("Delta")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	app.focus.Focus("Alpha")
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	if want := []string{"Gamma", "Delta", "Alpha"}; !slices.Equal(app.activated, want) {
		t.Errorf("activated = %v, want %v", app.activated, want)
	}
}

func TestListOptionStateFollowsTheItemWhenTheOrderChanges(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	app.focus.Focus("Gamma")
	tt.Frame()
	app.items = []string{"Gamma", "Alpha", "Beta", "Delta"}
	app.selected = 0
	tt.Frame()
	if !tt.Focused("Gamma") {
		t.Error("focus must stay with the item keyed Gamma after it moved to the top")
	}
	if got := mustRole(t, tt, ui.RoleOption, "Gamma"); got.PosInSet != 1 || !got.Selected {
		t.Errorf("Gamma = pos %d selected %v", got.PosInSet, got.Selected)
	}
}

func TestListOptionFills(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			app := newListApp()
			tt := ui.NewTesterWith(app.view, 400, 400, ui.TesterOptions{Dark: dark})
			sample := func(option string) (x, y float32) {
				b := mustRole(t, tt, ui.RoleOption, option).Bounds
				return b.X + b.W - 8, b.Y + b.H/2
			}
			x, y := sample("Beta")
			assertColor(t, "selected fill", pixelAt(tt, x, y), p.ListActive.Over(p.Content))
			x, y = sample("Alpha")
			assertColor(t, "resting fill", pixelAt(tt, x, y), p.Content)
			tt.Move(x, y)
			assertColor(t, "hover fill", pixelAt(tt, x, y), p.ListHover.Over(p.Content))
		})
	}
}

func TestListOptionCustomFillReplacesTheUnselectedFills(t *testing.T) {
	app := newListApp()
	rest, hover := s.RGB(10, 120, 40), s.RGB(20, 160, 60)
	app.fill = &OptionFill{Rest: rest, Hover: hover}
	tt := ui.NewTester(app.view, 400, 400)
	b := mustRole(t, tt, ui.RoleOption, "Alpha").Bounds
	x, y := b.X+b.W-8, b.Y+b.H/2
	assertColor(t, "custom rest fill", pixelAt(tt, x, y), rest)
	tt.Move(x, y)
	assertColor(t, "custom hover fill", pixelAt(tt, x, y), hover)
	// The selected option still uses the list's own active fill.
	sb := mustRole(t, tt, ui.RoleOption, "Beta").Bounds
	assertColor(t, "selected fill", pixelAt(tt, sb.X+sb.W-8, sb.Y+sb.H/2), theme.Light().ListActive.Over(theme.Light().Content))
}

func TestListOptionFocusRingStaysInsideTheRow(t *testing.T) {
	app := newListApp()
	tt := ui.NewTester(app.view, 400, 400)
	_ = tt.Click("Before")
	tt.Key(0, ui.KeyTab)
	b := mustRole(t, tt, ui.RoleOption, "Beta").Bounds
	// The ring is drawn on the keyboard-focused row's inner edge, not outside
	// it, where a clipping list would cut it off.
	inside := pixelAt(tt, b.X+b.W/2, b.Y+1)
	outside := pixelAt(tt, b.X+b.W/2, b.Y-2)
	if !near(inside, theme.Light().Ring) {
		t.Errorf("no focus ring just inside the row's top edge: %+v", inside)
	}
	if near(outside, theme.Light().Ring) {
		t.Errorf("focus ring drawn outside the row: %+v", outside)
	}
}
