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
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	formatPlain = iota
	formatRich
)

// richTextAvailable reports whether the composer offers Rich text: the account
// can send HTML, and the composer is not bound to a server draft, which stays
// plain text because saving it would lose the formatting.
func (v *View) richTextAvailable(cs *composerState) bool {
	return v.mailCaps().Supports(domainaccount.MailActionSendHTML) && !cs.bound
}

// enterRichMode moves the plain-text body into a rich text document. A body
// that is only the inserted signature keeps the caret above it, as the plain
// field does, so the user types above the signature.
func (cs *composerState) enterRichMode() {
	text := richtext.NewText(cs.body)
	cs.richDoc = richtext.NewDocument(text)
	if cs.signedBody != "" && cs.body == cs.signedBody {
		cs.richDoc.SetSelection(0, 0)
	} else {
		cs.richDoc.SetSelection(text.Len(), text.Len())
	}
	cs.richMode = true
	cs.formatChoice = formatRich
	cs.closeRichLink()
}

// leaveRichMode moves the document's text back into the plain-text body and
// drops its formatting and links.
func (cs *composerState) leaveRichMode() {
	if cs.richMode && cs.richDoc != nil {
		cs.body = cleanRichPlainText(cs.richDoc.Text())
	}
	cs.richMode = false
	cs.richDoc = nil
	cs.formatChoice = formatPlain
	cs.confirmPlain = false
	cs.closeRichLink()
}

func (cs *composerState) closeRichLink() {
	cs.linkOpen = false
	cs.linkURL = ""
	cs.linkErr = ""
}

// changeComposerFormat acts on a choice in the format switcher. Leaving Rich
// text with formatting to lose asks first and keeps Rich text meanwhile.
func (v *View) changeComposerFormat(cs *composerState) {
	switch {
	case cs.formatChoice == formatRich && !cs.richMode:
		cs.enterRichMode()
	case cs.formatChoice == formatPlain && cs.richMode:
		if hasRichFormatting(cs.richDoc.Text()) {
			cs.formatChoice = formatRich
			cs.confirmPlain = true
			return
		}
		cs.leaveRichMode()
	}
}

// buildPlainTextSwitchDialog confirms losing formatting and links.
func (v *View) buildPlainTextSwitchDialog() {
	cs := v.composer
	if cs == nil || !cs.confirmPlain {
		return
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep cs.confirmPlain in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&cs.confirmPlain, "Switch to plain text?",
		"Formatting and links will be removed from this message.",
		ui.AlertButton{Label: "Keep rich text"}, ui.AlertButton{Label: "Switch to plain text", Destructive: true}) {
	case 1:
		cs.leaveRichMode()
	}
}

// hasRichFormatting reports whether text holds anything plain text cannot:
// a character format, a link, or a paragraph style such as a heading, list or
// quotation.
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

// cleanRichPlainText is the plain-text companion of a rich text document: its
// characters without the placeholders of inline attachments.
func cleanRichPlainText(text richtext.Text) string {
	return strings.ReplaceAll(text.PlainText(), "\uFFFC", "")
}

// outgoingBody is the body the composer sends. Plain text is the body as typed.
// Rich text is the document's HTML sanitized by the application, whose size
// bound a very long message can exceed.
func (cs *composerState) outgoingBody() (domainmail.OutgoingBody, string) {
	if !cs.richMode {
		return domainmail.NewPlainOutgoingBody(cs.body), ""
	}
	text := cs.richDoc.Text()
	body, err := appmail.SanitizeOutgoingHTML(text.HTML(), cleanRichPlainText(text))
	switch {
	case errors.Is(err, domainmail.ErrOutgoingBodyTooLarge):
		return domainmail.OutgoingBody{}, "The message is too large to send as rich text. Shorten it or switch to plain text."
	case err != nil:
		return domainmail.OutgoingBody{}, "The rich text message could not be prepared. Switch to plain text to send it."
	}
	return body, ""
}

// buildComposerBody builds the format switcher and the body field, which is the
// plain-text area or the rich text editor.
func (v *View) buildComposerBody(cs *composerState, disabled bool) {
	sess := cs.session
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.richTextAvailable(cs) {
		ui.Field("Format", func() {
			components.PillSegmented(components.PillSegmentedSpec{
				ID:       fmt.Sprintf("mail-format-switch-%d", sess),
				Label:    "Message format",
				Selected: &cs.formatChoice,
				Segments: []components.PillSegment{
					{Label: "Plain text", Disabled: disabled},
					{Label: "Rich text", Disabled: disabled},
				},
			}).OnChange(func() { v.changeComposerFormat(cs) })
		})
	}
	bodyLabel, bodyAriaLabel, bodyPlaceholder := composerBodyLabels(cs.mode)
	if cs.richMode {
		bodyAriaLabel, bodyPlaceholder = richBodyLabels(cs.mode)
	}
	ui.Field(bodyLabel, func() {
		if cs.richMode {
			v.buildRichBody(cs, bodyAriaLabel, bodyPlaceholder, disabled)
			return
		}
		// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep cs.body in a *ui.Signal and pass it
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		ta := ui.TextArea(&cs.body).
			Placeholder(bodyPlaceholder).Key(fmt.Sprintf("mail-body-input-%d", sess)).
			Bind(&cs.bodyFocus).
			Label(bodyAriaLabel).
			Style(s.Height(180)).
			Disabled(disabled)
		if cs.mode == composerReply || cs.mode == composerReplyAll {
			ta.AutoFocus()
		}
		cs.keepCaretAboveSignature(ta)
	})
}

func richBodyLabels(mode composerMode) (label, placeholder string) {
	switch mode {
	case composerReply:
		return "Rich text reply", "Write a reply"
	case composerReplyAll:
		return "Rich text reply to all", "Write a reply to all"
	case composerForward:
		return "Rich text forward note", "Add a note"
	default:
		return "Rich text message", "Write a message"
	}
}

func (v *View) buildRichBody(cs *composerState, label, placeholder string, disabled bool) {
	c := ui.Current()
	ui.Column().Key(fmt.Sprintf("mail-rich-body-%d", cs.session)).Style(s.Gap(theme.SpaceXS)).Children(func() {
		v.buildRichToolbar(cs, disabled)
		v.buildRichLinkRow(cs, disabled)
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		richtext.Editor(c.Key(fmt.Sprintf("mail-rich-body-input-%d", cs.session)), cs.richDoc, richtext.EditorOptions{
			Label:         label,
			Placeholder:   placeholder,
			ReadOnly:      disabled,
			OnLinkCommand: func() { cs.openRichLink() },
			// A click on a link while composing must not launch a browser.
			OnLink: func(string) {},
		}).Height(200)
	})
}

// buildRichToolbar formats the selection of the composer's document and shows
// the formats the selection has.
func (v *View) buildRichToolbar(cs *composerState, disabled bool) {
	doc := cs.richDoc
	formatting := doc.Formatting()
	// Each pill keeps the editor's focus and selection, so a format applies to
	// the text that was selected when it was pressed.
	pill := func(id, label string, icon *ui.SVG, active bool, run func()) components.GlassPillAction {
		return components.GlassPillAction{
			ID:        fmt.Sprintf("mail-rich-%s-%d", id, cs.session),
			Label:     label,
			Icon:      icon,
			Active:    active,
			Toggle:    true,
			Disabled:  disabled,
			KeepFocus: true,
			OnClick:   run,
		}
	}
	components.GlassPillGroup(fmt.Sprintf("mail-rich-toolbar-%d", cs.session), "Text formatting",
		pill("bold", "Bold", icons.TextBold, formatting.Bold == richtext.FormatOn, doc.ToggleBold),
		pill("italic", "Italic", icons.TextItalic, formatting.Italic == richtext.FormatOn, doc.ToggleItalic),
		pill("underline", "Underline", icons.TextUnderline, formatting.Underline == richtext.FormatOn, doc.ToggleUnderline),
		pill("strike", "Strikethrough", icons.TextStrikethrough, formatting.Strikethrough == richtext.FormatOn, doc.ToggleStrikethrough),
		pill("code", "Code", icons.Code, formatting.Code == richtext.FormatOn, doc.ToggleCode),
		pill("bullets", "Bulleted list", icons.ListBullets, formatting.Paragraph.List == richtext.Bullets, func() { doc.ToggleList(richtext.Bullets) }),
		pill("numbers", "Numbered list", icons.ListNumbers, formatting.Paragraph.List == richtext.Numbers, func() { doc.ToggleList(richtext.Numbers) }),
		pill("quote", "Quote", icons.Quotes, formatting.Paragraph.Quote, doc.ToggleQuote),
		pill("link", "Link", icons.Link, formatting.Link != "" || cs.linkOpen, cs.toggleRichLink),
	)
}

// openRichLink opens the link row on the selection's current link, if any.
func (cs *composerState) openRichLink() {
	cs.linkURL = cs.richDoc.Formatting().Link
	cs.linkErr = ""
	cs.linkOpen = true
}

func (cs *composerState) toggleRichLink() {
	if cs.linkOpen {
		cs.closeRichLink()
		return
	}
	cs.openRichLink()
}

// buildRichLinkRow asks for the URL of a link over the selection.
func (v *View) buildRichLinkRow(cs *composerState, disabled bool) {
	if !cs.linkOpen {
		return
	}
	p := theme.Of()
	ui.Column().Key(fmt.Sprintf("mail-rich-link-row-%d", cs.session)).Style(s.Gap(theme.SpaceXXS)).Children(func() {
		ui.Row().Style(s.Gap(theme.SpaceXS), s.Wrap(true), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep cs.linkURL in a *ui.Signal and pass it
			ui.TextInput(&cs.linkURL).
				Placeholder("https://example.com").
				OnSubmit(cs.applyRichLink).Key(fmt.Sprintf("mail-rich-link-input-%d", cs.session)).
				Label("Link address").
				Style(s.Width(280)).
				AutoFocus().
				Disabled(disabled)

			ui.PrimaryButton("Apply").Key(fmt.Sprintf("mail-rich-link-apply-%d", cs.session)).
				Disabled(disabled).
				OnClick(cs.applyRichLink)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if cs.richDoc.Formatting().Link != "" {
				ui.Button("Remove").Key(fmt.Sprintf("mail-rich-link-remove-%d", cs.session)).
					Disabled(disabled).
					OnClick(cs.removeRichLink)
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if cs.linkErr != "" {
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(cs.linkErr).Style(s.FontSize(theme.Caption()), s.TextColor(p.Danger.Base)).Role(ui.RoleAlert)
		}
	})
}

// applyRichLink links the selection to the typed address when it is one a
// recipient may open: https with a host and no user information, or mailto.
func (cs *composerState) applyRichLink() {
	link, ok := appmail.AllowedExternalMessageURL(cs.linkURL)
	if !ok {
		cs.linkErr = "Links must start with https:// or mailto:."
		return
	}
	cs.richDoc.SetLink(link.URL())
	cs.closeRichLink()
}

func (cs *composerState) removeRichLink() {
	cs.richDoc.SetLink("")
	cs.closeRichLink()
}
