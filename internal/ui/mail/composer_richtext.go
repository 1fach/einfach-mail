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
	body := cs.body.Peek()
	text := richtext.NewText(body)
	cs.richDoc = richtext.NewDocument(text)
	cs.richScroll = ui.NewScrollState()
	if cs.signedBody != "" && body == cs.signedBody {
		cs.richDoc.SetSelection(0, 0)
	} else {
		cs.richDoc.SetSelection(text.Len(), text.Len())
	}
	cs.richMode = true
	cs.formatChoice.Set(formatRich)
	cs.closeRichLink()
}

// leaveRichMode moves the document's text back into the plain-text body and
// drops its formatting and links.
func (cs *composerState) leaveRichMode() {
	if cs.richMode && cs.richDoc != nil {
		cs.body.Set(cleanRichPlainText(cs.richDoc.Text()))
	}
	cs.richMode = false
	cs.richDoc = nil
	cs.formatChoice.Set(formatPlain)
	cs.confirmPlain = false
	cs.closeRichLink()
}

func (cs *composerState) closeRichLink() {
	cs.linkOpen = false
	cs.linkURL.Set("")
	cs.linkErr = ""
}

// changeComposerFormat acts on a choice in the format switcher. Leaving Rich
// text with formatting to lose asks first and keeps Rich text meanwhile.
func (v *View) changeComposerFormat(cs *composerState) {
	switch choice := cs.formatChoice.Peek(); {
	case choice == formatRich && !cs.richMode:
		cs.enterRichMode()
	case choice == formatPlain && cs.richMode:
		if hasRichFormatting(cs.richDoc.Text()) {
			cs.formatChoice.Set(formatRich)
			cs.confirmPlain = true
			return
		}
		cs.leaveRichMode()
	}
}

// buildPlainTextSwitchDialog confirms losing formatting and links.
func (v *View) buildPlainTextSwitchDialog() {
	v.alert(
		func() bool { return v.composer != nil && v.composer.confirmPlain },
		func() { v.composer.confirmPlain = false },
		components.Fixed("Switch to plain text?"),
		components.Fixed("Formatting and links will be removed from this message."),
		ui.AlertButton{Label: "Keep rich text"},
		ui.AlertButton{Label: "Switch to plain text", Destructive: true, OnClick: v.act(func() {
			if cs := v.composer; cs != nil && cs.confirmPlain {
				cs.leaveRichMode()
			}
		})},
	)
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
		return domainmail.NewPlainOutgoingBody(cs.body.Peek()), ""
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
func (v *View) buildComposerBody(cs *composerState) {
	disabled := live(v, v.composerFieldsDisabled)
	v.show(func() bool { return v.richTextAvailable(cs) }, func() {
		ui.Field("Format", func() {
			components.PillSegmented(components.PillSegmentedSpec{
				ID:       fmt.Sprintf("mail-format-switch-%d", cs.session),
				Label:    "Message format",
				Selected: cs.formatChoice,
				Segments: func() []components.PillSegment {
					off := disabled()
					return []components.PillSegment{
						{Label: "Plain text", Disabled: off},
						{Label: "Rich text", Disabled: off},
					}
				},
			}).OnChange(v.act(func() { v.changeComposerFormat(cs) }))
		})
	})
	bodyLabel, label, placeholder := composerBodyLabels(cs.mode)
	ui.Field(bodyLabel, func() {
		switchOn(v, func() *richtext.Document { return cs.richDoc }, func(doc *richtext.Document) {
			if doc != nil {
				v.buildRichBody(cs, doc, disabled)
				return
			}
			v.buildPlainBody(cs, label, placeholder, disabled)
		})
	})
}

func (v *View) buildPlainBody(cs *composerState, label, placeholder string, disabled func() bool) {
	area := ui.TextArea(cs.body).Placeholder(placeholder)
	area.Key(fmt.Sprintf("mail-body-input-%d", cs.session)).
		Label(label).
		Style(s.Height(180)).
		Disabled(disabled)
	if (cs.mode == composerReply || cs.mode == composerReplyAll) && v.composerMayFocus() {
		area.AutoFocus()
	}
	v.keepCaretAboveSignature(cs, area)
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

func (v *View) buildRichBody(cs *composerState, doc *richtext.Document, disabled func() bool) {
	label, placeholder := richBodyLabels(cs.mode)
	openLink := v.act(cs.openRichLink)
	ui.Column().Key(fmt.Sprintf("mail-rich-body-%d", cs.session)).Style(s.Gap(theme.SpaceXS)).Children(func() {
		v.buildRichToolbar(cs, doc, disabled)
		v.buildRichLinkRow(cs, doc, disabled)
		// An editor is read-only for good, so it is built anew as that changes; the
		// document keeps the text, the selection and the undo steps, and
		// richScroll where the editor is scrolled to.
		switchOn(v, disabled, func(readOnly bool) {
			richtext.Editor(doc, richtext.EditorOptions{
				Label:         label,
				Placeholder:   placeholder,
				ReadOnly:      readOnly,
				OnLinkCommand: openLink,
				// A click on a link while composing must not launch a browser.
				OnLink: func(string) {},
			}).
				TrackScroll(cs.richScroll).
				Key(fmt.Sprintf("mail-rich-body-input-%d", cs.session)).
				Style(s.Height(200))
		})
	})
}

// buildRichToolbar formats the selection of the composer's document and shows
// the formats the selection has.
func (v *View) buildRichToolbar(cs *composerState, doc *richtext.Document, disabled func() bool) {
	toggleLink := v.act(cs.toggleRichLink)
	components.GlassPillGroup(fmt.Sprintf("mail-rich-toolbar-%d", cs.session), "Text formatting", live(v, func() []components.GlassPillAction {
		formatting, off := doc.Formatting(), disabled()
		// Each pill keeps the editor's focus and selection, so a format applies to
		// the text that was selected when it was pressed.
		pill := func(id, label string, icon *ui.SVG, active bool, run func()) components.GlassPillAction {
			return components.GlassPillAction{
				ID:        fmt.Sprintf("mail-rich-%s-%d", id, cs.session),
				Label:     label,
				Icon:      icon,
				Active:    active,
				Toggle:    true,
				Disabled:  off,
				KeepFocus: true,
				OnClick:   run,
			}
		}
		return []components.GlassPillAction{
			pill("bold", "Bold", icons.TextBold, formatting.Bold == richtext.FormatOn, doc.ToggleBold),
			pill("italic", "Italic", icons.TextItalic, formatting.Italic == richtext.FormatOn, doc.ToggleItalic),
			pill("underline", "Underline", icons.TextUnderline, formatting.Underline == richtext.FormatOn, doc.ToggleUnderline),
			pill("strike", "Strikethrough", icons.TextStrikethrough, formatting.Strikethrough == richtext.FormatOn, doc.ToggleStrikethrough),
			pill("code", "Code", icons.Code, formatting.Code == richtext.FormatOn, doc.ToggleCode),
			pill("bullets", "Bulleted list", icons.ListBullets, formatting.Paragraph.List == richtext.Bullets, func() { doc.ToggleList(richtext.Bullets) }),
			pill("numbers", "Numbered list", icons.ListNumbers, formatting.Paragraph.List == richtext.Numbers, func() { doc.ToggleList(richtext.Numbers) }),
			pill("quote", "Quote", icons.Quotes, formatting.Paragraph.Quote, doc.ToggleQuote),
			pill("link", "Link", icons.Link, formatting.Link != "" || cs.linkOpen, toggleLink),
		}
	}))
}

// openRichLink opens the link row on the selection's current link, if any.
func (cs *composerState) openRichLink() {
	if cs.richDoc == nil {
		return
	}
	cs.linkURL.Set(cs.richDoc.Formatting().Link)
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
func (v *View) buildRichLinkRow(cs *composerState, doc *richtext.Document, disabled func() bool) {
	apply := v.act(cs.applyRichLink)
	v.show(func() bool { return cs.linkOpen }, func() {
		ui.Column().Key(fmt.Sprintf("mail-rich-link-row-%d", cs.session)).Style(s.Gap(theme.SpaceXXS)).Children(func() {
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
						OnClick(v.act(cs.removeRichLink))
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

// applyRichLink links the selection to the typed address when it is one a
// recipient may open: https with a host and no user information, or mailto.
func (cs *composerState) applyRichLink() {
	link, ok := appmail.AllowedExternalMessageURL(cs.linkURL.Peek())
	if cs.richDoc == nil {
		return
	}
	if !ok {
		cs.linkErr = "Links must start with https:// or mailto:."
		return
	}
	cs.richDoc.SetLink(link.URL())
	cs.closeRichLink()
}

func (cs *composerState) removeRichLink() {
	if cs.richDoc == nil {
		return
	}
	cs.richDoc.SetLink("")
	cs.closeRichLink()
}
