package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

// plainField is what a plain text field made of the same input: the field the
// composer had before it had formatting.
func plainField(t *testing.T, act func(tt *ui.Tester)) string {
	t.Helper()
	text := ui.NewSignal("")
	tt := newTester(t, func() {
		installTheme()
		ui.TextAreaBase(text).Key("field").Label("field")
	}, 800, 600)
	if err := tt.Focus("field"); err != nil {
		t.Fatal(err)
	}
	act(tt)
	return text.Peek()
}

type plainInput struct {
	name string
	act  func(tt *ui.Tester)
}

func paste(text string) func(tt *ui.Tester) {
	return func(tt *ui.Tester) {
		tt.SetClipboard(text)
		tt.Key(ui.Cmd, ui.KeyV)
	}
}

func plainInputs() []plainInput {
	return []plainInput{
		{"empty lines", func(tt *ui.Tester) {
			tt.Type("a")
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
			tt.Type("b")
		}},
		{"leading and repeated spaces", func(tt *ui.Tester) {
			tt.Type("   a   b")
			tt.Key(0, ui.KeyEnter)
			tt.Type("  c ")
		}},
		{"tabs", paste("a\tb\t\tc\n\td")},
		{"trailing line breaks", func(tt *ui.Tester) {
			tt.Type("a")
			tt.Key(0, ui.KeyEnter)
			tt.Key(0, ui.KeyEnter)
		}},
		{"only line breaks", paste("\n\n\n")},
		{"Shift+Enter", func(tt *ui.Tester) {
			tt.Type("a")
			tt.Key(ui.Shift, ui.KeyEnter)
			tt.Type("b")
		}},
		{"emoji", func(tt *ui.Tester) { tt.Type("a😀b👨‍👩‍👧é") }},
		{"combining marks", paste("e\u0301 \u200b \u00a0 x")},
		{"carriage returns", paste("a\r\nb\rc\r\n")},
		{"marks that look like formatting", paste("- a\n1. b\n> c\n# d\n**e** _f_ `g`")},
		{"long paste", paste(strings.Repeat("A line of words, and more words.\n\n", 3000))},
		{"signature delimiter", paste("Text\n-- \nName\nline")},
	}
}

// TestUnformattedTextGoesOutAsThePlainFieldMadeIt checks that what a user types
// or pastes with no formatting reaches the workflow as the same plain text the
// plain field of the composer made of it, in every mode and with or without
// the HTML capability.
func TestUnformattedTextGoesOutAsThePlainFieldMadeIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range composerModes {
		for _, html := range []bool{true, false} {
			for _, in := range plainInputs() {
				name := tc.name + "/" + in.name
				if !html {
					name += "/no HTML"
				}
				t.Run(name, func(t *testing.T) {
					want := plainField(t, in.act)
					var excluded []domainaccount.MailAction
					if !html {
						excluded = append(excluded, domainaccount.MailActionSendHTML)
					}
					h, tt := newRichHarness(t, "", excluded...)
					openComposer(t, h, tt, tc.open, tc.mode)
					if err := tt.Focus(plainBodyLabelOf(tc.mode)); err != nil {
						t.Fatal(err)
					}
					in.act(tt)
					tt.Frame()
					body, msg := h.view.composer.outgoingBody(h.view.richTextAvailable())
					if msg != "" {
						t.Fatalf("outgoing body refused: %s", msg)
					}
					if body.IsHTML() || body.PlainText() != want {
						t.Fatalf("outgoing body html=%v %q, want plain %q", body.IsHTML(), body.PlainText(), want)
					}
				})
			}
		}
	}
}

// typed is the input a keyboard gives: one character at a time, Enter at each
// line break.
func typed(text string) func(tt *ui.Tester) {
	return func(tt *ui.Tester) { typeLines(tt, text) }
}

// typedInputs are lines whose characters look like formatting marks. The four
// marks of the design are left to the accounts that cannot send HTML, since
// anywhere else typing them is meant to make a block.
func typedInputs(htmlOK bool) []plainInput {
	lines := []string{
		"2*3*4 = 24", "*word* and **bold** and `code` and _x_ and ~~s~~", "snake_case_name", "-- \nAda",
		"* x\n+ y\n1) z\n2. w", "[ ] task\n[x] done\n```\ncode\n```", "a - b > c # d", "  leading and  repeated   spaces",
		"line\n\n\nafter empty lines", "emoji 😀 é", "## two\n#x\n-x\n1.x", "10. ten\n1.\n-\n>",
	}
	if !htmlOK {
		lines = append(lines, "- a\n- b\n1. c\n> d\n# e")
	}
	inputs := make([]plainInput, 0, len(lines))
	for _, line := range lines {
		inputs = append(inputs, plainInput{"typed " + strings.ReplaceAll(line, "\n", "⏎"), typed(line)})
	}
	return inputs
}

// The same table, typed key by key: what goes out is what the plain field made
// of the same keys.
func TestTypedTextGoesOutAsThePlainFieldMadeIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range composerModes {
		for _, html := range []bool{true, false} {
			for _, in := range typedInputs(html) {
				name := tc.name + "/" + in.name
				if !html {
					name += "/no HTML"
				}
				t.Run(name, func(t *testing.T) {
					want := plainField(t, in.act)
					var excluded []domainaccount.MailAction
					if !html {
						excluded = append(excluded, domainaccount.MailActionSendHTML)
					}
					h, tt := newRichHarness(t, "", excluded...)
					openComposer(t, h, tt, tc.open, tc.mode)
					if err := tt.Focus(plainBodyLabelOf(tc.mode)); err != nil {
						t.Fatal(err)
					}
					in.act(tt)
					tt.Frame()
					body, msg := h.view.composer.outgoingBody(h.view.formattingOn())
					if msg != "" {
						t.Fatalf("outgoing body refused: %s", msg)
					}
					if body.IsHTML() || body.PlainText() != want {
						t.Fatalf("outgoing body html=%v %q, want plain %q", body.IsHTML(), body.PlainText(), want)
					}
				})
			}
		}
	}
}
