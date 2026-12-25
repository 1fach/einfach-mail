package mail

import (
	"errors"
	"fmt"
	"runtime"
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

// formattingOn is true where the message may be formatted: the account sends
// HTML and the message was not set to plain text.
func (v *View) formattingOn() bool {
	return v.richTextAvailable() && (v.composer == nil || !v.composer.plainOnly)
}

// bodyText is the message as plain text, with the placeholders of inline
// objects dropped.
func (cs *composerState) bodyText() string {
	return ui.Untrack(func() string { return cleanRichPlainText(cs.doc.Text()) })
}

// plainPart is the message as the plain part of what goes out: its text, with
// the marks of its lists, quotes and links where it has formatting.
func (cs *composerState) plainPart() string {
	return ui.Untrack(func() string { return plainPartOf(cs.doc.Text()) })
}

// setBodyText replaces the message with text, the caret at its end.
func (cs *composerState) setBodyText(text string) {
	cs.doc.SetText(richtext.NewText(text))
}

// showDraftText puts a draft's text in the editor and keeps it, so that a draft
// whose text is as it was loaded is left as the server has it.
func (cs *composerState) showDraftText(text richtext.Text) {
	cs.doc.SetText(text)
	cs.loaded = ui.Untrack(cs.doc.Text)
	cs.closeLink()
}

// untouched is true for a draft whose text is as it was shown and that was not
// set to plain text where the server has HTML. Editing and putting it back
// leaves it so.
func (cs *composerState) untouched() bool {
	if !cs.bound || (cs.plainOnly && cs.draft.Content().Body().IsHTML()) {
		return false
	}
	text := ui.Untrack(cs.doc.Text)
	return text.Len() == cs.loaded.Len() && text.Equal(cs.loaded)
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

// formattingRefused is the answer to formatting on an account that cannot send
// or save it. The editor never makes any there.
const formattingRefused = "This account can't send formatted text. Copy the text into a new message."

// outgoingBody is the message as it goes out. Text with no formatting goes out
// as plain text, as the plain field sent it. Text with formatting goes out as
// HTML sanitized by the application, whose size bound a very long message can
// exceed. Formatting on an account that cannot send HTML is refused, not
// dropped.
func (cs *composerState) outgoingBody(htmlOK bool) (domainmail.OutgoingBody, string) {
	text := ui.Untrack(cs.doc.Text)
	switch {
	case !hasRichFormatting(text):
		return domainmail.NewPlainOutgoingBody(cleanRichPlainText(text)), ""
	case !htmlOK:
		return domainmail.OutgoingBody{}, formattingRefused
	}
	body, err := appmail.SanitizeOutgoingHTML(text.HTML(), richPlainText(text))
	switch {
	case errors.Is(err, domainmail.ErrOutgoingBodyTooLarge):
		return domainmail.OutgoingBody{}, "This message is too large to send with formatting. Shorten it or right-click and choose Send as plain text."
	case err != nil:
		return domainmail.OutgoingBody{}, "This message could not be sent with formatting. Right-click and choose Send as plain text."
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
	// composerListIndent hangs the text of a list item 24 px in, after its
	// marker, at the design's 15 px.
	composerListIndent = 24.0 / 15
)

func (v *View) buildComposerBody(cs *composerState) {
	disabled := live(v, v.composerFieldsDisabled)
	b := &composerBody{v: v, cs: cs, c: ui.Current(), disabled: disabled, areaWidth: ui.NewSignal[float32](0)}
	b.area = ui.Column().Key(fmt.Sprintf("mail-composer-editor-%d", cs.session)).
		Style(
			s.Grow(1), s.Basis(0), s.MinHeight(theme.Length(composerEditorMinHeight)), s.Background(theme.Of().Card),
		).
		Children(func() {
			b.buildEditor()
			b.buildPopup()
			b.buildToolbar()
			b.buildLinkField()
		})
	size := b.area.Size()
	ui.Watch(size.Get, func(now, _ ui.Size) { b.areaWidth.Set(now.Width) })
	b.followFocus()
	v.trackFocus(cs, fieldBody, b.area)
}

// composerBody is the message field and what floats over it. The area is the
// column they sit in, which the floating parts are placed in.
type composerBody struct {
	v        *View
	cs       *composerState
	c        *ui.Context
	disabled func() bool
	area     ui.Element
	// areaWidth is the width of the page, as laid out.
	areaWidth *ui.Signal[float32]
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
// text size is a number the editor takes whole, as is the scale of the room
// around lists.
type editorLook struct {
	readOnly, formatting bool
	size, scale          float32
}

func (b *composerBody) buildEditor() {
	v, cs := b.v, b.cs
	label, placeholder := composerBodyLabels(cs.mode)
	look := func() editorLook {
		return editorLook{readOnly: b.disabled(), formatting: v.formattingOn(), size: theme.BodyLarge(), scale: theme.Scaled(1)}
	}
	// The document keeps the text, the selection and the undo steps, and
	// cs.scroll where the editor is scrolled to.
	switchOn(v, look, func(l editorLook) {
		space := newBlockSpace(cs.doc, l.scale, composerParagraphGap*l.size)
		cs.space = space
		options := richtext.EditorOptions{
			Label:       label,
			Placeholder: placeholder,
			ReadOnly:    l.readOnly,
			// The editor's own shortcuts change typed text in ways nobody asked
			// for: the app converts the four marks of the design itself.
			NoMarkdown: true,
			OnChange:   func() { cs.afterEdit(l.formatting) },
			FontSize:   l.size,
			LineHeight: theme.LineReading,
			Theme:      composerEditorTheme(),
			Space:      space.Above,
			// A click on a link while composing must not launch a browser.
			OnLink:    func(string) {},
			OnKey:     func(k ui.Key, m ui.Modifiers) bool { return b.key(l, k, m) },
			OnCommand: func(name string) bool { return b.command(l, name) },
		}
		if l.formatting {
			options.OnLinkCommand = v.act(cs.openLink)
		}
		// The menu of every account, so that its Paste follows the one rule.
		options.Menu = b.menu(l)
		b.editor = richtext.EditorBase(cs.doc, options).
			TrackScroll(cs.scroll).
			Key(fmt.Sprintf("mail-body-input-%d", cs.session)).
			Style(
				s.Grow(1), s.Basis(0), s.MinHeight(0),
				s.PaddingTop(theme.Space5), s.PaddingBottom(composerBottomRoom), s.PaddingLeft(theme.SpaceXL),
				s.PaddingRight(b.columnRoomRight),
			).
			OnPointer(cs.gate.pointer).
			OnKeyUp(func(ui.KeyEvent) bool { cs.gate.keyUp(); return false })
		replying := cs.mode == composerReply || cs.mode == composerReplyAll
		if v.composerMayFocus() && cs.takesFocus(fieldBody, replying) {
			b.editor.AutoFocus()
		}
	})
}

// composerEditorTheme is the look of the page: the room between paragraphs and
// the hang of a list, with the markers of lists in the subtle text color and
// the bar along a quote in the firm hairline.
func composerEditorTheme() *richtext.Theme {
	colors := theme.Of()
	return &richtext.Theme{
		ParagraphSpacing: composerParagraphGap,
		Indent:           composerListIndent,
		Marker:           colors.TextSubtle,
		QuoteBar:         colors.HairlineStrong,
	}
}

// columnRoomRight is the room right of the text. The editor spans the page, so
// that a click beside or below the text lands in it, and the text keeps its
// column of composerColumnWidth at the left.
func (b *composerBody) columnRoomRight() float32 {
	width := b.areaWidth.Get()
	return max(theme.SpaceXL, width-theme.SpaceXL-composerColumnWidth)
}

// key is asked about each key the editor gets, before the editor acts on it.
func (b *composerBody) key(l editorLook, k ui.Key, m ui.Modifiers) bool {
	if b.clipboardKey(l, k, m) {
		return true
	}
	if !l.readOnly && b.unofferedKey(l, k, m) {
		return true
	}
	if k == ui.KeyBackspace && m == 0 && b.cs.undoConversion() {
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
	switch {
	case name == "paste" && !l.readOnly:
		b.cs.paste(b.c, l.formatting)
		return true
	case name == "copy":
		b.cs.copySelection(b.c, l.formatting)
		return true
	case name == "cut" && !l.readOnly:
		b.cs.cutSelection(b.c, l.formatting)
		return true
	case l.readOnly:
		return false
	case !l.formatting:
		return formattingCommand(name)
	}
	return unofferedCommand(name, b.inList())
}

// unofferedKey takes the keys of formatting the message does not offer: all of
// them where the account cannot send HTML, and alignment, checklists and
// indentation outside a list elsewhere. They must do nothing, and not reach
// an action of the app that shares the key.
func (b *composerBody) unofferedKey(l editorLook, k ui.Key, m ui.Modifiers) bool {
	if !l.formatting {
		return formattingKey(k, m)
	}
	return unofferedFormattingKey(k, m, b.inList())
}

// inList is true when the caret is in an item of a list.
func (b *composerBody) inList() bool {
	_, caret := b.cs.doc.Selection()
	return ui.Untrack(b.cs.doc.Text).ParagraphStyleAt(caret).List != richtext.NoList
}

// unofferedFormattingKey is a key of formatting that the toolbar, the popup and
// the menu do not offer, which the recipient would never see.
func unofferedFormattingKey(k ui.Key, m ui.Modifiers, inList bool) bool {
	switch m {
	case ui.Cmd:
		switch k {
		case ui.KeyL, ui.KeyR:
			return true
		case ui.KeyE:
			// On a Mac it is Code, which the popup offers.
			return runtime.GOOS != "darwin"
		case ui.KeyBracketLeft, ui.KeyBracketRight:
			return !inList
		}
	case ui.Cmd | ui.Shift:
		switch k {
		case ui.KeyL, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyBackslash:
			return true
		}
	}
	return false
}

// unofferedCommand is the same for the commands of a menu bar.
func unofferedCommand(name string, inList bool) bool {
	switch name {
	case "alignLeft", "alignCenter", "alignRight", "tasks":
		return true
	case "indent", "outdent":
		return !inList
	}
	return false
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
