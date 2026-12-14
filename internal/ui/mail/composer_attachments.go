package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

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

func (v *View) buildComposerAttachmentsSection(c *ui.Context, cs *composerState, disabled bool) {
	if !v.canAttachFiles(cs) {
		return
	}
	p := theme.Of(c)
	sess := cs.session

	ui.Column(c.Key(fmt.Sprintf("mail-composer-attachments-%d", sess))).Gap(theme.SpaceXS).Children(func() {
		ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Wrap().Children(func() {
			btnLabel := "Attach file…"
			if cs.attachPicking {
				btnLabel = "Choosing file…"
			}
			ui.Button(c.Key(fmt.Sprintf("mail-attach-file-%d", sess)), btnLabel).
				Disabled(disabled || cs.attachPicking || len(cs.attachments) >= domainmail.MaxOutgoingAttachments).
				OnClick(v.pickComposerAttachments).
				Gap(theme.SpaceXS).
				Children(func() {
					ui.Icon(c, icons.Paperclip).FontSize(theme.Body(c))
					ui.Text(c, btnLabel).SingleLine()
				})
			if len(cs.attachments) > 0 {
				ui.Text(c, fmt.Sprintf("%d file(s) · %s / 25.0 MB", len(cs.attachments), formatByteSize(cs.totalAttachedBytes()))).
					FontSize(theme.Caption(c)).TextColor(p.TextMuted)
			}
		})

		if cs.attachErr != "" {
			ui.Text(c, cs.attachErr).FontSize(theme.Caption(c)).TextColor(p.Danger.Base)
		}

		for i, f := range cs.attachments {
			idx := i
			rowKey := composerAttachmentRowKey(sess, f.Path)
			ui.Row(c.Key(rowKey)).
				Padding(theme.SpaceXS, theme.SpaceS).
				Gap(theme.SpaceS).
				AlignItems(ui.Center).
				Background(p.Card).
				Border(1, p.Divider).
				Radius(theme.RadiusCard).
				Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.SpaceXXS).Children(func() {
						ui.Text(c, domainmail.SanitizeAttachmentName(f.Name)).FontSize(theme.Body(c)).SingleLine()
						ui.Text(c, formatByteSize(f.Size)).FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
					})
					ui.Button(c.Key(rowKey+"-remove"), "Remove").
						Disabled(disabled || cs.attachPicking).
						OnClick(func() { cs.removeAttachmentAt(idx) })
				})
		}

		if len(cs.attachments) > 0 && v.draftWritesSupported() {
			ui.Text(c, "Save draft is unavailable while files are attached. Send directly or remove attachments to save a draft.").
				FontSize(theme.Caption(c)).TextColor(p.TextMuted)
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
