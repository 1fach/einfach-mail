package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// keepFocusApp pairs a text field with one formatting pill, as the composer's
// rich text bar does.
type keepFocusApp struct {
	keep    bool
	text    string
	input   ui.Handle
	clicks  int
	focused bool
}

func (a *keepFocusApp) view() {
	theme.Install(false)
	ui.Column().Style(s.Padding(theme.SpaceXL), s.Gap(theme.SpaceM)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.text in a *ui.Signal and pass it
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		ui.TextInput(&a.text).Key("notes").Label("Notes").Bind(&a.input)
		GlassPillGroup("format", "Formatting",
			GlassPillAction{ID: "bold", Label: "Bold", Icon: icons.TextBold, KeepFocus: a.keep, OnClick: func() { a.clicks++ }},
		)
		a.focused = a.input.Focused()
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
