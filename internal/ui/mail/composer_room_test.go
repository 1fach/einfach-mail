package mail

import (
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// emptyRig is an open message with no text, its field focused.
func emptyRig(t *testing.T) *popupRig {
	t.Helper()
	r := newPopupRig(t, 1)
	r.cs.doc.SetText(richtext.NewText(""))
	r.cs.doc.SetSelection(0, 0)
	r.tt.Frame()
	return r
}

// roomOf is the room the design asks between the paragraphs of text: 4 between
// two items of a list or two lines of a quote, 12 anywhere else.
func roomOf(text richtext.Text) []float32 {
	var styles []richtext.ParagraphStyle
	for _, p := range text.Paragraphs() {
		styles = append(styles, p.Style)
	}
	kind := func(s richtext.ParagraphStyle) string {
		switch {
		case s.List != richtext.NoList:
			return "list"
		case s.Quote:
			return "quote"
		}
		return "body"
	}
	var room []float32
	for i := 1; i < len(styles); i++ {
		a, b := kind(styles[i-1]), kind(styles[i])
		if a == b && a != "body" {
			room = append(room, 4)
		} else {
			room = append(room, 12)
		}
	}
	return room
}

// freshGaps is the room between the paragraphs of text laid out in a message
// opened with it.
func freshGaps(t *testing.T, text richtext.Text) []float32 {
	t.Helper()
	r := newPopupRig(t, 1)
	r.cs.doc.SetText(text)
	r.cs.doc.SetSelection(0, 0)
	return drawnGaps(t, r)
}

// drawnGaps is gapsOf, but for a text of one paragraph, which has no gaps and
// may have no box in view.
func drawnGaps(t *testing.T, r *popupRig) []float32 {
	t.Helper()
	if r.cs.doc.Text().ParagraphCount() < 2 {
		return nil
	}
	return gapsOf(t, r)
}

// view is the gaps between the paragraphs in view, from the one at first.
type view struct {
	first int
	gaps  []float32
}

// gapsInView is the room drawn between the paragraphs in view, for a text
// longer than the field is high.
func gapsInView(t *testing.T, r *popupRig) view {
	t.Helper()
	r.tt.Frame()
	boxes := r.cs.doc.VisibleParagraphs()
	if len(boxes) < 2 {
		return view{}
	}
	v := view{first: boxes[0].Index}
	for i := 1; i < len(boxes); i++ {
		v.gaps = append(v.gaps, boxes[i].Top-(boxes[i-1].Top+boxes[i-1].Height))
	}
	return v
}

// gapsAreInRoom is true when the gaps in view are those of want, the room
// between all the paragraphs.
func gapsAreInRoom(v view, want []float32) bool {
	if v.first+len(v.gaps) > len(want) {
		return false
	}
	return sameGaps(v.gaps, want[v.first:v.first+len(v.gaps)])
}

func sameGaps(got, want []float32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if math.Abs(float64(got[i]-want[i])) > 0.6 {
			return false
		}
	}
	return true
}

// roomIsRight fails when the room drawn between the paragraphs is not what
// the design asks.
func roomIsRight(t *testing.T, r *popupRig, when string) {
	t.Helper()
	got, want := drawnGaps(t, r), roomOf(r.cs.doc.Text())
	if !sameGaps(got, want) {
		t.Errorf("%s: gaps %.1f, want %.1f", when, got, want)
	}
}

// roomIsRightAndAsFresh also checks that a message opened with the same text
// has the same room.
func roomIsRightAndAsFresh(t *testing.T, r *popupRig, when string) {
	t.Helper()
	roomIsRight(t, r, when)
	if fresh, got := freshGaps(t, r.cs.doc.Text()), drawnGaps(t, r); !sameGaps(got, fresh) {
		t.Errorf("%s: gaps %.1f, but %.1f when the same text is opened", when, got, fresh)
	}
}

func TestRoomIsRightAtOnceAfterEachKeyThatLeavesABlock(t *testing.T) {
	t.Parallel()
	for _, typed := range []string{"- a\n\nb", "1. a\n\nb", "x\n- a\n\nb", "> a\n\nb", "- a\n- b\n\nc", "1. a\n2. b\n\nc\n\nd"} {
		t.Run(typed, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := emptyRig(t)
			for _, ch := range typed {
				if ch == '\n' {
					r.tt.Key(0, ui.KeyEnter)
				} else {
					r.tt.Type(string(ch))
				}
				roomIsRightAndAsFresh(t, r, "after "+string(ch))
			}
			r.tt.Type("more")
			roomIsRightAndAsFresh(t, r, "after more letters")
		})
	}
}

// The room never outlives a change of any paragraph's style, whatever the edit
// is that makes it.
func TestRoomFollowsEveryChangeOfStyle(t *testing.T) {
	t.Parallel()
	steps := []struct {
		name  string
		typed string
		run   func(t *testing.T, r *popupRig)
	}{
		{"undo and redo of a typed mark and of a break", "- a\n\nb", func(t *testing.T, r *popupRig) {
			for range 6 {
				r.cs.doc.Undo()
				roomIsRightAndAsFresh(t, r, "undo")
			}
			for range 6 {
				r.cs.doc.Redo()
				roomIsRightAndAsFresh(t, r, "redo")
			}
		}},
		{"undo and redo from the keys", "x\n- a\n- b", func(t *testing.T, r *popupRig) {
			r.tt.Key(ui.Cmd, ui.KeyZ)
			roomIsRightAndAsFresh(t, r, "undo")
			r.tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
			roomIsRightAndAsFresh(t, r, "redo")
		}},
		{"Backspace at the start of an item", "x\n- a\n- b\nc", func(t *testing.T, r *popupRig) {
			at := paragraphStart(r.cs, 2)
			r.cs.doc.SetSelection(at, at)
			r.tt.Key(0, ui.KeyBackspace)
			roomIsRightAndAsFresh(t, r, "first Backspace")
			r.tt.Key(0, ui.KeyBackspace)
			roomIsRightAndAsFresh(t, r, "second Backspace")
		}},
		{"Tab and Shift+Tab in an item", "x\n- a\n- b\nc", func(t *testing.T, r *popupRig) {
			at := paragraphStart(r.cs, 2)
			r.cs.doc.SetSelection(at, at)
			r.tt.Key(0, ui.KeyTab)
			roomIsRightAndAsFresh(t, r, "Tab")
			r.tt.Key(ui.Shift, ui.KeyTab)
			roomIsRightAndAsFresh(t, r, "Shift+Tab")
			r.tt.Key(ui.Shift, ui.KeyTab)
			roomIsRightAndAsFresh(t, r, "Shift+Tab out of the list")
		}},
		{"the toolbar's lists and quote", "a\nb\nc", func(t *testing.T, r *popupRig) {
			r.cs.doc.SetSelection(paragraphStart(r.cs, 1), paragraphStart(r.cs, 1))
			r.cs.doc.ToggleList(richtext.Bullets)
			roomIsRightAndAsFresh(t, r, "bullets")
			r.cs.doc.ToggleList(richtext.Numbers)
			roomIsRightAndAsFresh(t, r, "numbers")
			r.cs.doc.ToggleQuote()
			roomIsRightAndAsFresh(t, r, "quote")
			r.cs.doc.ToggleQuote()
			r.cs.doc.ToggleList(richtext.Numbers)
			roomIsRightAndAsFresh(t, r, "off again")
			r.cs.doc.SetSelection(0, r.cs.doc.Text().Len())
			r.cs.doc.ToggleList(richtext.Bullets)
			roomIsRightAndAsFresh(t, r, "all bullets")
		}},
		{"a typed mark", "a\nb", func(t *testing.T, r *popupRig) {
			for _, mark := range []string{"- ", "1. ", "> "} {
				typeLines(r.tt, "\n"+mark+"item")
				roomIsRightAndAsFresh(t, r, "after "+mark)
			}
		}},
		{"a letter less and a style change under the caret", "a\nb\nc", func(t *testing.T, r *popupRig) {
			at := paragraphStart(r.cs, 2)
			r.cs.doc.Edit(func(e *richtext.Edit) {
				e.ReplaceString(at, at+1, "", richtext.Attributes{})
				e.FormatParagraphs(at, at, func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets })
				e.Select(at, at)
			})
			roomIsRightAndAsFresh(t, r, "letter less")
			r.cs.doc.Edit(func(e *richtext.Edit) {
				e.ReplaceString(at, at, "z", richtext.Attributes{})
				e.FormatParagraphs(at, at, func(s *richtext.ParagraphStyle) { s.List = richtext.NoList })
				e.Select(at+1, at+1)
			})
			roomIsRightAndAsFresh(t, r, "letter more")
		}},
		{"a letter typed with a style change in another paragraph", "a\n- b\n- c", func(t *testing.T, r *popupRig) {
			end := r.cs.doc.Text().Len()
			r.cs.doc.Edit(func(e *richtext.Edit) {
				e.ReplaceString(end, end, "z", richtext.Attributes{})
				e.FormatParagraphs(0, 0, func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets })
				e.Select(end+1, end+1)
			})
			roomIsRightAndAsFresh(t, r, "letter more")
			r.cs.doc.Edit(func(e *richtext.Edit) {
				e.ReplaceString(end, end+1, "", richtext.Attributes{})
				e.FormatParagraphs(0, 0, func(s *richtext.ParagraphStyle) { s.List = richtext.NoList })
				e.Select(end, end)
			})
			roomIsRightAndAsFresh(t, r, "letter less")
		}},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := emptyRig(t)
			typeLines(r.tt, step.typed)
			roomIsRightAndAsFresh(t, r, "typed")
			step.run(t, r)
		})
	}
}

// A seeded run of edits of every kind keeps the room as the design asks.
func TestRoomStaysRightThroughRandomEdits(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= 3; seed++ {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := emptyRig(t)
			rng := rand.New(rand.NewPCG(seed, seed*7919))
			doc := r.cs.doc
			edits := []struct {
				name string
				do   func()
			}{
				{"letter", func() { r.tt.Type("x") }},
				{"letter", func() { r.tt.Type("y") }},
				{"Enter", func() { r.tt.Key(0, ui.KeyEnter) }},
				{"Enter", func() { r.tt.Key(0, ui.KeyEnter) }},
				{"Backspace", func() { r.tt.Key(0, ui.KeyBackspace) }},
				{"Backspace", func() { r.tt.Key(0, ui.KeyBackspace) }},
				{"Delete", func() { r.tt.Key(0, ui.KeyDelete) }},
				{"Tab", func() { r.tt.Key(0, ui.KeyTab) }},
				{"Shift+Tab", func() { r.tt.Key(ui.Shift, ui.KeyTab) }},
				{"bullets", func() { doc.ToggleList(richtext.Bullets) }},
				{"numbers", func() { doc.ToggleList(richtext.Numbers) }},
				{"quote", doc.ToggleQuote},
				{"undo", doc.Undo},
				{"redo", doc.Redo},
				{"bullet mark", func() { r.tt.Key(0, ui.KeyEnter); r.tt.Type("- ") }},
				{"number mark", func() { r.tt.Key(0, ui.KeyEnter); r.tt.Type("1. ") }},
				{"quote mark", func() { r.tt.Key(0, ui.KeyEnter); r.tt.Type("> ") }},
				{"up", func() { r.tt.Key(0, ui.KeyUp) }},
				{"down", func() { r.tt.Key(0, ui.KeyDown) }},
				{"home", func() { r.tt.Key(0, ui.KeyHome) }},
				{"end", func() { r.tt.Key(0, ui.KeyEnd) }},
				{"all", func() { doc.SetSelection(0, doc.Text().Len()) }},
				{"a letter less and a style change", func() {
					at, _ := doc.Selection()
					if at == 0 {
						return
					}
					doc.Edit(func(e *richtext.Edit) {
						e.ReplaceString(at-1, at, "", richtext.Attributes{})
						e.FormatParagraphs(at-1, at-1, func(s *richtext.ParagraphStyle) { s.List = richtext.Bullets })
						e.Select(at-1, at-1)
					})
				}},
			}
			deadline := time.Now().Add(3 * time.Second)
			var done []string
			for step := 0; step < 1500 && time.Now().Before(deadline); step++ {
				edit := edits[rng.IntN(len(edits))]
				edit.do()
				done = append(done, edit.name)
				// Tab out of the text moves the focus on, and the keys that
				// follow are for the field again.
				if err := r.tt.Focus(plainBodyLabelOf(composerNewMessage)); err != nil {
					t.Fatal(err)
				}
				if got, want := gapsInView(t, r), roomOf(doc.Text()); !gapsAreInRoom(got, want) {
					t.Fatalf("after %v: gaps %.1f from paragraph %d, want %.1f", done, got.gaps, got.first, want)
				}
			}
		})
	}
}
