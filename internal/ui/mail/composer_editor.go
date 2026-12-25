package mail

import (
	"errors"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/theme"
)

func (v *View) richTextAvailable() bool {
	return v.mailCaps().Supports(domainaccount.MailActionSendHTML)
}

// bodyText is the message as plain text, with the placeholders of inline
// objects dropped.
func (cs *composerState) bodyText() string {
	return ui.Untrack(func() string { return cleanRichPlainText(cs.doc.Text()) })
}

// setBodyText replaces the message with text, the caret at its end.
func (cs *composerState) setBodyText(text string) {
	cs.doc.SetText(richtext.NewText(text))
}

// showDraftText puts a draft's text in the editor and notes the version, so
// that a draft nobody edited is left as the server has it.
func (cs *composerState) showDraftText(text richtext.Text) {
	cs.doc.SetText(text)
	cs.loadedVersion = ui.Untrack(cs.doc.Version)
	cs.closeLink()
}

// untouched is true for a draft the user has not edited since it was shown.
func (cs *composerState) untouched() bool {
	return cs.bound && ui.Untrack(cs.doc.Version) == cs.loadedVersion
}

func (cs *composerState) closeLink() {
	cs.linkOpen = false
	cs.linkURL.Set("")
	cs.linkErr = ""
}

func hasRichFormatting(text richtext.Text) bool {
	for _, paragraph := range text.Paragraphs() {
		style := paragraph.Style
		style.ID = ""
		if style != (richtext.ParagraphStyle{}) {
			return true
		}
		for _, run := range paragraph.Runs {
			if run.Attributes != (richtext.Attributes{}) {
				return true
			}
		}
	}
	return false
}

// cleanRichPlainText drops the placeholders of inline attachments.
func cleanRichPlainText(text richtext.Text) string {
	return strings.ReplaceAll(text.PlainText(), "\uFFFC", "")
}

// outgoingBody is the message as it goes out. Text with no formatting goes out
// as plain text, as the plain field sent it. Text with formatting goes out as
// HTML sanitized by the application, whose size bound a very long message can
// exceed. An account that cannot send HTML sends plain text whatever the
// editor holds.
func (cs *composerState) outgoingBody(htmlOK bool) (domainmail.OutgoingBody, string) {
	text := ui.Untrack(cs.doc.Text)
	plain := cleanRichPlainText(text)
	if !htmlOK || !hasRichFormatting(text) {
		return domainmail.NewPlainOutgoingBody(plain), ""
	}
	body, err := appmail.SanitizeOutgoingHTML(text.HTML(), plain)
	switch {
	case errors.Is(err, domainmail.ErrOutgoingBodyTooLarge):
		return domainmail.OutgoingBody{}, "The message is too large to send as rich text. Shorten it or switch to plain text."
	case err != nil:
		return domainmail.OutgoingBody{}, "The rich text message could not be prepared. Switch to plain text to send it."
	}
	return body, ""
}

// The page of the message: text in a column of composerColumnWidth between the
// padding of the form rows, with composerBottomRoom under the last line so that
// it can scroll clear of the floating toolbar.
const (
	// composerEditorMinHeight keeps the message usable in a short window,
	// which scrolls instead.
	composerEditorMinHeight float32 = 160
	composerColumnWidth     float32 = 600
	composerBottomRoom      float32 = 64
	// composerParagraphGap is the room between two paragraphs, in ems of the
	// text: 12 px at the design's 15 px.
	composerParagraphGap = 12.0 / 15
)

func (v *View) buildComposerBody(cs *composerState) {
	disabled := live(v, v.composerFieldsDisabled)
	v.buildLinkRow(cs, disabled)
	b := &composerBody{v: v, cs: cs, c: ui.Current(), disabled: disabled}
	b.area = ui.Column().Key(fmt.Sprintf("mail-composer-editor-%d", cs.session)).
		Style(
			s.Grow(1), s.Basis(0), s.MinHeight(theme.Length(composerEditorMinHeight)), s.Background(theme.Of().Card),
		).
		Children(func() {
			b.buildEditor()
			b.buildPopup()
			b.buildToolbar()
		})
	b.followFocus()
}

// composerBody is the message field and what floats over it. The area is the
// column they sit in, which the floating parts are placed in.
type composerBody struct {
	v        *View
	cs       *composerState
	c        *ui.Context
	disabled func() bool
	area     ui.Element
	// editor is the editor as last built, made anew as its look changes.
	editor ui.Element

	// focusIn and popupFocus say that the keyboard is in the area, and in the
	// popup.
	focusIn, popupFocus *ui.Signal[bool]
	// nudge asks for the floating parts to be placed again once the layout of
	// a resize is known.
	nudge   *ui.Signal[int]
	geom    *ui.Memo[floatGeom]
	visible *ui.Memo[bool]
	popupEl ui.Element
}

// editorLook is what makes the editor be built anew: a read-only editor is
// read-only for good, one without formatting has no shortcuts for it, and the
// text size is a number the editor takes whole.
type editorLook struct {
	readOnly, formatting bool
	size                 float32
}

func (b *composerBody) buildEditor() {
	v, cs := b.v, b.cs
	label, placeholder := composerBodyLabels(cs.mode)
	look := func() editorLook {
		return editorLook{readOnly: b.disabled(), formatting: v.richTextAvailable(), size: theme.BodyLarge()}
	}
	// The document keeps the text, the selection and the undo steps, and
	// cs.scroll where the editor is scrolled to.
	switchOn(v, look, func(l editorLook) {
		options := richtext.EditorOptions{
			Label:       label,
			Placeholder: placeholder,
			ReadOnly:    l.readOnly,
			NoMarkdown:  !l.formatting,
			FontSize:    l.size,
			LineHeight:  theme.LineReading,
			Theme:       &richtext.Theme{ParagraphSpacing: composerParagraphGap},
			// A click on a link while composing must not launch a browser.
			OnLink:    func(string) {},
			OnKey:     func(k ui.Key, m ui.Modifiers) bool { return b.key(l, k, m) },
			OnCommand: func(name string) bool { return b.command(l, name) },
		}
		if l.formatting {
			options.OnLinkCommand = v.act(cs.openLink)
		}
		b.editor = richtext.EditorBase(cs.doc, options).
			TrackScroll(cs.scroll).
			Key(fmt.Sprintf("mail-body-input-%d", cs.session)).
			Style(
				s.Grow(1), s.Basis(0), s.MinHeight(0), s.MaxWidth(composerColumnWidth+2*theme.SpaceXL),
				s.Padding(theme.Space5, theme.SpaceXL, composerBottomRoom, theme.SpaceXL),
			).
			OnPointer(cs.gate.pointer).
			OnKeyUp(func(ui.KeyEvent) bool { cs.gate.keyUp(); return false })
		if (cs.mode == composerReply || cs.mode == composerReplyAll) && v.composerMayFocus() {
			b.editor.AutoFocus()
		}
	})
}

// key is asked about each key the editor gets, before the editor acts on it.
func (b *composerBody) key(l editorLook, k ui.Key, m ui.Modifiers) bool {
	if !l.formatting && plainKey(b.c, b.cs.doc, l.readOnly, k, m) {
		return true
	}
	if k == ui.KeyEscape && m == 0 && b.visible != nil && b.visible.Peek() {
		b.dismissPopup()
		return true
	}
	b.cs.gate.keyDown(k, m)
	return false
}

// command is asked about each command of a menu the editor is to run.
func (b *composerBody) command(l editorLook, name string) bool {
	b.cs.gate.command()
	return !l.formatting && plainCommand(b.c, b.cs.doc, name)
}

// plainKey keeps an editor of an account that sends plain text only to plain
// text: the keys of the formatting commands do nothing, and a paste takes the
// clipboard's text without its formatting.
func plainKey(c *ui.Context, doc *richtext.Document, readOnly bool, k ui.Key, m ui.Modifiers) bool {
	if readOnly {
		return false
	}
	if formattingKey(k, m) {
		return true
	}
	if k == ui.KeyV && m == ui.Cmd {
		doc.InsertText(c.Clipboard().Text())
		return true
	}
	return false
}

// plainCommand does the same for the commands of a menu bar.
func plainCommand(c *ui.Context, doc *richtext.Document, name string) bool {
	if name == "paste" {
		doc.InsertText(c.Clipboard().Text())
		return true
	}
	return formattingCommand(name)
}

// formattingKey is a key the editor takes as a formatting command.
func formattingKey(k ui.Key, m ui.Modifiers) bool {
	switch m {
	case ui.Cmd:
		switch k {
		case ui.KeyB, ui.KeyI, ui.KeyU, ui.KeyK, ui.KeyE, ui.KeyL, ui.KeyR, ui.KeyBracketLeft, ui.KeyBracketRight:
			return true
		}
	case ui.Cmd | ui.Shift:
		switch k {
		case ui.KeyX, ui.Key7, ui.Key8, ui.KeyL, ui.KeyE, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyBackslash:
			return true
		}
	case ui.Cmd | ui.Alt:
		return k >= ui.Key0 && k <= ui.Key6
	}
	return false
}

// formattingCommand is a command of the Format menu.
func formattingCommand(name string) bool {
	switch name {
	case "bold", "italic", "underline", "strikethrough", "code", "bullets", "numbers", "tasks", "indent", "outdent",
		"alignLeft", "alignCenter", "alignRight", "quote", "codeBlock", "link":
		return true
	}
	return strings.HasPrefix(name, "heading")
}

func (cs *composerState) toggleLink() {
	if cs.linkOpen {
		cs.closeLink()
		return
	}
	cs.openLink()
}

func (cs *composerState) openLink() {
	cs.linkURL.Set(cs.doc.Formatting().Link)
	cs.linkErr = ""
	cs.linkOpen = true
}

func (v *View) buildLinkRow(cs *composerState, disabled func() bool) {
	doc := cs.doc
	apply := v.act(cs.applyLink)
	v.show(func() bool { return cs.linkOpen }, func() {
		ui.Column().Key(fmt.Sprintf("mail-rich-link-row-%d", cs.session)).Style(s.Gap(theme.SpaceXXS), s.Padding(0, theme.SpaceXL, theme.SpaceS)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceXS), s.Wrap(true), s.Align(s.Center)).Children(func() {
				input := ui.TextInput(cs.linkURL).
					Placeholder("https://example.com").
					OnSubmit(apply).
					Key(fmt.Sprintf("mail-rich-link-input-%d", cs.session)).
					Label("Link address").
					Style(s.Width(280)).
					Disabled(disabled)
				if v.composerMayFocus() {
					input.AutoFocus()
				}
				ui.PrimaryButton("Apply").Key(fmt.Sprintf("mail-rich-link-apply-%d", cs.session)).
					Disabled(disabled).
					OnClick(apply)
				ui.Show(func() bool { return doc.Formatting().Link != "" }, func() {
					ui.Button("Remove").Key(fmt.Sprintf("mail-rich-link-remove-%d", cs.session)).
						Disabled(disabled).
						OnClick(v.act(cs.removeLink))
				})
			})
			v.show(func() bool { return cs.linkErr != "" }, func() {
				ui.Text(live(v, func() string { return cs.linkErr })).
					Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().Danger.Base)).
					Role(ui.RoleAlert)
			})
		})
	})
}

// applyLink links only to an address a recipient may open: https with a host
// and no user information, or mailto.
func (cs *composerState) applyLink() {
	link, ok := appmail.AllowedExternalMessageURL(cs.linkURL.Peek())
	if !ok {
		cs.linkErr = "Links must start with https:// or mailto:."
		return
	}
	cs.doc.SetLink(link.URL())
	cs.closeLink()
}

func (cs *composerState) removeLink() {
	cs.doc.SetLink("")
	cs.closeLink()
}
