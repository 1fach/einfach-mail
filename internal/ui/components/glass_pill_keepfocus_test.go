package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// keepFocusApp pairs a text field with one formatting pill, as the composer's
// rich text bar does.
type keepFocusApp struct {
	keep    bool
	text    string
	input   ui.Handle
	clicks  int
	focused bool
}

func (a *keepFocusApp) view(c *ui.Context) {
	theme.Install(c, false)
	ui.Column(c).Padding(theme.SpaceXL).Gap(theme.SpaceM).Children(func() {
		ui.TextInput(c.Key("notes"), &a.text).Label("Notes").Bind(&a.input)
		GlassPillGroup(c, "format", "Formatting",
			GlassPillAction{ID: "bold", Label: "Bold", Icon: icons.TextBold, KeepFocus: a.keep, OnClick: func() { a.clicks++ }},
		)
		a.focused = a.input.Focused(c)
	})
}

func TestGlassPillKeepFocusLeavesTheTextFieldFocusedOnClick(t *testing.T) {
	app := &keepFocusApp{keep: true}
	tt := ui.NewTester(app.view, 400, 200)
	if err := tt.Click("Notes"); err != nil {
		t.Fatal(err)
	}
	if !app.focused {
		t.Fatal("clicking the field did not focus it")
	}
	if err := tt.Click("Bold"); err != nil {
		t.Fatal(err)
	}
	if app.clicks != 1 {
		t.Errorf("clicks = %d, want the action to run once", app.clicks)
	}
	if !app.focused {
		t.Error("a KeepFocus pill moved the keyboard focus off the text field")
	}
}

func TestGlassPillWithoutKeepFocusTakesTheFocus(t *testing.T) {
	app := &keepFocusApp{}
	tt := ui.NewTester(app.view, 400, 200)
	if err := tt.Click("Notes"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Bold"); err != nil {
		t.Fatal(err)
	}
	if app.focused {
		t.Error("a plain pill left the text field focused, so the KeepFocus test proves nothing")
	}
}
