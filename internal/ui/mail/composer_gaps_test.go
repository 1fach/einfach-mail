package mail

import (
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainaccount "einfach-mail/internal/domain/account"
	"einfach-mail/internal/ui/theme"
)

// Backspace takes a conversion back only where the conversion left the caret.
func TestBackspaceAwayFromAConvertedMarkDeletesNormally(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, cs := formattingComposer(t)
	typeLines(tt, "abc\n- ")
	if got := cs.doc.Text().ParagraphStyleAt(paragraphStart(cs, 1)).List; got != richtext.Bullets {
		t.Fatal("the mark did not convert")
	}
	cs.doc.SetSelection(3, 3)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	if got := cs.bodyText(); got != "ab\n" {
		t.Fatalf("text = %q, want the letter before the caret deleted", got)
	}
	if got := cs.doc.Text().ParagraphStyleAt(paragraphStart(cs, 1)).List; got != richtext.Bullets {
		t.Error("the conversion was taken back")
	}
}

// A drop is not taken on either kind of account: the editor has no code for
// it, and the composer adds none, so nothing formatted can get in that way.
func TestDropIsRefusedOnEveryAccount(t *testing.T) {
	t.Parallel()
	for name, excluded := range map[string][]domainaccount.MailAction{
		"account that sends HTML":       nil,
		"account that cannot send HTML": {domainaccount.MailActionSendHTML},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := newPopupRig(t, 3, excluded...)
			before := r.cs.doc.Text()
			for _, data := range []transfer.Data{htmlClipboard(clipList, "Bold one\nlink"), transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("dropped"))))} {
				if op := r.tt.DropData(r.at(10), data, transfer.Copy|transfer.Move); op != transfer.None {
					t.Errorf("a drop was taken with %v", op)
				}
			}
			r.tt.Frame()
			if !r.cs.doc.Text().Equal(before) {
				t.Error("a drop changed the message")
			}
		})
	}
}

// The markers of a list and the bar of a quote are drawn in the colors of the
// design, and not in the editor's own.
func TestListMarkersAndQuoteBarAreDrawnInTheColorsOfTheDesign(t *testing.T) {
	t.Parallel()
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := newPopupRig(t, 3)
			r.tt.SetDark(dark)
			r.cs.doc.SetText(richtext.TextOf(
				para(richtext.ParagraphStyle{List: richtext.Numbers}, words("one")),
				para(richtext.ParagraphStyle{List: richtext.Numbers}, words("two")),
				para(richtext.ParagraphStyle{Quote: true, QuoteDepth: 1}, words("said")),
			))
			r.tt.Frame()
			p := theme.For(dark)
			text := r.cs.doc.Text()
			beside := func(i int) ui.Rect {
				at := r.at(paragraphStart(r.cs, i))
				return ui.Rect{X: at.X - 30, Y: at.Y - 9, W: 29, H: 18}
			}
			if !hasColorIn(r.tt, beside(0), p.TextSubtle, 4) {
				t.Error("the number of the first item is not in the subtle text color")
			}
			if hasColorIn(r.tt, beside(0), p.Text, 4) {
				t.Error("the number of the first item is in the text color")
			}
			if want := p.HairlineStrong.Over(p.Card); !hasColorIn(r.tt, beside(text.ParagraphCount()-1), want, 2) {
				t.Error("the bar of the quote is not the firm hairline")
			}
		})
	}
}
