package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

func (v *View) canAttachFiles(cs *composerState) bool {
	return cs != nil &&
		cs.mode == composerNewMessage &&
		!cs.bound &&
		v.opts.AttachmentFiles != nil &&
		v.mailCaps().Supports(domainaccount.MailActionSend) &&
		v.mailCaps().Supports(domainaccount.MailActionSendAttachments)
}

func (cs *composerState) totalAttachedBytes() int64 {
	var total int64
	for _, f := range cs.attachments {
		if f.Size > 0 {
			total += f.Size
		}
	}
	return total
}

func (v *View) pickComposerAttachments() {
	cs := v.composer
	if !v.canAttachFiles(cs) || v.composerFieldsDisabled() || cs.attachPicking {
		return
	}
	files := v.opts.AttachmentFiles
	ctx := v.rootCtx
	cs.attachPicking = true
	cs.attachErr = ""

	go func() {
		picked, err := files.PickAttachments(ctx)
		v.postUI(func() {
			if v.composer != cs {
				return
			}
			cs.attachPicking = false
			if err != nil {
				cs.attachErr = "Could not open the file picker."
				return
			}
			if len(picked) == 0 {
				return
			}
			cs.addPickedAttachments(picked)
		})
	}()
}

func (cs *composerState) addPickedAttachments(picked []SelectedLocalFile) {
	total := cs.totalAttachedBytes()
	var rejectedReason string

	for _, f := range picked {
		if f.Path == "" {
			continue
		}
		if cs.hasAttachmentPath(f.Path) {
			continue
		}
		if len(cs.attachments) >= domainmail.MaxOutgoingAttachments {
			rejectedReason = fmt.Sprintf("You can attach at most %d files to one message.", domainmail.MaxOutgoingAttachments)
			break
		}
		if f.Size <= 0 {
			rejectedReason = "Empty files cannot be attached."
			continue
		}
		if f.Size > domainmail.MaxOutgoingAttachmentBytes {
			rejectedReason = "Attachments must be 25 MiB or smaller."
			continue
		}
		if total+f.Size > domainmail.MaxOutgoingTotalAttachmentBytes {
			rejectedReason = "Total attachment size cannot exceed 25 MiB."
			continue
		}
		f.Name = domainmail.SanitizeAttachmentName(f.Name)
		f.ContentType = domainmail.SanitizeAttachmentContentType(f.ContentType)
		cs.attachments = append(cs.attachments, f)
		total += f.Size
	}
	cs.attachErr = rejectedReason
}

func (cs *composerState) hasAttachmentPath(path string) bool {
	for _, existing := range cs.attachments {
		if existing.Path == path {
			return true
		}
	}
	return false
}

func (cs *composerState) removeAttachmentAt(index int) {
	if index < 0 || index >= len(cs.attachments) {
		return
	}
	cs.attachments = append(cs.attachments[:index], cs.attachments[index+1:]...)
	cs.attachErr = ""
}

func (v *View) buildComposerAttachmentsSection(cs *composerState, disabled bool) {
	if !v.canAttachFiles(cs) {
		return
	}
	p := theme.Of()
	sess := cs.session

	ui.Column().Key(fmt.Sprintf("mail-composer-attachments-%d", sess)).Style(s.Gap(theme.SpaceXS)).Children(func() {
		ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center), s.Wrap(true)).Children(func() {
			btnLabel := "Attach file…"
			if cs.attachPicking {
				btnLabel = "Choosing file…"
			}
			ui.Button(btnLabel).Key(fmt.Sprintf("mail-attach-file-%d", sess)).
				Disabled(disabled || cs.attachPicking || len(cs.attachments) >= domainmail.MaxOutgoingAttachments).
				OnClick(v.pickComposerAttachments).
				Style(s.Gap(theme.SpaceXS)).
				Children(func() {
					ui.Icon(icons.Paperclip).Style(s.FontSize(theme.Body()))
					ui.Text(btnLabel).Style(s.SingleLine(true))
				})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(cs.attachments) > 0 {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Textf("%d file(s) · %s / 25.0 MB", len(cs.attachments), formatByteSize(cs.totalAttachedBytes())).
					Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if cs.attachErr != "" {
			// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(cs.attachErr).Style(s.FontSize(theme.Caption()), s.TextColor(p.Danger.Base))
		}

		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, f := range cs.attachments {
			idx := i
			rowKey := composerAttachmentRowKey(sess, f.Path)
			// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Row().Key(rowKey).
				Style(s.Padding(theme.SpaceXS, theme.SpaceS), s.Gap(theme.SpaceS), s.Align(s.Center), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard)).
				Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
						ui.Text(domainmail.SanitizeAttachmentName(f.Name)).Style(s.FontSize(theme.Body()), s.SingleLine(true))
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(formatByteSize(f.Size)).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true))
					})
					ui.Button("Remove").Key(rowKey + "-remove").
						Disabled(disabled || cs.attachPicking).
						OnClick(func() { cs.removeAttachmentAt(idx) })
				})
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(cs.attachments) > 0 && v.draftWritesSupported() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Save draft is unavailable while files are attached. Send directly or remove attachments to save a draft.").
				Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
		}
	})
}

// composerAttachmentRowKey derives a widget key from the attachment's local path
// so removing an earlier row never shifts the keys (and focus/state) of later rows.
func composerAttachmentRowKey(session uint64, path string) string {
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("mail-composer-att-%d-%s", session, hex.EncodeToString(sum[:6]))
}

func localAttachmentReadMessage(err error) string {
	switch {
	case errors.Is(err, domainmail.ErrEmptyAttachment):
		return "One of the attached files is empty. Remove it before sending."
	case errors.Is(err, domainmail.ErrAttachmentTooLarge):
		return "The attached files exceed the 25 MiB limit. Remove a file before sending."
	case errors.Is(err, domainmail.ErrTooManyAttachments):
		return fmt.Sprintf("You can attach at most %d files to one message.", domainmail.MaxOutgoingAttachments)
	default:
		return "An attached file could not be read. Nothing was sent. Remove or re-attach the file and try again."
	}
}
