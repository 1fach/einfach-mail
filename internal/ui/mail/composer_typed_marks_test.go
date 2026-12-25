package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// formattingComposer is an open new message of an account that sends HTML, the
// message field focused.
func formattingComposer(t *testing.T) (*mailTestHarness, *ui.Tester, *composerState) {
	t.Helper()
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	if err := tt.Focus(plainBodyLabelOf(composerNewMessage)); err != nil {
		t.Fatal(err)
	}
	return h, tt, h.view.composer
}

// typeLines types as a keyboard does: one character at a time, Enter at each
// line break.
func typeLines(tt *ui.Tester, text string) {
	for _, r := range text {
		if r == '\n' {
			tt.Key(0, ui.KeyEnter)
			continue
		}
		tt.Type(string(r))
	}
}

func firstStyle(cs *composerState) richtext.ParagraphStyle {
	style := cs.doc.Text().ParagraphStyleAt(0)
	style.ID = ""
	return style
}

// The four marks of the design turn a body paragraph into its block when
// typed at its start and finished with a space, and nothing else is changed.
func TestTypedBlockMarkTurnsTheParagraphIntoItsBlock(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		typed string
		want  richtext.ParagraphStyle
	}{
		{"- item", richtext.ParagraphStyle{List: richtext.Bullets}},
		{"1. item", richtext.ParagraphStyle{List: richtext.Numbers}},
		{"> item", richtext.ParagraphStyle{Quote: true, QuoteDepth: 1}},
		{"# item", richtext.ParagraphStyle{Heading: composerHeadingLevel}},
	} {
		t.Run(tc.typed, func(t *testing.T) {
			_, tt, cs := formattingComposer(t)
			typeLines(tt, tc.typed)
			if got := cs.bodyText(); got != "item" {
				t.Fatalf("text = %q, want the mark gone and the word kept", got)
			}
			got := firstStyle(cs)
			if got.List != tc.want.List || got.Quote != tc.want.Quote || got.Heading != tc.want.Heading {
				t.Errorf("style = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Every other mark stays as typed: no character is lost, and nothing is
// formatted.
func TestTypedMarksThatAreNotTheFourStayExactlyAsTyped(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, typed := range []string{
		"2*3*4 = 24", "*word* and **bold** and `code` and _x_ and ~~s~~", "snake_case_name and _x_", "-- ", "-- \nAda",
		"* x", "+ x", "1) x", "2. x", "10. x", "## x", "#x", "-x", "[ ] x", "[x] x", "```", "```\ncode",
		"a - b", "word > other", "x# y", " - x",
	} {
		t.Run(typed, func(t *testing.T) {
			h, tt, cs := formattingComposer(t)
			typeLines(tt, typed)
			if got := cs.bodyText(); got != typed {
				t.Fatalf("text = %q, want %q", got, typed)
			}
			if hasRichFormatting(cs.doc.Text()) {
				t.Fatal("the text was formatted")
			}
			body, msg := cs.outgoingBody(h.view.richTextAvailable())
			if msg != "" || body.IsHTML() || body.PlainText() != typed {
				t.Fatalf("sent html=%v %q (%s)", body.IsHTML(), body.PlainText(), msg)
			}
		})
	}
}

// The conversion is a step of its own: Ctrl+Z brings the typed mark back as
// text, typing on does not convert it again, and Backspace does the same as
// Ctrl+Z.
func TestTypedMarkConversionUndoesToTheTypedMark(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, undo := range []struct {
		name string
		do   func(tt *ui.Tester)
	}{
		{"Ctrl+Z", func(tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyZ) }},
		{"Backspace", func(tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }},
	} {
		t.Run(undo.name, func(t *testing.T) {
			h, tt, cs := formattingComposer(t)
			typeLines(tt, "- ")
			if firstStyle(cs).List != richtext.Bullets {
				t.Fatal("the mark did not convert")
			}
			undo.do(tt)
			if got := cs.bodyText(); got != "- " || hasRichFormatting(cs.doc.Text()) {
				t.Fatalf("after %s: %q formatted=%v, want the typed mark as plain text", undo.name, got, hasRichFormatting(cs.doc.Text()))
			}
			if a, z := cs.doc.Selection(); a != 2 || z != 2 {
				t.Errorf("caret at %d..%d, want after the mark", a, z)
			}
			typeLines(tt, "item")
			if got := cs.bodyText(); got != "- item" || hasRichFormatting(cs.doc.Text()) {
				t.Fatalf("typing on gave %q formatted=%v, want it plain", got, hasRichFormatting(cs.doc.Text()))
			}
			body, msg := cs.outgoingBody(h.view.richTextAvailable())
			if msg != "" || body.IsHTML() || body.PlainText() != "- item" {
				t.Fatalf("sent html=%v %q (%s)", body.IsHTML(), body.PlainText(), msg)
			}
		})
	}
}

// A second undo takes the typed mark away too.
func TestTypedMarkTakesTwoUndosToEmptyTheParagraph(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, cs := formattingComposer(t)
	typeLines(tt, "> ")
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Key(ui.Cmd, ui.KeyZ)
	if got := cs.bodyText(); got != "" {
		t.Fatalf("text = %q after two undos", got)
	}
}

// A paragraph that exists already converts, and keeps its text.
func TestTypedMarkAtTheStartOfAnExistingParagraphKeepsItsText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, cs := formattingComposer(t)
	cs.doc.SetText(richtext.NewText("first\nsecond words"))
	cs.doc.SetSelection(6, 6)
	tt.Frame()
	typeLines(tt, "1. ")
	if got := cs.bodyText(); got != "first\nsecond words" {
		t.Fatalf("text = %q", got)
	}
	if style := cs.doc.Text().ParagraphStyleAt(6); style.List != richtext.Numbers {
		t.Errorf("the second paragraph is not a numbered list item: %+v", style)
	}
	if style := cs.doc.Text().ParagraphStyleAt(0); style.List != richtext.NoList {
		t.Errorf("the first paragraph changed: %+v", style)
	}
}

// The marks are not taken in a list, a quote, a heading or code.
func TestTypedMarkIsNotTakenInsideABlock(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name string
		make func(cs *composerState, tt *ui.Tester)
	}{
		{"list", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleList(richtext.Bullets) }},
		{"quote", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleQuote() }},
		{"heading", func(cs *composerState, _ *ui.Tester) { cs.doc.SetHeading(composerHeadingLevel) }},
		{"code", func(cs *composerState, tt *ui.Tester) { tt.Command("codeBlock") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tt, cs := formattingComposer(t)
			tc.make(cs, tt)
			before := cs.doc.Text().ParagraphStyleAt(0)
			typeLines(tt, "- x")
			if got := cs.bodyText(); got != "- x" {
				t.Fatalf("text = %q, want the mark kept", got)
			}
			if after := cs.doc.Text().ParagraphStyleAt(0); after != before {
				t.Errorf("the style changed from %+v to %+v", before, after)
			}
		})
	}
}

// Nothing is converted by a paste, with an input method composing, or once the
// message is set to plain text.
func TestTypedMarkIsNotTakenByPasteComposingOrPlainText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	t.Run("paste", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		tt.SetClipboard("- item")
		tt.Key(ui.Cmd, ui.KeyV)
		if got := cs.bodyText(); got != "- item" || hasRichFormatting(cs.doc.Text()) {
			t.Fatalf("text = %q formatted=%v", got, hasRichFormatting(cs.doc.Text()))
		}
	})
	t.Run("composing", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		tt.Type("-")
		tt.Compose("a", 1)
		tt.Key(0, ui.KeySpace)
		tt.Type("a")
		if hasRichFormatting(cs.doc.Text()) {
			t.Fatal("a composition formatted the paragraph")
		}
		tt.Compose("- ", 2)
		tt.Type("- ")
		if hasRichFormatting(cs.doc.Text()) {
			t.Fatalf("a committed composition formatted the paragraph: %q", cs.bodyText())
		}
	})
	t.Run("a mark typed over a selected letter", func(t *testing.T) {
		// The text is one rune longer and ends in the mark, but one edit made
		// it, and the person did not type the space of a mark.
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "x")
		cs.doc.SetSelection(0, 1)
		tt.Type("- ")
		if got := cs.bodyText(); got != "- " || hasRichFormatting(cs.doc.Text()) {
			t.Fatalf("text = %q formatted=%v", got, hasRichFormatting(cs.doc.Text()))
		}
	})
	t.Run("send as plain text", func(t *testing.T) {
		h, tt, cs := formattingComposer(t)
		h.view.commit(cs.togglePlainOnly)
		tt.Frame()
		typeLines(tt, "- item")
		if got := cs.bodyText(); got != "- item" || hasRichFormatting(cs.doc.Text()) {
			t.Fatalf("text = %q formatted=%v", got, hasRichFormatting(cs.doc.Text()))
		}
	})
}

// A typed mark in a reply goes where the person writes, above the signature.
func TestTypedMarkConvertsInAReplyAboveTheSignature(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "Ada")
	openComposer(t, h, tt, "Reply", composerReply)
	if err := tt.Focus(plainBodyLabelOf(composerReply)); err != nil {
		t.Fatal(err)
	}
	cs := h.view.composer
	cs.doc.SetSelection(0, 0)
	typeLines(tt, "- yes")
	if !strings.HasPrefix(cs.bodyText(), "yes") || cs.doc.Text().ParagraphStyleAt(0).List != richtext.Bullets {
		t.Fatalf("the reply did not convert: %q", cs.bodyText())
	}
	if !strings.Contains(cs.bodyText(), "-- \nAda") {
		t.Errorf("the signature changed: %q", cs.bodyText())
	}
}

// No typed text ever makes a checklist: after "- " it is a bullet whose text
// is "[ ] x".
func TestTypedCheckboxMarkIsTextInABullet(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, cs := formattingComposer(t)
	typeLines(tt, "- [ ] x")
	if got := cs.bodyText(); got != "[ ] x" || cs.doc.Text().ParagraphStyleAt(0).List != richtext.Bullets {
		t.Fatalf("text = %q style = %+v", got, cs.doc.Text().ParagraphStyleAt(0))
	}
}

// The editor has keys of formatting the message does not offer. They do
// nothing, and never reach another action of the app, as Ctrl+R does as Reply.
func TestKeysOfFormattingThatIsNotOfferedDoNothing(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, k := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"Ctrl+L", ui.Cmd, ui.KeyL}, {"Ctrl+R", ui.Cmd, ui.KeyR}, {"Ctrl+]", ui.Cmd, ui.KeyBracketRight},
		{"Ctrl+[", ui.Cmd, ui.KeyBracketLeft}, {"Ctrl+Shift+L", ui.Cmd | ui.Shift, ui.KeyL},
	} {
		t.Run(k.name, func(t *testing.T) {
			h, tt, cs := formattingComposer(t)
			typeLines(tt, "centered")
			before := h.view.composer
			tt.Key(k.mods, k.key)
			if hasRichFormatting(cs.doc.Text()) || cs.bodyText() != "centered" || h.view.composer != before {
				t.Fatalf("%s changed the message: %q formatted=%v", k.name, cs.bodyText(), hasRichFormatting(cs.doc.Text()))
			}
			body, msg := cs.outgoingBody(true)
			if msg != "" || body.IsHTML() {
				t.Fatalf("sent html=%v (%s)", body.IsHTML(), msg)
			}
		})
	}
	for _, name := range []string{"alignLeft", "alignCenter", "alignRight", "tasks", "indent", "outdent"} {
		t.Run("command "+name, func(t *testing.T) {
			_, tt, cs := formattingComposer(t)
			typeLines(tt, "centered")
			tt.Command(name)
			if hasRichFormatting(cs.doc.Text()) {
				t.Fatalf("%s formatted the message", name)
			}
		})
	}
}

// In a list the indentation keys nest an item, which the message does offer.
func TestIndentationStillNestsAListItem(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	_, tt, cs := formattingComposer(t)
	typeLines(tt, "- one\ntwo")
	tt.Key(ui.Cmd, ui.KeyBracketRight)
	if got := cs.doc.Text().ParagraphStyleAt(6).Indent; got != 1 {
		t.Fatalf("indent of the second item = %d, want 1", got)
	}
}
