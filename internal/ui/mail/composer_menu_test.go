package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	domainaccount "einfach-mail/internal/domain/account"
)

// menuRig is an open composer with a formatted message and its right-click
// menu at hand.
func (r *popupRig) openMenu() {
	r.t.Helper()
	// Linux draws its menus in the window.
	r.tt.SetSystemMenus(false)
	r.tt.RightClickAt(r.at(34))
	r.tt.Frame()
}

func (r *popupRig) menuHas(label string) bool {
	r.tt.Frame()
	for _, info := range r.tt.AccessAll() {
		if info.Name == label && (info.Role == ui.RoleMenuItem || info.Role == ui.RoleMenuItemCheckBox) {
			return true
		}
	}
	return false
}

func TestEditorMenuHasTheDesignsItems(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.openMenu()
	for _, want := range []string{"Cut", "Copy", "Paste", "Add link", "Bulleted list", "Numbered list", "Quote", sendAsPlainText} {
		if !r.menuHas(want) {
			t.Errorf("the menu lacks %q; texts=%q", want, r.tt.Texts())
		}
	}
	if item, _ := r.tt.AccessByRole(ui.RoleMenuItemCheckBox, sendAsPlainText); item.Checked {
		t.Error("Send as plain text starts checked")
	}
}

func TestEditorMenuOffersEditLinkInALink(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.cs.doc.SetSelection(30, 36)
	r.cs.doc.SetLink("https://example.test/plan")
	r.cs.doc.SetSelection(32, 32)
	r.tt.Frame()
	r.openMenu()
	if !r.menuHas("Edit link") || r.menuHas("Add link") {
		t.Fatalf("the menu in a link is wrong; texts=%q", r.tt.Texts())
	}
}

func TestEditorMenuRunsTheParagraphFormats(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		item string
		on   func(richtext.ParagraphStyle) bool
	}{
		{"Bulleted list", func(p richtext.ParagraphStyle) bool { return p.List == richtext.Bullets }},
		{"Numbered list", func(p richtext.ParagraphStyle) bool { return p.List == richtext.Numbers }},
		{"Quote", func(p richtext.ParagraphStyle) bool { return p.Quote }},
	} {
		t.Run(tc.item, func(t *testing.T) {
			r := newPopupRig(t, 6)
			r.cs.doc.SetSelection(1, 1)
			r.openMenu()
			if err := r.tt.Click(tc.item); err != nil {
				t.Fatal(err)
			}
			if !tc.on(r.cs.doc.Text().ParagraphStyleAt(1)) {
				t.Errorf("%s did not format the paragraph", tc.item)
			}
		})
	}
}

func TestEditorMenuAddLinkOpensTheField(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.selectWord(32)
	r.openMenu()
	if err := r.tt.Click("Add link"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.linkField(); !ok {
		t.Fatal("Add link did not open the link field")
	}
}

// Send as plain text on a message with no formatting has nothing to ask.
func TestSendAsPlainTextOnAnUnformattedMessageTakesEffectAtOnce(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.openMenu()
	if err := r.tt.Click(sendAsPlainText); err != nil {
		t.Fatal(err)
	}
	r.tt.Frame()
	if r.tt.HasText(plainSwitchAsk) {
		t.Fatal("an unformatted message was asked about")
	}
	if !r.cs.plainOnly {
		t.Fatal("the message was not set to plain text")
	}
	requirePlainOnlyPage(t, r)

	// The item shows the state and turns formatting back on.
	r.openMenu()
	if item, ok := r.tt.AccessByRole(ui.RoleMenuItemCheckBox, sendAsPlainText); !ok || !item.Checked {
		t.Fatalf("Send as plain text is not checked: %+v", item)
	}
	for _, gone := range []string{"Add link", "Bulleted list", "Numbered list", "Quote"} {
		if r.menuHas(gone) {
			t.Errorf("%q is still in the menu of a plain message", gone)
		}
	}
	if err := r.tt.Click(sendAsPlainText); err != nil {
		t.Fatal(err)
	}
	r.tt.Frame()
	if r.cs.plainOnly || r.cs.toolbarOpen {
		t.Fatalf("formatting did not come back closed: plainOnly=%v toolbar=%v", r.cs.plainOnly, r.cs.toolbarOpen)
	}
	if _, ok := r.tt.AccessByRole(ui.RoleButton, toggleName); !ok {
		t.Error("Aa did not come back")
	}
}

// requirePlainOnlyPage is the page of an account without HTML: no Aa, popup or
// toolbar, no shortcut, no mark typed, and a plain body.
func requirePlainOnlyPage(t *testing.T, r *popupRig) {
	t.Helper()
	r.tt.Frame()
	if _, ok := r.tt.AccessByRole(ui.RoleButton, toggleName); ok {
		t.Error("Aa is shown")
	}
	r.cs.doc.SetSelection(0, 0)
	r.tt.Key(ui.Cmd, ui.KeyB)
	typeByKey(r.tt, "- x")
	if hasRichFormatting(r.cs.doc.Text()) {
		t.Fatalf("a shortcut or a typed mark formatted a plain message: %q", r.cs.doc.Text().PlainText())
	}
	r.selectWordForPlain(t)
	body, msg := r.cs.outgoingBody(r.h.view.formattingOn())
	if msg != "" || body.IsHTML() {
		t.Fatalf("a plain message is sent as html=%v (%s)", body.IsHTML(), msg)
	}
}

// selectWordForPlain selects text and checks that no popup comes.
func (r *popupRig) selectWordForPlain(t *testing.T) {
	t.Helper()
	p := r.at(60)
	r.tt.PressButton(p, 0, 1)
	r.tt.ReleaseButton(p, 0)
	r.tt.PressButton(p, 0, 2)
	r.tt.ReleaseButton(p, 0)
	if r.shown() {
		t.Error("the popup shows in a plain message")
	}
}

func TestSendAsPlainTextOnAFormattedMessageAsksFirst(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	newFormatted := func(t *testing.T) *popupRig {
		r := newPopupRig(t, 3)
		r.cs.doc.SetSelection(0, 5)
		r.cs.doc.ToggleBold()
		r.cs.doc.SetSelection(7, 7)
		r.tt.Frame()
		r.openMenu()
		if err := r.tt.Click(sendAsPlainText); err != nil {
			t.Fatal(err)
		}
		r.tt.Frame()
		if !r.tt.HasText("Send as plain text?") {
			t.Fatalf("the dialog has no title Send as plain text?; texts=%q", r.tt.Texts())
		}
		if !r.cs.confirmPlain || !r.tt.HasText(plainSwitchAsk) || !r.tt.HasText(plainSwitchBody) {
			t.Fatalf("a formatted message was not asked about; texts=%q", r.tt.Texts())
		}
		if r.cs.plainOnly || !hasRichFormatting(r.cs.doc.Text()) {
			t.Fatal("formatting went before the answer")
		}
		return r
	}

	t.Run("keep", func(t *testing.T) {
		r := newFormatted(t)
		if err := r.tt.Click(plainSwitchKeep); err != nil {
			t.Fatal(err)
		}
		r.tt.Frame()
		if r.cs.confirmPlain || r.cs.plainOnly || !hasRichFormatting(r.cs.doc.Text()) {
			t.Fatal("keeping the formatting changed the message")
		}
	})
	t.Run("escape", func(t *testing.T) {
		r := newFormatted(t)
		r.tt.Key(0, ui.KeyEscape)
		r.tt.Frame()
		if r.cs.confirmPlain || r.cs.plainOnly || !hasRichFormatting(r.cs.doc.Text()) {
			t.Fatal("Escape changed the message")
		}
	})
	t.Run("switch", func(t *testing.T) {
		r := newFormatted(t)
		words := r.cs.plainPart()
		before, _ := r.cs.doc.Selection()
		if err := r.tt.Click(plainSwitchApply); err != nil {
			t.Fatal(err)
		}
		r.tt.Frame()
		if !r.cs.plainOnly || r.cs.confirmPlain || hasRichFormatting(r.cs.doc.Text()) {
			t.Fatal("the message kept its formatting")
		}
		if r.cs.bodyText() != words {
			t.Errorf("the words changed: %q to %q", words, r.cs.bodyText())
		}
		if a, z := r.cs.doc.Selection(); a != before || z != before {
			t.Errorf("the caret moved from %d to %d..%d", before, a, z)
		}
		body, msg := r.cs.outgoingBody(r.h.view.formattingOn())
		if msg != "" || body.IsHTML() || body.PlainText() != words {
			t.Errorf("sent html=%v %q (%s)", body.IsHTML(), body.PlainText(), msg)
		}
	})
}

func TestAnAccountWithoutHTMLKeepsTheEditorsOwnMenu(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6, domainaccount.MailActionSendHTML)
	r.openMenu()
	for _, gone := range []string{"Add link", "Bulleted list", "Numbered list", "Quote", sendAsPlainText} {
		if r.menuHas(gone) {
			t.Errorf("%q is in the menu of an account that cannot send HTML", gone)
		}
	}
	if !r.menuHas("Paste") {
		t.Errorf("the editing items are gone; texts=%q", r.tt.Texts())
	}
}

func TestEditorMenuFormatsAreOffWhileTheMessageIsSending(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newPopupRig(t, 6)
	r.h.view.commit(func() { r.cs.inFlight = true })
	r.openMenu()
	for _, label := range []string{"Bulleted list", "Numbered list", "Quote", sendAsPlainText} {
		item, ok := r.tt.AccessNamed(label)
		if ok && !item.Disabled {
			t.Errorf("%q is enabled while sending", label)
		}
	}
	if err := r.tt.Click("Quote"); err == nil && r.cs.doc.Text().ParagraphStyleAt(1).Quote {
		t.Error("Quote ran while sending")
	}
}
