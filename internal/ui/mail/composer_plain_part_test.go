package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

func para(style richtext.ParagraphStyle, runs ...richtext.Run) richtext.Paragraph {
	return richtext.Paragraph{Style: style, Runs: runs}
}

func words(text string) richtext.Run { return richtext.Run{Text: text} }

func linked(text, url string) richtext.Run {
	return richtext.Run{Text: text, Attributes: richtext.Attributes{Link: url}}
}

func TestPlainPartCarriesTheStructureOfTheMessage(t *testing.T) {
	t.Parallel()
	bullet := func(indent int) richtext.ParagraphStyle {
		return richtext.ParagraphStyle{List: richtext.Bullets, Indent: indent}
	}
	number := func(indent int) richtext.ParagraphStyle {
		return richtext.ParagraphStyle{List: richtext.Numbers, Indent: indent}
	}
	quote := func(depth int) richtext.ParagraphStyle {
		return richtext.ParagraphStyle{Quote: true, QuoteDepth: depth}
	}
	bold := richtext.Run{Text: "bold", Attributes: richtext.Attributes{Weight: 700}}
	cases := []struct {
		name string
		text richtext.Text
		want string
	}{
		{"bullets", richtext.TextOf(para(bullet(0), words("one")), para(bullet(0), words("two"))), "- one\n- two"},
		{"numbers count from one", richtext.TextOf(para(number(0), words("a")), para(number(0), words("b")), para(number(0), words("c"))),
			"1. a\n2. b\n3. c"},
		{"a paragraph between lists restarts the count", richtext.TextOf(
			para(number(0), words("a")), para(number(0), words("b")), para(richtext.ParagraphStyle{}, words("gap")), para(number(0), words("c"))),
			"1. a\n2. b\ngap\n1. c"},
		{"nested items", richtext.TextOf(
			para(number(0), words("a")), para(bullet(1), words("x")), para(bullet(1), words("y")), para(number(0), words("b")), para(number(1), words("p")), para(number(1), words("q"))),
			"1. a\n  - x\n  - y\n2. b\n  1. p\n  2. q"},
		{"a bullet between numbers restarts them", richtext.TextOf(
			para(number(0), words("a")), para(bullet(0), words("x")), para(number(0), words("b"))),
			"1. a\n- x\n1. b"},
		{"quote levels", richtext.TextOf(para(quote(1), words("one")), para(quote(2), words("two")), para(quote(1), words("three"))),
			"> one\n> > two\n> three"},
		{"a soft break in a quote and an item", richtext.TextOf(
			para(quote(1), words("a\u2028b")), para(bullet(0), words("c\u2028d"))),
			"> a\n> b\n- c\n  d"},
		{"a heading is its text", richtext.TextOf(para(richtext.ParagraphStyle{Heading: 1}, words("Title")), para(richtext.ParagraphStyle{}, words("body"))),
			"Title\nbody"},
		{"a link whose address differs", richtext.TextOf(para(richtext.ParagraphStyle{}, words("see "), linked("the plan", "https://plan.example.test/a"), words(" now"))),
			"see the plan (https://plan.example.test/a) now"},
		{"a link whose text is its address", richtext.TextOf(para(richtext.ParagraphStyle{}, linked("https://plan.example.test/a", "https://plan.example.test/a"))),
			"https://plan.example.test/a"},
		{"a mail link whose text is the address", richtext.TextOf(para(richtext.ParagraphStyle{}, linked("bob@example.test", "mailto:bob@example.test"))),
			"bob@example.test"},
		{"a link in two runs is told once", richtext.TextOf(para(richtext.ParagraphStyle{}, linked("the ", "https://a.example.test/"), richtext.Run{
			Text: "plan", Attributes: richtext.Attributes{Link: "https://a.example.test/", Weight: 700}})),
			"the plan (https://a.example.test/)"},
		{"a link inside an item", richtext.TextOf(para(bullet(0), linked("docs", "https://d.example.test/"))),
			"- docs (https://d.example.test/)"},
		{"emphasis adds no marks", richtext.TextOf(para(richtext.ParagraphStyle{}, words("a "), bold, words(" b"))), "a bold b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := richPlainText(tc.text); got != tc.want {
				t.Errorf("plain part = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlainPartOfAMessageWithNoFormattingIsItsText(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "one", "- one\n1. two\n> three", "a\n\nb\n", "2*3*4\n-- \nsig"} {
		text := richtext.NewText(in)
		if got := plainPartOf(text); got != cleanRichPlainText(text) || got != in {
			t.Errorf("plain part of %q = %q", in, got)
		}
	}
}

func TestFormattedMessageGoesOutWithTheSamePlainPartThatSendAsPlainTextLeaves(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.cs.doc.SetText(richtext.TextOf(
		para(richtext.ParagraphStyle{List: richtext.Bullets}, words("one")),
		para(richtext.ParagraphStyle{List: richtext.Numbers}, words("two")),
		para(richtext.ParagraphStyle{Quote: true}, words("said "), linked("this", "https://q.example.test/")),
	))
	r.tt.Frame()
	want := "- one\n1. two\n> said this (https://q.example.test/)"
	body, msg := r.cs.outgoingBody(true)
	if msg != "" || !body.IsHTML() || body.PlainText() != want {
		t.Fatalf("sent html=%v %q (%s), want the plain part %q", body.IsHTML(), body.PlainText(), msg, want)
	}
	r.cs.setPlainOnly()
	r.tt.Frame()
	if got := r.cs.doc.Text().PlainText(); got != want {
		t.Errorf("Send as plain text left %q, want %q", got, want)
	}
	plain, msg := r.cs.outgoingBody(r.h.view.formattingOn())
	if msg != "" || plain.IsHTML() || plain.PlainText() != want {
		t.Errorf("then sent html=%v %q (%s)", plain.IsHTML(), plain.PlainText(), msg)
	}
}
