package mail

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	sendAsPlainText  = "Send as plain text"
	plainSwitchAsk   = "Switch to plain text?"
	plainSwitchBody  = "Formatting and links will be removed from this message."
	plainSwitchKeep  = "Keep formatting"
	plainSwitchApply = "Switch to plain text"
)

// menu is the right-click menu of the message of an account that sends HTML:
// the editing commands, the commands of a link, list and quote, and the choice
// to send this message as plain text.
func (b *composerBody) menu(l editorLook) func(m *ui.Menu) {
	v, cs := b.v, b.cs
	return components.GlassMenu(func(m *ui.Menu) {
		m.EditItems()
		m.Separator()
		if l.formatting {
			b.formatItems(m, l.readOnly)
			m.Separator()
		}
		m.Item(sendAsPlainText).Checked(cs.plainOnly).Disabled(l.readOnly).OnClick(v.act(cs.togglePlainOnly))
	})
}

func (b *composerBody) formatItems(m *ui.Menu, readOnly bool) {
	cs, doc := b.cs, b.cs.doc
	anchor, caret := doc.Selection()
	link := doc.Formatting().Link
	label := "Add link"
	if link != "" {
		label = "Edit link"
	}
	components.MenuItem(m, components.MenuItemSpec{
		Label: label, Icon: icons.Link, Disabled: readOnly || (link == "" && anchor == caret), OnClick: b.v.act(cs.openLink),
	}).Shortcut(ui.Cmd, ui.KeyK)
	for _, item := range []struct {
		label string
		icon  *ui.SVG
		run   func()
	}{
		{"Bulleted list", icons.ListBullets, func() { doc.ToggleList(richtext.Bullets) }},
		{"Numbered list", icons.ListNumbers, func() { doc.ToggleList(richtext.Numbers) }},
		{"Quote", icons.Quotes, doc.ToggleQuote},
	} {
		components.MenuItem(m, components.MenuItemSpec{Label: item.label, Icon: item.icon, Disabled: readOnly, OnClick: item.run})
	}
}

// togglePlainOnly turns formatting off for this message, asking first when the
// message has any, and back on.
func (cs *composerState) togglePlainOnly() {
	switch {
	case cs.plainOnly:
		cs.plainOnly = false
	case ui.Untrack(func() bool { return hasRichFormatting(cs.doc.Text()) }):
		cs.confirmPlain = true
	default:
		cs.setPlainOnly()
	}
}

// setPlainOnly strips what formatting the message has, keeping the words and
// the place of the caret, and takes the formatting parts away.
func (cs *composerState) setPlainOnly() {
	anchor, caret := cs.doc.Selection()
	if hasRichFormatting(cs.doc.Text()) {
		text := cs.bodyText()
		cs.doc.SetText(richtext.NewText(text))
		n := len([]rune(text))
		cs.doc.SetSelection(min(anchor, n), min(caret, n))
	}
	cs.plainOnly, cs.confirmPlain, cs.toolbarOpen = true, false, false
	cs.closeLink()
}

// buildPlainTextSwitchDialog asks before formatting is removed.
func (v *View) buildPlainTextSwitchDialog() {
	open := v.dialogSignal(
		func() bool { return v.composer != nil && v.composer.confirmPlain },
		func() { v.composer.confirmPlain = false },
	)
	ui.Dialog(open, func(panel ui.Element) {
		components.ConfirmPanel(panel).Key("mail-plain-switch").Role(ui.RoleAlertDialog).Label(plainSwitchAsk)
		components.DialogHeading(plainSwitchAsk)
		components.DialogBody(plainSwitchBody).Style(s.TextColor(theme.Of().TextMuted))
		components.DialogButtons(func() {
			components.DialogCancelButton(plainSwitchKeep).Key("mail-plain-switch-keep").AutoFocus().
				OnClick(func() { open.Set(false) })
			components.DialogDangerButton(plainSwitchApply).Key("mail-plain-switch-apply").
				OnClick(v.act(func() {
					if cs := v.composer; cs != nil && cs.confirmPlain {
						cs.setPlainOnly()
					}
				}))
		})
	})
}
