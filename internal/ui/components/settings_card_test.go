package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

type cardApp struct {
	reduceMotion bool
	body         []func()
	description  string
	leading      bool
}

func (a *cardApp) view() {
	theme.Install(false)
	ui.Column().Style(s.Padding(theme.SpaceL)).Children(func() {
		spec := SettingsCardSpec{
			ID:          "motion",
			Title:       "Reduce motion",
			Description: a.description,
			Trailing: func() {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep a.reduceMotion in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				ui.Switch(&a.reduceMotion).Key("switch").Label("Reduce motion switch")
			},
			Rows: a.body,
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.leading {
			spec.Leading = func() { ui.Icon(testIcon).Style(s.FontSize(theme.Subtitle())) }
		}
		SettingsCard(spec)
	})
}

func TestSettingsCardGroupsItsTitleDescriptionAndControl(t *testing.T) {
	app := &cardApp{description: "Turns off animation", leading: true}
	tt := ui.NewTester(app.view, 800, 400)
	card, ok := tt.AccessByRole(ui.RoleGroup, "Reduce motion")
	if !ok {
		t.Fatalf("no group named by the card title; texts %q", tt.Texts())
	}
	if !tt.HasText("Turns off animation") {
		t.Error("description missing")
	}
	toggle := mustAccess(t, tt, "Reduce motion switch")
	if toggle.Bounds.X < card.Bounds.X || toggle.Bounds.X+toggle.Bounds.W > card.Bounds.X+card.Bounds.W {
		t.Errorf("the trailing control %v is outside the card %v", toggle.Bounds, card.Bounds)
	}
	// Wide: the control sits at the end of the header row, beside the title.
	title := mustRole(t, tt, ui.RoleText, "Reduce motion")
	if toggle.Bounds.X < title.Bounds.X+title.Bounds.W {
		t.Errorf("control at x=%v should sit after the title ending at %v", toggle.Bounds.X, title.Bounds.X+title.Bounds.W)
	}
	if err := tt.Click("Reduce motion switch"); err != nil {
		t.Fatal(err)
	}
	if !app.reduceMotion {
		t.Error("the trailing control did not change the setting")
	}
}

func TestSettingsCardWrapsTheTrailingControlBelowTheTextWhenNarrow(t *testing.T) {
	app := &cardApp{description: "Turns off animation"}
	tests := []struct {
		name      string
		width     int
		wantBelow bool
	}{
		{name: "wide", width: 800, wantBelow: false},
		{name: "compact", width: 300, wantBelow: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(app.view, tc.width, 400)
			title := mustRole(t, tt, ui.RoleText, "Reduce motion").Bounds
			toggle := mustAccess(t, tt, "Reduce motion switch").Bounds
			below := toggle.Y >= title.Y+title.H
			if below != tc.wantBelow {
				t.Errorf("control %v relative to title %v: below = %v, want %v", toggle, title, below, tc.wantBelow)
			}
			if toggle.X+toggle.W > float32(tc.width) {
				t.Errorf("the control overflows a %d px window: %v", tc.width, toggle)
			}
		})
	}
}

func TestSettingsCardBodyRowsSitUnderHairlines(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		view := func() {
			theme.Install(false)
			SettingsCard(SettingsCardSpec{ID: "card", Title: "Account", Rows: []func(){
				func() { ui.Text("First row") },
				func() { ui.Text("Second row") },
			}})
		}
		tt := ui.NewTesterWith(view, 600, 400, ui.TesterOptions{Dark: dark})
		first, ok1 := tt.Find("First row")
		second, ok2 := tt.Find("Second row")
		title := mustRole(t, tt, ui.RoleText, "Account").Bounds
		if !ok1 || !ok2 {
			t.Fatalf("rows missing, texts %q", tt.Texts())
		}
		if !(title.Y < first.Y && first.Y < second.Y) {
			t.Errorf("rows are not stacked under the title: %v %v %v", title.Y, first.Y, second.Y)
		}
		card, _ := tt.AccessByRole(ui.RoleGroup, "Account")
		assertColor(t, "card surface", pixelAt(tt, card.Bounds.X+card.Bounds.W-20, second.Y), p.Card)
		// The hairline lies on the first row's top edge, between title and row.
		found := false
		for y := title.Y + title.H; y < first.Y; y++ {
			if near(pixelAt(tt, card.Bounds.X+card.Bounds.W/2, y), p.Divider.Over(p.Card)) {
				found = true
			}
		}
		if !found {
			t.Errorf("dark=%v: no hairline between the header and the first row", dark)
		}
	}
}

func TestSettingsCardWithoutRowsIsJustAHeader(t *testing.T) {
	view := func() {
		theme.Install(false)
		SettingsCard(SettingsCardSpec{ID: "card", Title: "Server"})
	}
	tt := ui.NewTester(view, 600, 400)
	card, ok := tt.AccessByRole(ui.RoleGroup, "Server")
	if !ok || card.Bounds.H > 80 {
		t.Errorf("card %+v found %v, want a single header row", card.Bounds, ok)
	}
}
