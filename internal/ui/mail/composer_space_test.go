package mail

import (
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// gapsOf lays the message out and returns the room between each paragraph and
// the next, from the lines of both.
func gapsOf(t *testing.T, r *popupRig) []float32 {
	t.Helper()
	r.tt.Frame()
	boxes := r.cs.doc.VisibleParagraphs()
	if len(boxes) != r.cs.doc.Text().ParagraphCount() {
		t.Fatalf("%d paragraphs in view of %d", len(boxes), r.cs.doc.Text().ParagraphCount())
	}
	gaps := make([]float32, 0, len(boxes)-1)
	for i := 1; i < len(boxes); i++ {
		gaps = append(gaps, boxes[i].Top-(boxes[i-1].Top+boxes[i-1].Height))
	}
	return gaps
}

func TestListsAndQuotesHaveTheRoomOfTheDesign(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	bullet := richtext.ParagraphStyle{List: richtext.Bullets}
	quote := richtext.ParagraphStyle{Quote: true, QuoteDepth: 1}
	r.cs.doc.SetText(richtext.TextOf(
		para(richtext.ParagraphStyle{}, words("body")),
		para(bullet, words("one")),
		para(bullet, words("two")),
		para(richtext.ParagraphStyle{}, words("body")),
		para(quote, words("said")),
		para(quote, words("more")),
		para(richtext.ParagraphStyle{}, words("body")),
		para(richtext.ParagraphStyle{}, words("body")),
	))
	// Body to list, item to item, list to body, body to quote, quote line to
	// quote line, quote to body, body to body.
	want := []float32{12, 4, 12, 12, 4, 12, 12}
	got := gapsOf(t, r)
	for i := range want {
		if math.Abs(float64(got[i]-want[i])) > 0.6 {
			t.Errorf("gap %d = %.1f, want %.0f (all: %.1f)", i, got[i], want[i], got)
		}
	}
}

func TestClickBesideOrBelowTheTextPutsTheCaretInTheMessage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.tt.Resize(1400, 900)
	r.tt.Frame()
	r.tt.Frame()
	text := r.cs.doc.Text()
	_, end := text.ParagraphRange(0)
	n := text.Len()
	line := r.at(2)
	r.cs.doc.SetSelection(n, n)
	r.tt.Frame()
	// Beside the first line, far right of its text: the caret goes to that line.
	r.tt.ClickAt(ui.Point{X: 1380, Y: line.Y})
	r.tt.Frame()
	if a, z := r.sel()[0], r.sel()[1]; a != z || a > end {
		t.Errorf("a click beside the first line put the caret at %d..%d, want it in the first paragraph, up to %d", a, z, end)
	}
	r.cs.doc.SetSelection(0, 0)
	r.tt.Frame()
	// Below the text: the caret goes to its end.
	box := r.editor()
	r.tt.ClickAt(ui.Point{X: 1380, Y: box.Y + box.H - 10})
	r.tt.Frame()
	if a, z := r.sel()[0], r.sel()[1]; a != z || a != n {
		t.Errorf("a click below the text put the caret at %d..%d, want %d", a, z, n)
	}
}

func TestTextColumnStaysLeftAndNarrow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.tt.Resize(1400, 900)
	r.cs.doc.SetText(richtext.NewText(strings.Repeat("word ", 400)))
	r.cs.doc.SetSelection(0, 0)
	r.tt.Frame()
	r.tt.Frame()
	left, _ := r.cs.doc.CaretRect()
	r.cs.doc.SetSelection(1990, 1990)
	r.tt.Frame()
	for i := 5; i < 2000; i += 5 {
		r.cs.doc.SetSelection(i, i)
		r.tt.Frame()
		if c, ok := r.cs.doc.CaretRect(); ok && c.X+c.W > left.X+composerColumnWidth+1 {
			t.Fatalf("the text runs past the column of %v px: caret at %v from %v", composerColumnWidth, c.X, left.X)
		}
	}
}

// Typing a letter or deleting one changes no paragraph and no style, so the
// room is not worked out again. Anything that can change a style is.
func TestRoomIsWorkedOutAgainOnlyWhenParagraphsOrStylesMayHaveChanged(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.cs.doc.SetText(richtext.TextOf(
		para(richtext.ParagraphStyle{}, words("body")),
		para(richtext.ParagraphStyle{List: richtext.Bullets}, words("one")),
		para(richtext.ParagraphStyle{List: richtext.Bullets}, words("two")),
		para(richtext.ParagraphStyle{}, words("body")),
	))
	n := len([]rune("body\none\ntwo\nbody"))
	r.cs.doc.SetSelection(n, n)
	r.tt.Frame()
	base := r.cs.space.measures
	for range 5 {
		r.tt.Type("x")
	}
	r.tt.Key(0, ui.KeyBackspace)
	r.tt.Frame()
	if got := r.cs.space.measures; got != base {
		t.Errorf("the room was worked out %d times while typing, want none", got-base)
	}
	want := []float32{12, 4, 12}
	check := func(when string) {
		t.Helper()
		got := gapsOf(t, r)
		for i := range want {
			if math.Abs(float64(got[i]-want[i])) > 0.6 {
				t.Errorf("%s: gap %d = %.1f, want %.0f (all: %.1f)", when, i, got[i], want[i], got)
			}
		}
	}
	check("after typing")
	// Enter makes a paragraph, so the room is worked out again.
	r.tt.Key(0, ui.KeyEnter)
	r.tt.Frame()
	if r.cs.space.measures == base {
		t.Error("the room was not worked out again for a new paragraph")
	}
	r.tt.Key(0, ui.KeyBackspace)
	// A style change in another paragraph is seen, though the letters are the same.
	r.cs.doc.Edit(func(e *richtext.Edit) {
		e.FormatParagraphs(0, 0, func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets })
	})
	r.tt.Frame()
	want = []float32{4, 4, 12}
	check("after a style change in another paragraph")
	r.cs.doc.Edit(func(e *richtext.Edit) {
		e.FormatParagraphs(0, 0, func(s *richtext.ParagraphStyle) { s.List = richtext.NoList })
	})
	r.tt.Frame()
	want = []float32{12, 4, 12}
	// A letter less and a style change in the paragraph with the caret.
	last := paragraphStart(r.cs, 3)
	r.cs.doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(last, last+1, "", richtext.Attributes{})
		e.FormatParagraphs(last, last, func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets })
		e.Select(last, last)
	})
	r.tt.Frame()
	want = []float32{12, 4, 4}
	check("after a letter less and a style change under the caret")
	r.cs.doc.Edit(func(e *richtext.Edit) {
		e.FormatParagraphs(last, last, func(s *richtext.ParagraphStyle) { s.List = richtext.NoList })
	})
	r.tt.Frame()
	want = []float32{12, 4, 12}
	// A style change that keeps the length and the count is seen too.
	r.cs.doc.SetSelection(0, 0)
	r.cs.doc.ToggleList(richtext.Bullets)
	r.tt.Frame()
	want = []float32{4, 4, 12}
	check("after a style change")
}
