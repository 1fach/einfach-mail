package mail

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/ui/theme"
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

func TestRoomAroundListsIsNotSent(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	text := richtext.TextOf(
		para(richtext.ParagraphStyle{}, words("body")),
		para(richtext.ParagraphStyle{List: richtext.Bullets}, words("one")),
	)
	r.cs.doc.SetText(text)
	r.tt.Frame()
	if !r.cs.doc.Text().Equal(text) {
		t.Fatal("the room changed the text")
	}
	body, msg := r.cs.outgoingBody(true)
	if msg != "" || body.HTML() == "" || !body.IsHTML() {
		t.Fatalf("sent html=%v (%s)", body.IsHTML(), msg)
	}
}

func TestListMarkersAndQuoteBarTakeTheColorsOfTheDesign(t *testing.T) {
	t.Parallel()
	got, want := composerEditorTheme(), theme.Of()
	if got.Marker != want.TextSubtle {
		t.Error("the markers of lists are not the subtle text color")
	}
	if got.QuoteBar != want.HairlineStrong {
		t.Error("the bar along a quote is not the firm hairline")
	}
}
