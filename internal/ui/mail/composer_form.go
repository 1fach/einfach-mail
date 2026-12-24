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
func composerRow(key, label string, labelWidth float32, content func()) {
	p := theme.Of()
	ui.Row().Key(key).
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

func (v *View) buildComposerFormFields(cs *composerState) {
	disabled := live(v, v.composerFieldsDisabled)
	draftsEnabled := v.draftWritesSupported()
	autoFocus := v.composerMayFocus()
	// A new message opened with To filled starts in Subject. It reads To as it
	// stands when the form is built, so a pop-out after the user cleared To
	// starts there.
	focusSubject := !cs.bound && strings.TrimSpace(cs.to.Peek()) != ""
	labelWidth := composerLabelWidth
	if cs.mode == composerForward {
		labelWidth = composerForwardLabelWidth
	}
	recipients := func(id, label string, multi, focus bool) {
		composerRow(fmt.Sprintf("%s-row-%d", id, cs.session), label, labelWidth, func() {
			components.RecipientInput(components.RecipientInputSpec{
				ID:          fmt.Sprintf("%s-%d", id, cs.session),
				Label:       label,
				Value:       cs.to,
				Suggestions: live(v, func() []components.RecipientSuggestion { return v.contactSuggestions }),
				Multi:       multi,
				Disabled:    disabled,
				AutoFocus:   focus,
				Inline:      true,
				Valid:       validRecipient,
			})
		})
		ui.Column().Style(s.Padding(0, theme.SpaceXL)).Children(v.buildContactsNotice)
	}
	field := func(id, label string, value *ui.Signal[string], focus bool, edited func(), trailing func()) {
		composerRow(fmt.Sprintf("%s-row-%d", id, cs.session), label, labelWidth, func() {
			input := composerInput(value).
				Key(fmt.Sprintf("%s-%d", id, cs.session)).
				Label(label).
				Disabled(disabled)
			if focus {
				input.AutoFocus()
			}
			if edited != nil {
				input.OnChange(edited)
			}
			if trailing != nil {
				trailing()
			}
		})
	}
	v.buildComposerFromRow(cs, labelWidth, disabled)
	switch cs.mode {
	case composerNewMessage:
		recipients("mail-recipient-input", "To", draftsEnabled, autoFocus && !focusSubject)
		field("mail-cc-input", "Cc", cs.cc, false, nil, func() { v.buildBccReveal(cs, disabled) })
		// Editing Bcc keeps its row, so clearing the text does not take the
		// field from under the caret.
		v.show(func() bool { return cs.bccShown || strings.TrimSpace(cs.bcc.Get()) != "" }, func() {
			field("mail-bcc-input", "Bcc", cs.bcc, false, v.act(func() { cs.bccShown = true }), nil)
		})
		field("mail-subject-input", "Subject", cs.subject, autoFocus && focusSubject, nil, nil)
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
		recipients("mail-forward-recipient-input", "Forward to", true, autoFocus)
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

// buildBccReveal ends the Cc row with a quiet text button that shows the Bcc
// row, which a message with no Bcc has no use for.
func (v *View) buildBccReveal(cs *composerState, disabled func() bool) {
	p := theme.Of()
	v.show(func() bool { return !cs.bccShown && strings.TrimSpace(cs.bcc.Get()) == "" }, func() {
		ui.ButtonBase().Key(fmt.Sprintf("mail-bcc-reveal-%d", cs.session)).
			Label("Show Bcc").
			Disabled(disabled).
			OnClick(v.act(func() { cs.bccShown = true })).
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
			text:    func() string { return draftNote(len(cs.attachments) > 0, cs.richMode) },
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
