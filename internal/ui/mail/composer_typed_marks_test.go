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

// The marks are not taken in a quote, a heading or code, and a list takes only
// the mark of its own kind (see TestListItemTakesTheMarkOfItsOwnKind).
func TestTypedMarkIsNotTakenInsideABlock(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name, typed string
		make        func(cs *composerState, tt *ui.Tester)
	}{
		{"quote", "- x", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleQuote() }},
		{"heading", "- x", func(cs *composerState, _ *ui.Tester) { cs.doc.SetHeading(composerHeadingLevel) }},
		{"code", "- x", func(cs *composerState, tt *ui.Tester) { tt.Command("codeBlock") }},
		{"bulleted item, mark of the other kind", "1. x", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleList(richtext.Bullets) }},
		{"numbered item, mark of the other kind", "- x", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleList(richtext.Numbers) }},
		{"bulleted item, quote mark", "> x", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleList(richtext.Bullets) }},
		{"bulleted item, heading mark", "# x", func(cs *composerState, _ *ui.Tester) { cs.doc.ToggleList(richtext.Bullets) }},
		{"bulleted item in a quote", "- x", func(cs *composerState, _ *ui.Tester) {
			cs.doc.ToggleList(richtext.Bullets)
			cs.doc.ToggleQuote()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tt, cs := formattingComposer(t)
			tc.make(cs, tt)
			before := cs.doc.Text().ParagraphStyleAt(0)
			typeLines(tt, tc.typed)
			if got := cs.bodyText(); got != tc.typed {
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

// bodyHTML is the HTML of the message as it would go out.
func bodyHTML(t *testing.T, h *mailTestHarness, cs *composerState) (html, plain string) {
	t.Helper()
	body, msg := cs.outgoingBody(h.view.richTextAvailable())
	if msg != "" || !body.IsHTML() {
		t.Fatalf("sent html=%v (%s)", body.IsHTML(), msg)
	}
	return body.HTML(), body.PlainText()
}

// A list typed the Markdown way: in an empty item, the mark of the item's own
// kind is the item's marker. The item stays and the typed mark goes.
func TestListItemTakesTheMarkOfItsOwnKind(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name, typed, text, plain string
		list                     richtext.ListKind
		html                     []string
	}{
		{"bullets", "- one\n- two\n- three", "one\ntwo\nthree", "- one\n- two\n- three", richtext.Bullets,
			[]string{"<li>one</li>", "<li>two</li>", "<li>three</li>"}},
		{"numbers", "1. a\n2. b\n3. c", "a\nb\nc", "1. a\n2. b\n3. c", richtext.Numbers,
			[]string{"<li>a</li>", "<li>b</li>", "<li>c</li>"}},
		{"any number", "1. a\n7. b\n42. c", "a\nb\nc", "1. a\n2. b\n3. c", richtext.Numbers,
			[]string{"<li>a</li>", "<li>b</li>", "<li>c</li>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, tt, cs := formattingComposer(t)
			typeLines(tt, tc.typed)
			if got := cs.bodyText(); got != tc.text {
				t.Fatalf("text = %q, want %q", got, tc.text)
			}
			for i := range strings.Count(tc.text, "\n") + 1 {
				if got := cs.doc.Text().ParagraphStyleAt(paragraphStart(cs, i)).List; got != tc.list {
					t.Errorf("item %d is %v, want %v", i, got, tc.list)
				}
			}
			html, plain := bodyHTML(t, h, cs)
			if plain != tc.plain {
				t.Errorf("plain part = %q, want %q", plain, tc.plain)
			}
			for _, want := range tc.html {
				if !strings.Contains(html, want) {
					t.Errorf("html %q lacks %q", html, want)
				}
			}
			if strings.Contains(html, "- ") || strings.Contains(html, ". ") {
				t.Errorf("html %q keeps a typed mark", html)
			}
		})
	}
}

// paragraphStart is the rune paragraph i of the message starts at.
func paragraphStart(cs *composerState, i int) int {
	at := 0
	text := cs.doc.Text()
	for range i {
		_, end := text.ParagraphRange(at)
		at = end + 1
	}
	return at
}

func TestNestedListItemTakesTheMarkOfItsOwnKind(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, cs := formattingComposer(t)
	typeLines(tt, "- one\n")
	tt.Key(0, ui.KeyTab)
	typeLines(tt, "- sub")
	if got := cs.bodyText(); got != "one\nsub" {
		t.Fatalf("text = %q", got)
	}
	style := cs.doc.Text().ParagraphStyleAt(paragraphStart(cs, 1))
	if style.List != richtext.Bullets || style.Indent != 1 {
		t.Errorf("the second item is %+v, want a bullet at level 1", style)
	}
	if _, plain := bodyHTML(t, h, cs); plain != "- one\n  - sub" {
		t.Errorf("plain part = %q", plain)
	}
}

// The conversion is a step of its own, as for the four marks.
func TestListMarkTakenAsMarkerUndoesToTheTypedText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, undo := range []struct {
		name string
		do   func(tt *ui.Tester)
	}{
		{"Ctrl+Z", func(tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyZ) }},
		{"Backspace", func(tt *ui.Tester) { tt.Key(0, ui.KeyBackspace) }},
	} {
		for _, tc := range []struct{ name, typed, taken, mark string }{
			{"bullet", "- one\n- ", "one\n", "- "}, {"number", "1. a\n5. ", "a\n", "5. "},
		} {
			t.Run(undo.name+" "+tc.name, func(t *testing.T) {
				h, tt, cs := formattingComposer(t)
				typeLines(tt, tc.typed)
				second := paragraphStart(cs, 1)
				if got := cs.bodyText(); got != tc.taken {
					t.Fatalf("text = %q, want the mark taken: %q", got, tc.taken)
				}
				undo.do(tt)
				if got := cs.bodyText(); !strings.HasSuffix(got, "\n"+tc.mark) {
					t.Fatalf("after %s: %q, want the typed mark back", undo.name, got)
				}
				if a, z := cs.doc.Selection(); a != second+len(tc.mark) || z != a {
					t.Errorf("caret at %d..%d, want after the mark", a, z)
				}
				if got := cs.doc.Text().ParagraphStyleAt(second).List; got == richtext.NoList {
					t.Error("undo took the item out of its list")
				}
				typeLines(tt, "x")
				if got := cs.bodyText(); !strings.HasSuffix(got, "\n"+tc.mark+"x") {
					t.Fatalf("typing on gave %q, want it not converted again", got)
				}
				if _, plain := bodyHTML(t, h, cs); !strings.Contains(plain, tc.mark+"x") {
					t.Errorf("plain part %q lacks the typed text", plain)
				}
			})
		}
	}
}

// Nothing else converts in a list.
func TestListItemTakesNoMarkButItsOwnInAnEmptyItem(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	t.Run("item with text", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "- one\nx")
		cs.doc.SetSelection(paragraphStart(cs, 1), paragraphStart(cs, 1))
		tt.Frame()
		typeLines(tt, "- ")
		if got := cs.bodyText(); got != "one\n- x" {
			t.Fatalf("text = %q, want the mark kept in an item with text", got)
		}
	})
	t.Run("a space after text that starts like the mark", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "- one\n")
		cs.doc.InsertText("- abc")
		typeLines(tt, " ")
		if got := cs.bodyText(); got != "one\n- abc " {
			t.Fatalf("text = %q, want the text kept", got)
		}
	})
	t.Run("a dot and a space in a numbered item", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "1. a\n. ")
		if got := cs.bodyText(); got != "a\n. " {
			t.Fatalf("text = %q, want the dot kept", got)
		}
	})
	t.Run("a number with letters in a numbered item", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "1. a\n1a. ")
		if got := cs.bodyText(); got != "a\n1a. " {
			t.Fatalf("text = %q, want the mark kept", got)
		}
	})
	t.Run("pasted text", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		typeLines(tt, "- one\n")
		tt.SetClipboard("- ")
		tt.Key(ui.Cmd, ui.KeyV)
		if got := cs.bodyText(); got != "one\n- " {
			t.Fatalf("text = %q, want the pasted mark kept", got)
		}
	})
	t.Run("a task item", func(t *testing.T) {
		_, tt, cs := formattingComposer(t)
		cs.doc.ToggleList(richtext.Tasks)
		typeLines(tt, "- ")
		if got := cs.bodyText(); got != "- " {
			t.Fatalf("text = %q", got)
		}
	})
}
