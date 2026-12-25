package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

const linkFieldName = "Link editor"

func (r *popupRig) linkField() (ui.Rect, bool) {
	r.tt.Frame()
	info, ok := r.tt.AccessByRole(ui.RoleGroup, linkFieldName)
	return info.Bounds, ok
}

// Ctrl+K on a selection opens the field at the caret, with the keyboard in it,
// and the popup gives way.
func TestLinkFieldOpensByTheCaretAndTakesTheKeyboard(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	r.tt.Key(ui.Cmd, ui.KeyK)
	field, ok := r.linkField()
	if !ok {
		t.Fatalf("Ctrl+K did not open the link field; texts=%q", r.tt.Texts())
	}
	if r.shown() {
		t.Error("the popup shows with the link field")
	}
	if !r.tt.Focused("Link address") {
		t.Error("the keyboard is not in the link field")
	}
	if want := linkFieldHeight; field.H < want-1 || field.H > want+1 {
		t.Errorf("field height = %v, want %v", field.H, want)
	}
	if want := linkFieldWidth; field.W < want-1 || field.W > want+1 {
		t.Errorf("field width = %v, want %v", field.W, want)
	}
	box := r.editor()
	if field.X < box.X || field.X+field.W > box.X+box.W || field.Y < box.Y || field.Y+field.H > box.Y+box.H {
		t.Errorf("the field %v leaves the editor %v", field, box)
	}
	caret, _ := r.cs.doc.CaretRect()
	line := ui.Rect{X: box.X + caret.X, Y: box.Y + caret.Y, W: 1, H: caret.H}
	if overlaps(field, line) {
		t.Errorf("the field %v covers the caret line %v", field, line)
	}
}

func TestLinkFieldEnterAppliesAndEscapeClosesToTheMessage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	before := r.sel()
	r.tt.Key(ui.Cmd, ui.KeyK)
	r.tt.Type("https://example.test/plan")
	r.tt.Key(0, ui.KeyEnter)
	if _, ok := r.linkField(); ok {
		t.Fatal("Enter left the link field open")
	}
	if got := r.cs.doc.Text().AttributesAt(before[0]).Link; got != "https://example.test/plan" {
		t.Fatalf("link = %q", got)
	}

	r.tt.Key(ui.Cmd, ui.KeyK)
	if _, ok := r.linkField(); !ok {
		t.Fatal("the field did not open on the link")
	}
	r.tt.Key(0, ui.KeyEscape)
	if _, ok := r.linkField(); ok {
		t.Fatal("Escape left the link field open")
	}
	if !r.tt.Focused(plainBodyLabelOf(composerNewMessage)) {
		t.Error("Escape did not give the keyboard back to the message")
	}
	if r.sel() != before {
		t.Errorf("the selection moved from %v to %v", before, r.sel())
	}
}

func TestLinkFieldNamesAreVisibleAndErrorsAreSaidInPlace(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	r.tt.Key(ui.Cmd, ui.KeyK)
	r.tt.Type("javascript:alert(1)")
	r.tt.Key(0, ui.KeyEnter)
	field, ok := r.linkField()
	if !ok {
		t.Fatal("a refused address closed the field")
	}
	if !r.tt.HasText(linkRefused) {
		t.Fatalf("no error shown; texts=%q", r.tt.Texts())
	}
	if !r.tt.Focused("Link address") {
		t.Error("the keyboard left the field after a refusal")
	}
	var errBox ui.Rect
	for _, info := range r.tt.AccessAll() {
		if info.Role == ui.RoleAlert && strings.Contains(info.Name, linkRefused) {
			errBox = info.Bounds
		}
	}
	if errBox.W == 0 || overlaps(errBox, field) {
		t.Errorf("the error %v is missing or covers the field %v", errBox, field)
	}
}

func TestLinkFieldFitsASmallWindowAndBigText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		w, h  float32
		scale float32
	}{{"small window", 520, 480, 1}, {"1.5x text", 1100, 800, 1.5}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPopupRig(t, 6)
			r.tt.SetScale(tc.scale)
			r.tt.Resize(tc.w, tc.h)
			r.tt.Frame()
			r.selectWord(32)
			r.tt.Key(ui.Cmd, ui.KeyK)
			field, ok := r.linkField()
			if !ok {
				t.Fatal("the field did not open")
			}
			box := r.editor()
			if field.X < box.X-0.5 || field.X+field.W > box.X+box.W+0.5 {
				t.Errorf("the field %v leaves the editor %v", field, box)
			}
			for _, name := range []string{"Link address", "Apply"} {
				info, ok := r.tt.AccessNamed(name)
				if !ok || info.Offscreen || info.Bounds.W <= 0 {
					t.Errorf("%q is not usable: %+v", name, info)
				}
			}
		})
	}
}

func TestLinkFieldIsFilledSoTheTextDoesNotShowThrough(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, dark := range []bool{false, true} {
		r := newPopupRig(t, 6)
		r.tt.SetDark(dark)
		r.selectWord(32)
		r.tt.Key(ui.Cmd, ui.KeyK)
		field, ok := r.linkField()
		if !ok {
			t.Fatal("the field did not open")
		}
		p := theme.For(dark)
		edge := ui.Rect{X: field.X + 6, Y: field.Y + field.H/2, W: 2, H: 2}
		if !hasColorIn(r.tt, edge, p.Glass.Pill.Over(p.Card), 3) {
			t.Errorf("dark=%v: the field is not drawn on the opaque pill fill", dark)
		}
	}
}
