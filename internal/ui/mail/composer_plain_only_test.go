package mail

import (
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
)

// An account that cannot send HTML gets the page of every account without any
// way to format: no shortcut, no mark typed at a line start, no formatting
// pasted, and no HTML sent whatever the document holds.
func plainOnlyComposer(t *testing.T) (*mailTestHarness, *ui.Tester, *composerState) {
	t.Helper()
	h, tt := newRichHarness(t, "", domainaccount.MailActionSendHTML)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	if err := tt.Focus(plainBodyLabelOf(composerNewMessage)); err != nil {
		t.Fatal(err)
	}
	return h, tt, h.view.composer
}

// typeByKey types one character at a time, as a keyboard does, which is what
// the editor's shortcuts for marks typed at a line start wait for.
func typeByKey(tt *ui.Tester, text string) {
	for _, r := range text {
		tt.Type(string(r))
	}
}

func requirePlain(t *testing.T, h *mailTestHarness, cs *composerState, want string) {
	t.Helper()
	if hasRichFormatting(cs.doc.Text()) {
		t.Fatalf("the document got formatting: %q", cs.doc.Text().PlainText())
	}
	body, msg := cs.outgoingBody(h.view.richTextAvailable())
	if msg != "" || body.IsHTML() || body.PlainText() != want {
		t.Fatalf("outgoing body html=%v %q (%s), want plain %q", body.IsHTML(), body.PlainText(), msg, want)
	}
}

func TestPlainOnlyAccountTakesNoFormattingShortcut(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	cmd := ui.Cmd
	for _, k := range []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{"bold", cmd, ui.KeyB}, {"italic", cmd, ui.KeyI}, {"underline", cmd, ui.KeyU}, {"link", cmd, ui.KeyK},
		{"center", cmd, ui.KeyE}, {"left", cmd, ui.KeyL}, {"right", cmd, ui.KeyR},
		{"indent", cmd, ui.KeyBracketRight}, {"outdent", cmd, ui.KeyBracketLeft},
		{"strikethrough", cmd | ui.Shift, ui.KeyX}, {"numbers", cmd | ui.Shift, ui.Key7},
		{"bullets", cmd | ui.Shift, ui.Key8}, {"tasks", cmd | ui.Shift, ui.KeyL}, {"code", cmd | ui.Shift, ui.KeyE},
		{"heading", cmd | ui.Alt, ui.Key1}, {"body", cmd | ui.Alt, ui.Key0},
	} {
		t.Run(k.name, func(t *testing.T) {
			h, tt, cs := plainOnlyComposer(t)
			tt.Type("Hello world")
			cs.doc.SetSelection(0, 5)
			tt.Key(k.mods, k.key)
			tt.Frame()
			requirePlain(t, h, cs, "Hello world")
			if cs.linkOpen {
				t.Fatal("the link shortcut opened the link row")
			}
		})
	}
}

func TestPlainOnlyAccountTakesNoFormattingCommand(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, name := range []string{"bold", "italic", "underline", "strikethrough", "code", "bullets", "numbers", "tasks", "indent", "quote", "codeBlock", "link", "heading2", "alignCenter"} {
		t.Run(name, func(t *testing.T) {
			h, tt, cs := plainOnlyComposer(t)
			tt.Type("Hello world")
			cs.doc.SetSelection(0, 5)
			tt.Command(name)
			requirePlain(t, h, cs, "Hello world")
		})
	}
}

func TestPlainOnlyAccountTypesMarksAsText(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, cs := plainOnlyComposer(t)
	for _, line := range []string{"- a", "1. b", "> c", "# d", "**e** _f_ `g`"} {
		typeByKey(tt, line)
		tt.Key(0, ui.KeyEnter)
	}
	tt.Frame()
	requirePlain(t, h, cs, "- a\n1. b\n> c\n# d\n**e** _f_ `g`\n")
}

func TestPlainOnlyAccountPastesTextWithoutFormatting(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, cs := plainOnlyComposer(t)
	tt.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte("Bold and link")),
		transfer.Bytes(transfer.HTML, []byte(`<p><b>Bold</b> and <a href="https://example.test/">link</a></p>`)),
	)))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	requirePlain(t, h, cs, "Bold and link")
	tt.Command("paste")
	tt.Frame()
	requirePlain(t, h, cs, "Bold and linkBold and link")
}

// Whatever a document holds, an account that cannot send HTML sends plain text.
func TestPlainOnlyAccountSendsPlainTextWhateverTheDocumentHolds(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, _, cs := plainOnlyComposer(t)
	cs.doc.SetText(formattedText())
	if !hasRichFormatting(cs.doc.Text()) {
		t.Fatal("the fixture has no formatting")
	}
	body, msg := cs.outgoingBody(false)
	if msg != "" || body.IsHTML() {
		t.Fatalf("outgoing body html=%v (%s), want plain text", body.IsHTML(), msg)
	}
	content, msg := cs.draftContentFromForm(h.view.richTextAvailable())
	if msg != "" || content.Body().IsHTML() {
		t.Fatalf("draft body html=%v (%s), want plain text", content.Body().IsHTML(), msg)
	}
}
