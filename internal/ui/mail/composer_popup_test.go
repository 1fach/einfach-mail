package mail

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainaccount "einfach-mail/internal/domain/account"
)

const popupName = "Text formatting"

// popupRig is an open composer whose message is a few paragraphs.
type popupRig struct {
	t  *testing.T
	h  *mailTestHarness
	tt *ui.Tester
	cs *composerState
}

func newPopupRig(t *testing.T, paragraphs int, excluded ...domainaccount.MailAction) *popupRig {
	t.Helper()
	h, tt := newRichHarness(t, "", excluded...)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.doc.SetText(pageText(paragraphs))
	cs.doc.SetSelection(0, 0)
	tt.Frame()
	r := &popupRig{t: t, h: h, tt: tt, cs: cs}
	if err := tt.Focus(plainBodyLabelOf(composerNewMessage)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	return r
}

func (r *popupRig) shown() bool {
	r.tt.Frame()
	_, ok := r.tt.AccessByRole(ui.RoleToolbar, popupName)
	return ok
}

func (r *popupRig) sel() [2]int {
	a, z := r.cs.doc.Selection()
	return [2]int{a, z}
}

func (r *popupRig) editor() ui.Rect {
	r.t.Helper()
	info, ok := r.tt.AccessByRole(ui.RoleTextField, plainBodyLabelOf(composerNewMessage))
	if !ok {
		r.t.Fatal("the message field is not shown")
	}
	return info.Bounds
}

func (r *popupRig) popup() ui.Rect {
	r.t.Helper()
	info, ok := r.tt.AccessByRole(ui.RoleToolbar, popupName)
	if !ok {
		r.t.Fatal("the popup is not shown")
	}
	return info.Bounds
}

// at is the window point of rune i, mid caret line. It moves the caret there
// and puts the selection back.
func (r *popupRig) at(i int) ui.Point {
	r.t.Helper()
	a, z := r.sel()[0], r.sel()[1]
	r.cs.doc.SetSelection(i, i)
	r.tt.Frame()
	cr, ok := r.cs.doc.CaretRect()
	if !ok {
		r.t.Fatalf("rune %d is out of view", i)
	}
	r.cs.doc.SetSelection(a, z)
	r.tt.Frame()
	box := r.editor()
	return ui.Point{X: box.X + cr.X + 1, Y: box.Y + cr.Y + cr.H/2}
}

// dragSel selects by a real drag from rune a to rune z.
func (r *popupRig) dragSel(a, z int) {
	r.t.Helper()
	// Showing one end may scroll the other away: go until both stay put, with
	// the caret where the drag starts so that the view stays there.
	r.cs.doc.SetSelection(a, a)
	r.tt.Frame()
	var pa, pz ui.Point
	for range 4 {
		pa, pz = r.at(a), r.at(z)
	}
	r.tt.PressButton(pa, 0, 1)
	r.tt.MoveTo(ui.Point{X: (pa.X + pz.X) / 2, Y: (pa.Y + pz.Y) / 2})
	r.tt.MoveTo(pz)
	r.tt.ReleaseButton(pz, 0)
}

// selectWord selects as a double click does: two presses, the second counting
// two.
func (r *popupRig) selectWord(i int) {
	r.t.Helper()
	p := r.at(i)
	r.tt.PressButton(p, 0, 1)
	r.tt.ReleaseButton(p, 0)
	r.tt.PressButton(p, 0, 2)
	r.tt.ReleaseButton(p, 0)
	if !r.shown() {
		r.t.Fatal("the popup is not shown after a double click")
	}
}

func overlaps(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestPopupShowsOnlyForAFinishedSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	if r.shown() {
		t.Fatal("the popup shows with no selection")
	}
	a, z := r.at(34), r.at(64)
	r.tt.PressButton(a, 0, 1)
	r.tt.MoveTo(z)
	if r.shown() {
		t.Fatal("the popup shows while the pointer button is held")
	}
	r.tt.ReleaseButton(z, 0)
	if !r.shown() {
		t.Fatal("the popup is not shown once the button is up")
	}
}

// The release arrives where the pointer is, also outside the editor and the
// window.
func TestPopupShowsWhenTheButtonIsReleasedOutsideTheEditor(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	a := r.at(34)
	r.tt.PressButton(a, 0, 1)
	r.tt.MoveTo(r.at(64))
	out := ui.Point{X: -20, Y: 5}
	r.tt.MoveTo(out)
	r.tt.ReleaseButton(out, 0)
	if r.sel()[0] == r.sel()[1] {
		t.Fatalf("nothing is selected: %v", r.sel())
	}
	if !r.shown() {
		t.Fatal("the popup stayed hidden after a release outside the editor")
	}
}

func TestPopupWaitsForTheKeyThatExtendsTheSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.cs.doc.SetSelection(20, 20)
	r.tt.Frame()
	r.tt.UseScreenReader()
	r.tt.HoldModifiers(ui.Shift)
	for range 6 {
		r.tt.KeyPress(ui.Shift, ui.KeyRight)
	}
	if r.shown() {
		t.Fatal("the popup shows while an arrow key is down")
	}
	r.tt.KeyRelease(ui.Shift, ui.KeyRight)
	if r.shown() {
		t.Fatal("the popup shows while Shift is held, as another arrow may follow")
	}
	r.tt.HoldModifiers(0)
	if !r.shown() {
		t.Fatalf("the popup is not shown once the keys are up; selection %v", r.sel())
	}
	if ann := r.tt.Announcements(); !slices.Contains(ann, popupAnnouncement) {
		t.Errorf("announcements %q lack %q", ann, popupAnnouncement)
	}
}

func TestPopupWaitsForEveryKeyThatMovesTheSelection(t *testing.T) {
	t.Parallel()
	keys := map[string]ui.Key{
		"Left": ui.KeyLeft, "Up": ui.KeyUp, "Down": ui.KeyDown,
		"Home": ui.KeyHome, "End": ui.KeyEnd, "PageUp": ui.KeyPageUp, "PageDown": ui.KeyPageDown,
	}
	for name, key := range keys {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := newPopupRig(t, 6)
			r.cs.doc.SetSelection(40, 40)
			r.tt.Frame()
			r.tt.KeyPress(ui.Shift, key)
			// Shift is let go while the key is down, so that only the gate
			// keeps the popup away.
			r.tt.HoldModifiers(0)
			if r.sel()[0] == r.sel()[1] {
				t.Fatalf("the key selected nothing: %v", r.sel())
			}
			if r.shown() {
				t.Fatal("the popup shows while the key is down")
			}
			r.tt.KeyRelease(ui.Shift, key)
			if !r.shown() {
				t.Fatalf("the popup is not shown once the key is up; selection %v", r.sel())
			}
		})
	}
}

func TestPopupDoesNotWaitForAKeyReleaseThatNeverCame(t *testing.T) {
	t.Parallel()
	holdThenLose := []struct {
		name string
		lose func(r *popupRig)
	}{
		{"focus leaves and comes back", func(r *popupRig) {
			r.tt.SetFocused(false)
			r.tt.Frame()
			r.tt.SetFocused(true)
			r.tt.Frame()
		}},
		{"a click in the message", func(r *popupRig) { r.selectWord(32) }},
	}
	for _, tc := range holdThenLose {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := newPopupRig(t, 6)
			r.cs.doc.SetSelection(20, 20)
			r.tt.Frame()
			r.tt.HoldModifiers(ui.Shift)
			for range 6 {
				r.tt.KeyPress(ui.Shift, ui.KeyRight)
			}
			if r.shown() {
				t.Fatal("the popup shows while an arrow key is down")
			}
			r.tt.HoldModifiers(0)
			tc.lose(r)
			if r.cs.gate.keyBusy.Get() {
				t.Fatal("the gate still waits for a key that went up elsewhere")
			}
		})
	}
}

func TestPopupIsNotAnnouncedForAMouseSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.tt.UseScreenReader()
	r.selectWord(32)
	if ann := r.tt.Announcements(); slices.Contains(ann, popupAnnouncement) {
		t.Errorf("a mouse selection announced the popup: %q", ann)
	}
}

func TestPopupGoesAway(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, step := range []struct {
		name string
		do   func(r *popupRig)
	}{
		{"typing", func(r *popupRig) { r.tt.Type("x") }},
		{"click elsewhere", func(r *popupRig) { r.tt.ClickAt(r.at(300)) }},
		{"click inside the selection", func(r *popupRig) { r.tt.ClickAt(r.at(34)) }},
		{"Escape", func(r *popupRig) { r.tt.Key(0, ui.KeyEscape) }},
		{"arrow key", func(r *popupRig) { r.tt.Key(0, ui.KeyRight) }},
		{"selection scrolled out of view", func(r *popupRig) {
			box := r.editor()
			r.tt.Wheel(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}, 0, 4000, true, 0)
		}},
		{"window loses the focus", func(r *popupRig) { r.tt.SetFocused(false) }},
		{"focus goes to another control", func(r *popupRig) {
			if err := r.tt.Focus("Send"); err != nil {
				r.t.Fatal(err)
			}
		}},
		{"link field opens", func(r *popupRig) { r.h.view.commit(r.cs.openLink) }},
		{"message is sending", func(r *popupRig) { r.h.view.commit(func() { r.cs.inFlight = true }) }},
	} {
		t.Run(step.name, func(t *testing.T) {
			r := newPopupRig(t, 14)
			r.selectWord(32)
			step.do(r)
			if r.shown() {
				t.Errorf("the popup is still shown after %s", step.name)
			}
		})
	}
}

func TestPopupReturnsWhenTheSelectionScrollsBackAndTheWindowRegainsFocus(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 14)
	r.selectWord(32)
	box := r.editor()
	over := ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}
	r.tt.Wheel(over, 0, 4000, true, 0)
	if r.shown() {
		t.Fatal("the popup stayed while its selection was scrolled out of view")
	}
	r.tt.Wheel(over, 0, -8000, true, 0)
	if !r.shown() {
		t.Error("the popup did not return when the selection scrolled back")
	}
	r.tt.SetFocused(false)
	r.tt.SetFocused(true)
	if !r.shown() {
		t.Error("the popup did not return with the window")
	}
}

// A key whose release goes elsewhere must not shut the gate for good.
func TestTabAndEscapeDoNotStickTheGate(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	r.tt.Key(0, ui.KeyTab)
	r.tt.Key(0, ui.KeyEscape)
	r.tt.ClickAt(r.at(98))
	r.selectWord(98)
}

func TestPopupButtonsKeepTheFocusAndTheSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	before := r.sel()
	for _, name := range []string{"Bold", "Italic", "Bold"} {
		if err := r.tt.Click(name); err != nil {
			t.Fatal(err)
		}
		if !r.tt.Focused(plainBodyLabelOf(composerNewMessage)) {
			t.Fatalf("%s took the focus from the editor", name)
		}
		if r.sel() != before {
			t.Fatalf("%s changed the selection %v to %v", name, before, r.sel())
		}
		if !r.shown() {
			t.Fatalf("the popup went away after %s", name)
		}
	}
	f := r.cs.doc.Formatting()
	if f.Bold == richtext.FormatOn || f.Italic != richtext.FormatOn {
		t.Errorf("formatting = %+v, want italic only", f)
	}
}

func TestPopupIsReachedByKeyboardAndLeftWithEscape(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	before := r.sel()
	r.tt.Key(0, ui.KeyTab)
	if !r.tt.Focused("Bold") {
		t.Fatal("Tab did not reach the first button")
	}
	if !r.shown() {
		t.Fatal("the popup went away as it took the focus")
	}
	r.tt.Key(0, ui.KeyRight)
	r.tt.Key(0, ui.KeyEnter)
	if r.cs.doc.Formatting().Italic != richtext.FormatOn {
		t.Error("Enter on Italic did not apply it")
	}
	r.tt.Key(ui.Shift, ui.KeyTab)
	if !r.tt.Focused(plainBodyLabelOf(composerNewMessage)) {
		t.Fatal("Shift+Tab did not return to the text")
	}
	r.selectWord(32)
	r.tt.Key(0, ui.KeyTab)
	r.tt.Key(0, ui.KeyEscape)
	if !r.tt.Focused(plainBodyLabelOf(composerNewMessage)) || r.shown() || r.sel() != before {
		t.Error("Escape did not return to the text with the selection kept")
	}
}

// Tab goes on to the footer past the popup, so the popup adds one stop.
func TestPopupAddsOneTabStop(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	stops := func() int {
		n := 0
		for range 40 {
			r.tt.Key(0, ui.KeyTab)
			n++
			if r.tt.Focused("Send") {
				return n
			}
		}
		t.Fatal("Tab never reached Send")
		return 0
	}
	without := stops()
	if err := r.tt.Focus(plainBodyLabelOf(composerNewMessage)); err != nil {
		t.Fatal(err)
	}
	r.selectWord(32)
	if with := stops(); with != without+1 {
		t.Errorf("Tab stops to Send = %d with the popup, %d without, want one more", with, without)
	}
}

// The popup sits on the outside of the selection and covers neither the caret
// line nor the selected text, whatever the window.
func TestPopupSitsOutsideTheSelection(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name           string
		from, to       func(n int) int
		wantAboveCaret bool
	}{
		{"forward", func(n int) int { return n / 2 }, func(n int) int { return n/2 + 40 }, false},
		{"backward", func(n int) int { return n/2 + 40 }, func(n int) int { return n / 2 }, true},
		{"forward across lines", func(n int) int { return n/2 - 20 }, func(n int) int { return n/2 + 150 }, false},
		{"backward across lines", func(n int) int { return n/2 + 150 }, func(n int) int { return n/2 - 20 }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPopupRig(t, 8)
			n := r.cs.doc.Text().Len()
			r.dragSel(tc.from(n), tc.to(n))
			if !r.shown() {
				t.Fatal("the popup is not shown")
			}
			pop, box := r.popup(), r.editor()
			caret, _ := r.cs.doc.CaretRect()
			line := ui.Rect{X: box.X, Y: box.Y + caret.Y, W: box.W, H: caret.H}
			if overlaps(pop, line) {
				t.Errorf("the popup %v covers the caret line %v", pop, line)
			}
			if pop.X < box.X || pop.X+pop.W > box.X+box.W || pop.Y < box.Y || pop.Y+pop.H > box.Y+box.H {
				t.Errorf("the popup %v leaves the editor %v", pop, box)
			}
			if above := pop.Y < line.Y; above != tc.wantAboveCaret {
				t.Errorf("popup above the caret line = %v, want %v", above, tc.wantAboveCaret)
			}
		})
	}
}

func TestPopupStaysInsideSmallWindowsAndLargeText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name  string
		w, h  float32
		scale float32
	}{{"small window", 700, 480, 1}, {"1.5x text", 1100, 800, 1.5}, {"small window and 1.5x text", 760, 620, 1.5}} {
		t.Run(tc.name, func(t *testing.T) {
			r := newPopupRig(t, 6)
			r.tt.SetScale(tc.scale)
			r.tt.Resize(tc.w, tc.h)
			r.tt.Frame()
			r.tt.Frame()
			n := r.cs.doc.Text().Len()
			r.dragSel(n/4, n/4+30)
			if !r.shown() {
				t.Fatal("the popup is not shown")
			}
			pop, box := r.popup(), r.editor()
			if pop.X < box.X-0.5 || pop.X+pop.W > box.X+box.W+0.5 || pop.Y < box.Y-0.5 || pop.Y+pop.H > box.Y+box.H+0.5 {
				t.Errorf("the popup %v leaves the editor %v", pop, box)
			}
		})
	}
}

func TestPopupStaysPlacedAfterAResize(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	n := r.cs.doc.Text().Len()
	r.dragSel(n/4, n/4+30)
	for _, w := range []float32{760, 1280, 900} {
		r.tt.Resize(w, 900)
		r.tt.Frame()
		r.tt.Frame()
		if !r.shown() {
			continue
		}
		pop, box := r.popup(), r.editor()
		caret, _ := r.cs.doc.CaretRect()
		line := ui.Rect{X: box.X, Y: box.Y + caret.Y, W: box.W, H: caret.H}
		if overlaps(pop, line) || pop.X+pop.W > box.X+box.W+0.5 {
			t.Errorf("at width %v the popup %v is misplaced against the line %v in %v", w, pop, line, box)
		}
	}
}

func TestPopupNeedsAnAccountThatCanSendHTML(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6, domainaccount.MailActionSendHTML)
	p := r.at(34)
	r.tt.PressButton(p, 0, 1)
	r.tt.ReleaseButton(p, 0)
	r.tt.PressButton(p, 0, 2)
	r.tt.ReleaseButton(p, 0)
	if a, z := r.sel()[0], r.sel()[1]; a == z {
		t.Fatal("the double click selected nothing")
	}
	if r.shown() {
		t.Fatal("an account that cannot send HTML got the formatting popup")
	}
	if strings.Contains(strings.Join(r.tt.Texts(), "|"), popupName) {
		t.Error("the formatting name is on the page")
	}
}
