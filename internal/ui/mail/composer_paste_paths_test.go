package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func htmlClipboard(html, text string) transfer.Data {
	return transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte(text)),
		transfer.Bytes(transfer.HTML, []byte(html)),
	))
}

const (
	clipList = `<ul><li><b>Bold</b> one</li><li><a href="https://example.test/">link</a></li></ul>`
	// clipLinks has a link that is allowed, one that is not secure and one that
	// runs script.
	clipLinks = `<p><a href="https://ok.example.test/">ok</a> <a href="http://plain.example.test/">plain</a> <a href="javascript:alert(1)">script</a></p>`
)

// pasteWays are the ways a person pastes. Each takes the clipboard.
var pasteWays = []struct {
	name string
	do   func(r *popupRig)
}{
	{"Ctrl+V", func(r *popupRig) { r.tt.Key(ui.Cmd, ui.KeyV) }},
	{"Shift+Insert", func(r *popupRig) { r.tt.Key(ui.Shift, ui.KeyInsert) }},
	{"menu bar command", func(r *popupRig) { r.tt.Command("paste") }},
	{"right-click Paste", func(r *popupRig) {
		r.openMenu()
		if err := r.tt.Click("Paste"); err != nil {
			r.t.Fatal(err)
		}
	}},
}

// An account that cannot send HTML gets no formatting by any way in.
func TestAccountWithoutHTMLPastesPlainTextByEveryWay(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, way := range pasteWays {
		t.Run(way.name, func(t *testing.T) {
			r := newPopupRig(t, 3, domainaccount.MailActionSendHTML)
			r.cs.doc.SetText(richtext.NewText("ab"))
			r.cs.doc.SetSelection(1, 1)
			r.tt.SetClipboardData(htmlClipboard(clipList, "Bold one\nlink"))
			way.do(r)
			r.tt.Frame()
			// A right click puts the caret where it is, so the text may land at the end.
			if got := r.cs.bodyText(); !strings.Contains(got, "Bold one\nlink") {
				t.Fatalf("text = %q, want the plain text pasted", got)
			}
			if hasRichFormatting(r.cs.doc.Text()) {
				t.Fatal("the paste brought formatting")
			}
		})
	}
}

// Where HTML can be sent, the same ways keep the formatting, and a link the
// message may not carry loses its link and keeps its text.
func TestPasteKeepsFormattingAndDropsRefusedLinks(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, way := range pasteWays {
		t.Run(way.name, func(t *testing.T) {
			r := newPopupRig(t, 3)
			r.cs.doc.SetText(richtext.NewText(""))
			r.cs.doc.SetSelection(0, 0)
			r.tt.SetClipboardData(htmlClipboard(clipLinks, "ok plain script"))
			way.do(r)
			r.tt.Frame()
			if got := r.cs.bodyText(); got != "ok plain script" {
				t.Fatalf("text = %q, want every word kept", got)
			}
			text := r.cs.doc.Text()
			for at, want := range map[int]string{0: "https://ok.example.test/", 3: "", 9: ""} {
				if got := text.AttributesAt(at).Link; got != want {
					t.Errorf("link at %d = %q, want %q", at, got, want)
				}
			}
		})
	}
	t.Run("list", func(t *testing.T) {
		r := newPopupRig(t, 3)
		r.cs.doc.SetText(richtext.NewText(""))
		r.tt.SetClipboardData(htmlClipboard(clipList, "Bold one\nlink"))
		r.tt.Key(ui.Shift, ui.KeyInsert)
		if got := r.cs.doc.Text().ParagraphStyleAt(0).List; got != richtext.Bullets {
			t.Fatalf("list style = %v, want a bulleted list", got)
		}
	})
}

// A paste of plain text is the plain text, as the old field had it.
func TestPasteOfPlainTextOnlyMatchesTheCommand(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3)
	r.cs.doc.SetText(richtext.NewText(""))
	r.tt.SetClipboardData(htmlClipboard(clipList, "Bold one\nlink"))
	r.tt.Command("pasteAndMatchStyle")
	if hasRichFormatting(r.cs.doc.Text()) || r.cs.bodyText() != "Bold one\nlink" {
		t.Fatalf("paste and match style gave %q formatted=%v", r.cs.bodyText(), hasRichFormatting(r.cs.doc.Text()))
	}
}

// Ctrl+Insert copies and Shift+Delete cuts, as the old field did, whatever the
// account.
func TestCopyAndCutKeysOfTheOldField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, plainOnly := range []bool{false, true} {
		name := "HTML account"
		var excluded []domainaccount.MailAction
		if plainOnly {
			name = "no HTML"
			excluded = append(excluded, domainaccount.MailActionSendHTML)
		}
		t.Run(name, func(t *testing.T) {
			r := newPopupRig(t, 3, excluded...)
			r.cs.doc.SetText(richtext.NewText("one two three"))
			r.cs.doc.SetSelection(4, 7)
			r.tt.Key(ui.Ctrl, ui.KeyInsert)
			if got := r.tt.Clipboard(); got != "two" {
				t.Fatalf("clipboard after Ctrl+Insert = %q", got)
			}
			if r.cs.bodyText() != "one two three" {
				t.Fatalf("copy changed the text: %q", r.cs.bodyText())
			}
			r.tt.Key(ui.Shift, ui.KeyDelete)
			if got := r.tt.Clipboard(); got != "two" || r.cs.bodyText() != "one  three" {
				t.Fatalf("after Shift+Delete clipboard=%q text=%q", got, r.cs.bodyText())
			}
		})
	}
}

// A message that holds formatting on an account that cannot send it is refused,
// not sent or saved as something else.
func TestFormattingOnAnAccountWithoutHTMLIsRefused(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3, domainaccount.MailActionSendHTML)
	r.cs.doc.SetText(formattedText())
	if _, msg := r.cs.outgoingBody(false); msg == "" {
		t.Error("a send with formatting was not refused")
	}
	if _, msg := r.cs.draftBody(false); msg == "" {
		t.Error("a draft save with formatting was not refused")
	}
	if _, msg := r.cs.draftContentFromForm(false); msg == "" {
		t.Error("a draft form with formatting was not refused")
	}
}

// An HTML draft does not open on an account that cannot send HTML.
func TestHTMLDraftDoesNotOpenOnAnAccountWithoutHTML(t *testing.T) {
	h := newMailTestHarness(t, draftCapabilities())
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		content := draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(richDraftBody(t, "<p><b>Bold</b> body</p>"))
		return applicationtest.ServerDraft(h.accountID, id, "v1", content), nil
	}
	tt := startDraftTester(t, h)
	openDraftFromDrafts(t, h, tt, "Plan")
	if err := tt.Click("Edit draft"); err != nil {
		t.Fatalf("edit draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.draftNotice.visible() }, "refusal shown")
	if h.view.composer != nil {
		t.Fatal("an HTML draft opened on an account that cannot send HTML")
	}
}

// Undo and redo bring back text, never formatting, on an account without HTML.
func TestUndoAndRedoNeverBringFormattingBackWithoutHTML(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 3, domainaccount.MailActionSendHTML)
	r.cs.doc.SetText(richtext.NewText(""))
	r.tt.SetClipboardData(htmlClipboard(clipList, "Bold one\nlink"))
	r.tt.Key(ui.Cmd, ui.KeyV)
	r.tt.Key(ui.Cmd, ui.KeyZ)
	r.tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	if r.cs.bodyText() != "Bold one\nlink" || hasRichFormatting(r.cs.doc.Text()) {
		t.Fatalf("after undo and redo: %q formatted=%v", r.cs.bodyText(), hasRichFormatting(r.cs.doc.Text()))
	}
}
