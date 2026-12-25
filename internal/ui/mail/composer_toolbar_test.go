package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

const toggleName = "Aa formatting"

func (r *popupRig) toolbar() (ui.AccessInfo, bool) {
	r.tt.Frame()
	return r.tt.AccessByRole(ui.RoleToolbar, popupName)
}

func (r *popupRig) openToolbar() {
	r.t.Helper()
	if err := r.tt.Click(toggleName); err != nil {
		r.t.Fatal(err)
	}
	if _, ok := r.toolbar(); !ok {
		r.t.Fatal("the toolbar did not open")
	}
}

func TestAaOpensAndClosesTheToolbarAndStartsClosed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	if _, ok := r.toolbar(); ok {
		t.Fatal("the toolbar starts open")
	}
	toggle, ok := r.tt.AccessByRole(ui.RoleButton, toggleName)
	if !ok {
		t.Fatalf("no Aa button; texts=%q", r.tt.Texts())
	}
	if toggle.Description != "Formatting" {
		t.Errorf("tooltip = %q, want Formatting", toggle.Description)
	}
	if !r.tt.HasText("Aa") {
		t.Error("the button does not show Aa")
	}
	r.openToolbar()
	if err := r.tt.Click(toggleName); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.toolbar(); ok {
		t.Fatal("Aa did not close the toolbar")
	}
	// It starts closed in every new message, also after it was left open.
	r.openToolbar()
	r.h.view.commit(r.h.view.closeComposer)
	openComposer(t, r.h, r.tt, "New mail", composerNewMessage)
	if _, ok := r.toolbar(); ok {
		t.Fatal("a new message started with the toolbar open")
	}
}

func TestToolbarFormatsTheSelectionAndKeepsTheFocus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.openToolbar()
	r.selectWord(32)
	before := r.sel()
	start := before[0]
	for _, label := range []string{"Bold", "Italic", "Underline", "Strikethrough", "Code", "Heading", "Bulleted list", "Numbered list", "Quote", "Link"} {
		if _, ok := r.tt.AccessByRole(ui.RoleToggleButton, label); !ok {
			t.Errorf("the toolbar lacks %q", label)
		}
	}
	attrs := func() richtext.Attributes { return r.cs.doc.Text().AttributesAt(start) }
	for _, step := range []struct {
		button string
		on     func() bool
	}{
		{"Bold", func() bool { return attrs().Bold() }},
		{"Italic", func() bool { return attrs().Italic }},
		{"Underline", func() bool { return attrs().Underline }},
		{"Strikethrough", func() bool { return attrs().Strikethrough }},
		{"Code", func() bool { return attrs().Code }},
	} {
		for _, want := range []bool{true, false} {
			if err := r.tt.Click(step.button); err != nil {
				t.Fatal(err)
			}
			if step.on() != want {
				t.Errorf("%s: formatted = %v, want %v", step.button, step.on(), want)
			}
		}
	}
	for _, step := range []struct {
		button string
		on     func(richtext.ParagraphStyle) bool
	}{
		{"Heading", func(p richtext.ParagraphStyle) bool { return p.Heading == composerHeadingLevel }},
		{"Bulleted list", func(p richtext.ParagraphStyle) bool { return p.List == richtext.Bullets }},
		{"Numbered list", func(p richtext.ParagraphStyle) bool { return p.List == richtext.Numbers }},
		{"Quote", func(p richtext.ParagraphStyle) bool { return p.Quote }},
	} {
		for _, want := range []bool{true, false} {
			if err := r.tt.Click(step.button); err != nil {
				t.Fatal(err)
			}
			if got := step.on(r.cs.doc.Text().ParagraphStyleAt(start)); got != want {
				t.Errorf("%s: styled = %v, want %v", step.button, got, want)
			}
		}
	}
	if !r.tt.Focused(plainBodyLabelOf(composerNewMessage)) || r.sel() != before {
		t.Errorf("the toolbar took the focus or the selection: selection %v, was %v", r.sel(), before)
	}
}

func TestPopupStaysAwayWhileTheToolbarIsOpen(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	r.openToolbar()
	toolbars := 0
	for _, info := range r.tt.AccessAll() {
		if info.Role == ui.RoleToolbar && info.Name == popupName {
			toolbars++
		}
	}
	if toolbars != 1 {
		t.Fatalf("%d formatting bars are shown, want only the toolbar", toolbars)
	}
	r.selectWord(98)
	if bar, _ := r.toolbar(); bar.Bounds.Y < r.editor().Y+r.editor().H/2 {
		t.Errorf("the bar at %v is not the toolbar at the foot of the page", bar.Bounds)
	}
}

// The toolbar floats 12 DIPs above the page bottom, centered on the text column,
// and stays inside a small window and at 1.5x text.
func TestToolbarFloatsCenteredOnTheColumn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		w, h  float32
		scale float32
	}{{"wide window", 1500, 900, 1}, {"small window", 700, 480, 1}, {"1.5x text", 1100, 800, 1.5}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPopupRig(t, 3)
			r.tt.SetScale(tc.scale)
			r.tt.Resize(tc.w, tc.h)
			r.tt.Frame()
			r.openToolbar()
			bar, _ := r.toolbar()
			box := r.editor()
			if bar.Bounds.X < box.X-0.5 || bar.Bounds.X+bar.Bounds.W > box.X+box.W+0.5 {
				t.Errorf("the toolbar %v leaves the page %v", bar.Bounds, box)
			}
			if gap := box.Y + box.H - (bar.Bounds.Y + bar.Bounds.H); gap < toolbarBottomGap-0.5 || gap > toolbarBottomGap+0.5 {
				t.Errorf("the toolbar is %v above the page bottom, want %v", gap, toolbarBottomGap)
			}
			column := box.X + theme24 + composerColumnWidth/2
			if wide := box.W >= composerColumnWidth+2*theme24; wide {
				if mid := bar.Bounds.X + bar.Bounds.W/2; mid < column-1 || mid > column+1 {
					t.Errorf("the toolbar is centered at %v, want the column's %v", mid, column)
				}
			}
		})
	}
}

const theme24 = 24

func TestAccountWithoutHTMLHasNoAaAndNoToolbar(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3, domainaccount.MailActionSendHTML)
	if _, ok := r.tt.AccessByRole(ui.RoleButton, toggleName); ok || r.tt.HasText("Aa") {
		t.Fatalf("the footer has Aa; texts=%q", r.tt.Texts())
	}
	r.h.view.commit(r.cs.toggleToolbar)
	if _, ok := r.toolbar(); ok {
		t.Fatal("an account that cannot send HTML got the toolbar")
	}
}

func TestToolbarAndAaGoInertWhileTheMessageIsSending(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.openToolbar()
	r.h.view.commit(func() { r.cs.inFlight = true })
	r.tt.Frame()
	if toggle, _ := r.tt.AccessByRole(ui.RoleButton, toggleName); !toggle.Disabled {
		t.Error("Aa is enabled while sending")
	}
	if bold, ok := r.tt.AccessByRole(ui.RoleToggleButton, "Bold"); !ok || !bold.Disabled {
		t.Errorf("Bold is enabled while sending: found=%v", ok)
	}
}

// Save draft sits on the card fill with a firm hairline, as in the design.
func TestSaveDraftIsDrawnOnTheCardFillWithAFirmHairline(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			r := newPopupRig(t, 3)
			r.tt.SetDark(dark)
			r.tt.Frame()
			save, ok := r.tt.AccessByRole(ui.RoleButton, "Save draft")
			if !ok {
				t.Fatalf("no Save draft button; texts=%q", r.tt.Texts())
			}
			p := theme.For(dark)
			b := save.Bounds
			middle := b.H / 2
			edge := ui.Rect{X: b.X, Y: b.Y + middle - 1, W: 1, H: 2}
			inside := ui.Rect{X: b.X + 3, Y: b.Y + middle - 1, W: 2, H: 2}
			if !hasColorIn(r.tt, edge, p.HairlineStrong.Over(p.Card), 4) {
				t.Errorf("the border of Save draft is not the firm hairline")
			}
			if !hasColorIn(r.tt, inside, p.Card, 2) {
				t.Errorf("Save draft is not filled with the card color")
			}
		})
	}
}
