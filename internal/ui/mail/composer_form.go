package mail

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// composerRowHeight is the least height of a field row, the design's 44.
	composerRowHeight float32 = 44
	// composerLabelWidth is the width of a row's label. The forward composer's
	// longer "Forward to" needs more.
	composerLabelWidth        float32 = 64
	composerForwardLabelWidth float32 = 80
)

// composerRow is one hairline row of the form: a label, then what it edits.
// Everything on a row aligns with the rows above it, so each row of a composer
// takes the same label width.
func composerRow(key, label string, labelWidth float32, content func()) ui.Element {
	p := theme.Of()
	return ui.Row().Key(key).
		Style(
			s.MinHeight(theme.Length(composerRowHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceS),
			s.Padding(theme.SpaceS, theme.SpaceXL), s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Divider),
		).
		Children(func() {
			ui.Text(label).Style(
				s.Width(theme.Length(labelWidth)), s.NoShrink(true), s.FontSize(theme.Body), s.TextColor(p.TextSubtle),
			).AccessHidden(true)
			content()
		})
}

// composerField is a field of the form that holds the keyboard.
type composerField int

const (
	fieldNone composerField = iota
	fieldTo
	fieldCc
	fieldBcc
	fieldSubject
	fieldBody
	// fieldElsewhere asks that no field of the form takes the keyboard: the
	// search field or the list held it.
	fieldElsewhere
)

// trackFocus keeps which field of the form holds the keyboard, and none once it
// leaves the form for the search field or the list.
func (v *View) trackFocus(cs *composerState, field composerField, row ui.Element) {
	ui.Watch(row.FocusWithin, func(in, _ bool) {
		v.apply(func() {
			switch {
			case in:
				cs.lastFocus = field
			case cs.lastFocus == field:
				cs.lastFocus = fieldNone
			}
		})
	})
}

// takesFocus says whether field asks for the keyboard as the form is built. A
// view that was out of sight names the field that had it. Otherwise it is the
// default one, as a new message has it.
func (cs *composerState) takesFocus(field composerField, byDefault bool) bool {
	if cs.refocus != fieldNone {
		return cs.refocus == field
	}
	return byDefault
}

// composerInput is a text input with no box of its own, for a composerRow.
func composerInput(value *ui.Signal[string]) *ui.TextInputElement {
	input := ui.TextInputBase(value)
	input.Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.Body), s.TextColor(theme.Of().Text))
	return input
}

func validRecipient(address string) bool {
	_, err := domainmail.ParseRecipient(address)
	return err == nil
}

// recipientRow is a row of the form that takes recipients, with chips.
type recipientRow struct {
	id, label string
	value     *ui.Signal[string]
	multi     bool
	field     composerField
	focus     bool
	// trailing ends the row after the input.
	trailing func()
}

func (v *View) buildComposerFormFields(cs *composerState) {
	disabled := live(v, v.composerFieldsDisabled)
	draftsEnabled := v.draftWritesSupported()
	autoFocus := v.composerMayFocus()
	// wants says whether which asks for the keyboard as the form is built.
	wants := func(which composerField, byDefault bool) bool { return autoFocus && cs.takesFocus(which, byDefault) }
	v.settleRefocus(cs)
	// A new message opened with To filled starts in Subject. It reads To as it
	// stands when the form is built, so a pop-out after the user cleared To
	// starts there.
	focusSubject := !cs.bound && strings.TrimSpace(cs.to.Peek()) != ""
	labelWidth := composerLabelWidth
	if cs.mode == composerForward {
		labelWidth = composerForwardLabelWidth
	}
	recipients := func(r recipientRow) {
		row := composerRow(fmt.Sprintf("%s-row-%d", r.id, cs.session), r.label, labelWidth, func() {
			components.RecipientInput(components.RecipientInputSpec{
				ID:          fmt.Sprintf("%s-%d", r.id, cs.session),
				Label:       r.label,
				Value:       r.value,
				Suggestions: live(v, func() []components.RecipientSuggestion { return v.contactSuggestions }),
				Multi:       r.multi,
				Disabled:    disabled,
				AutoFocus:   r.focus,
				Inline:      true,
				Valid:       validRecipient,
			})
			if r.trailing != nil {
				r.trailing()
			}
		})
		v.trackFocus(cs, r.field, row)
	}
	// The notice of contacts that cannot be read is shown once, under the first
	// recipient row.
	contactsNotice := func() {
		ui.Column().Style(s.Padding(0, theme.SpaceXL)).Children(v.buildContactsNotice)
	}
	field := func(id, label string, value *ui.Signal[string], focus bool) {
		row := composerRow(fmt.Sprintf("%s-row-%d", id, cs.session), label, labelWidth, func() {
			input := composerInput(value).
				Key(fmt.Sprintf("%s-%d", id, cs.session)).
				Label(label).
				Disabled(disabled)
			if focus {
				input.AutoFocus()
			}
		})
		v.trackFocus(cs, fieldSubject, row)
	}
	v.buildComposerFromRow(cs, labelWidth, disabled)
	switch cs.mode {
	case composerNewMessage:
		recipients(recipientRow{id: "mail-recipient-input", label: "To", value: cs.to, multi: draftsEnabled, field: fieldTo, focus: wants(fieldTo, !focusSubject)})
		contactsNotice()
		// Cc and Bcc take several recipients whether or not the account saves
		// drafts, as their text always has.
		recipients(recipientRow{id: "mail-cc-input", label: "Cc", value: cs.cc, multi: true, field: fieldCc, focus: wants(fieldCc, false), trailing: func() { v.buildBccReveal(cs, disabled) }})
		v.show(func() bool { return cs.bccShown || strings.TrimSpace(cs.bcc.Get()) != "" }, func() {
			v.keepBccRow(cs)
			focus := cs.bccFocus
			recipients(recipientRow{id: "mail-bcc-input", label: "Bcc", value: cs.bcc, multi: true, field: fieldBcc, focus: focus || wants(fieldBcc, false)})
			if focus {
				v.settleBccFocus(cs)
			}
		})
		field("mail-subject-input", "Subject", cs.subject, wants(fieldSubject, focusSubject))
	case composerReply:
		composerRow("mail-reply-context", "To", labelWidth, func() {
			ui.Text("The mail service will use the original message's reply recipients, including Reply-To when present.").
				Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.Label), s.TextColor(theme.Of().TextMuted))
		})
		buildComposerSourceSubject("mail-reply-subject", labelWidth, cs.sourceSubject, cs.hasSourceSubj)
	case composerReplyAll:
		composerRow("mail-reply-all-row", "", labelWidth, func() { v.buildReplyAllRecipients(cs) })
		buildComposerSourceNote("mail-reply-all-context", labelWidth, "Reply all goes to exactly the recipients shown above.")
		buildComposerSourceSubject("mail-reply-all-subject", labelWidth, cs.sourceSubject, cs.hasSourceSubj)
	case composerForward:
		recipients(recipientRow{id: "mail-forward-recipient-input", label: "Forward to", value: cs.to, multi: true, field: fieldTo, focus: wants(fieldTo, true)})
		contactsNotice()
		buildComposerSourceSubject("mail-forward-subject", labelWidth, cs.sourceSubject, cs.hasSourceSubj)
		buildComposerSourceNote("mail-forward-context", labelWidth, "Forward the original message.")
		ui.Column().Style(s.Padding(0, theme.SpaceXL)).Children(func() { v.buildForwardAttachmentNotice(cs) })
	}
	v.buildComposerBody(cs)
}

// buildComposerFromRow shows the sender: the one address as it is, or a choice
// among the account's verified senders.
func (v *View) buildComposerFromRow(cs *composerState, labelWidth float32, disabled func() bool) {
	composerRow(fmt.Sprintf("mail-from-row-%d", cs.session), "From", labelWidth, func() {
		if len(cs.verifiedSenders) > 1 {
			ui.Select(cs.fromChoice, senderOptions(cs.verifiedSenders)).
				Key(fmt.Sprintf("mail-from-select-%d", cs.session)).
				Label("From").
				Disabled(disabled).
				Style(s.Background(s.Transparent), s.BorderWidth(0), s.Padding(0), s.FontSize(theme.Body))
			return
		}
		name, address := v.senderIdentity()
		p := theme.Of()
		ui.Row().Key(fmt.Sprintf("mail-from-%d", cs.session)).
			Label("From "+strings.TrimSpace(name+" "+address)).
			Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceS), s.Align(s.Center)).
			Children(func() {
				for _, part := range []string{name, address} {
					if part != "" {
						ui.Text(part).Style(s.SingleLine(true), s.FontSize(theme.Body), s.TextColor(p.Text))
					}
				}
			})
	})
}

// senderIdentity is the account's name and mailbox address, as the message
// goes out when no alias is chosen.
func (v *View) senderIdentity() (name, address string) {
	profile := v.account.Profile
	name = strings.TrimSpace(profile.DisplayName())
	if mailbox, ok := profile.Mailbox().Get(); ok {
		address = mailbox.Address()
	}
	if address == "" && name == "" {
		name = profile.Label()
	}
	if name == address {
		name = ""
	}
	return name, address
}

// keepBccRow remembers the Bcc row once it holds an address, so clearing the
// text, or removing its last chip, does not take the row from under the caret.
func (v *View) keepBccRow(cs *composerState) {
	ui.Watch(cs.bcc.Get, func(text, _ string) {
		if strings.TrimSpace(text) != "" && !cs.bccShown {
			v.commit(func() { cs.bccShown = true })
		}
	})
}

// settleRefocus ends the request that a field takes the keyboard back once the
// form is up, so a later build of it, as a pop-out does, leaves the focus to the
// form.
func (v *View) settleRefocus(cs *composerState) {
	if cs.refocus == fieldNone {
		return
	}
	settled := false
	ui.AfterFrame(func() {
		if !settled {
			settled = true
			v.apply(func() { cs.refocus = fieldNone })
		}
	})
}

// settleBccFocus clears the request that the Bcc row took the focus once the
// row is up, so that building it again, as a pop-out does, leaves the focus to
// the form.
func (v *View) settleBccFocus(cs *composerState) {
	settled := false
	ui.AfterFrame(func() {
		if !settled {
			settled = true
			v.commit(func() { cs.bccFocus = false })
		}
	})
}

// buildBccReveal ends the Cc row with a quiet text button that shows the Bcc
// row, which a message with no Bcc has no use for.
func (v *View) buildBccReveal(cs *composerState, disabled func() bool) {
	p := theme.Of()
	v.show(func() bool { return !cs.bccShown && strings.TrimSpace(cs.bcc.Get()) == "" }, func() {
		ui.ButtonBase().Key(fmt.Sprintf("mail-bcc-reveal-%d", cs.session)).
			Label("Show Bcc").
			Disabled(disabled).
			OnClick(v.act(func() { cs.bccShown, cs.bccFocus = true, true })).
			Style(
				s.Height(theme.Length(theme.ControlHeightSmall)), s.NoShrink(true), s.Padding(0, theme.SpaceS),
				s.Radius(theme.RadiusS), s.TextColor(p.TextSubtle),
				s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
				s.Pressed(s.Background(p.Active)),
				s.Disabled(s.TextColor(p.TextDisabled)),
			).
			Children(func() {
				ui.Text("Bcc").Style(s.FontSize(theme.Label), s.FontWeight(s.Medium))
			})
	})
}

func buildComposerSourceNote(id string, labelWidth float32, text string) {
	composerRow(id, "", labelWidth, func() {
		ui.Text(text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(theme.Label), s.TextColor(theme.Of().TextMuted))
	})
}

func buildComposerSourceSubject(id string, labelWidth float32, subject string, hasSubject bool) {
	if !hasSubject {
		return
	}
	composerRow(id, "Subject", labelWidth, func() {
		ui.Text("Original subject: "+subject).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(theme.Body))
	})
}

// composerFooterNote is what the footer says of the message in the form. It
// states only what the composer already knows.
type composerFooterNote struct {
	key     string
	visible func() bool
	text    func() string
}

func (v *View) composerFooterNotes(cs *composerState) []composerFooterNote {
	return []composerFooterNote{
		{
			key: "mail-composer-cc-note",
			visible: func() bool {
				return cs.mode == composerNewMessage && !cs.bound &&
					(strings.TrimSpace(cs.cc.Get()) != "" || strings.TrimSpace(cs.bcc.Get()) != "")
			},
			text: func() string { return ccBccNote(v.draftWritesSupported()) },
		},
		{
			key:     "mail-composer-draft-note",
			visible: func() bool { return v.draftNoteVisible(cs) },
			text:    func() string { return draftAttachmentsNote },
		},
	}
}

// ccBccNote says why a message with Cc or Bcc cannot go out of the form as it
// is: a plain send takes one recipient, while a saved draft keeps any number.
func ccBccNote(draftsEnabled bool) string {
	if draftsEnabled {
		return "Sending with Cc or Bcc needs a saved draft."
	}
	return "This account sends to one To address only."
}
