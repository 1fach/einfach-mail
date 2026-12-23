package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// keepFocusApp pairs a text field with one formatting pill, as the composer's
// rich text bar does.
type keepFocusApp struct {
	keep    bool
	input   FocusTarget
	clicks  int
	focused bool
}

func (a *keepFocusApp) view() {
	ui.Column().Style(s.Padding(theme.SpaceXL), s.Gap(theme.SpaceM)).Children(func() {
		a.input.Bind(ui.TextInput(ui.NewSignal("")).Key("notes").Label("Notes"))
		GlassPillGroup("format", "Formatting", Fixed([]GlassPillAction{
			{ID: "bold", Label: "Bold", Icon: icons.TextBold, KeepFocus: a.keep, OnClick: func() { a.clicks++ }},
		}))
		ui.Watch(a.input.Focused, func(on, _ bool) { a.focused = on })
	})
}

func TestGlassPillKeepFocusLeavesTheTextFieldFocusedOnClick(t *testing.T) {
	app := &keepFocusApp{keep: true}
	tt := newTester(t, app.view, 400, 200)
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
	tt := newTester(t, app.view, 400, 200)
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
