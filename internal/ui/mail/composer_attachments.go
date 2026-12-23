package mail

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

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

func (cs *composerState) removeAttachment(path string) {
	cs.attachments = slices.DeleteFunc(slices.Clone(cs.attachments), func(f SelectedLocalFile) bool { return f.Path == path })
	cs.attachErr = ""
}

func (v *View) buildComposerAttachmentsSection(cs *composerState) {
	disabled := func() bool { return v.composerFieldsDisabled() || cs.attachPicking }
	hasFiles := func() bool { return len(cs.attachments) > 0 }
	attachLabel := func() string { return pendingLabel(cs.attachPicking, "Choosing file…", "Attach file…") }
	files := ui.NewMemoFunc(live(v, func() []SelectedLocalFile { return cs.attachments }), slices.Equal[[]SelectedLocalFile])

	v.show(func() bool { return v.canAttachFiles(cs) }, func() {
		ui.Column().Key(fmt.Sprintf("mail-composer-attachments-%d", cs.session)).Style(s.Gap(theme.SpaceXS)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Button("").Key(fmt.Sprintf("mail-attach-file-%d", cs.session)).
					Disabled(live(v, func() bool { return disabled() || len(cs.attachments) >= domainmail.MaxOutgoingAttachments })).
					OnClick(v.act(v.pickComposerAttachments)).
					Style(s.Gap(theme.SpaceXS)).
					Children(func() {
						ui.Icon(icons.Paperclip).Style(s.FontSize(theme.Body))
						ui.Text(live(v, attachLabel)).Style(s.SingleLine(true))
					})
				v.show(hasFiles, func() {
					ui.Text(live(v, func() string {
						return fmt.Sprintf("%d file(s) · %s / 25.0 MB", len(cs.attachments), formatByteSize(cs.totalAttachedBytes()))
					})).Style(mutedCaption)
				})
			})

			v.show(func() bool { return cs.attachErr != "" }, func() {
				ui.Text(live(v, func() string { return cs.attachErr })).
					Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().Danger.Base))
			})

			ui.For(files, func(f SelectedLocalFile) string { return f.Path }, func(f SelectedLocalFile) {
				v.buildComposerAttachmentRow(cs, f, live(v, disabled))
			})

			v.show(func() bool { return hasFiles() && v.draftWritesSupported() }, func() {
				ui.Text("Save draft is unavailable while files are attached. Send directly or remove attachments to save a draft.").
					Style(mutedCaption)
			})
		})
	})
}

func (v *View) buildComposerAttachmentRow(cs *composerState, f SelectedLocalFile, disabled func() bool) {
	p := theme.Of()
	rowKey := composerAttachmentRowKey(cs.session, f.Path)
	ui.Row().Key(rowKey).
		Style(s.Padding(theme.SpaceXS, theme.SpaceS), s.Gap(theme.SpaceS), s.Align(s.Center), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard)).
		Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(domainmail.SanitizeAttachmentName(f.Name)).Style(s.FontSize(theme.Body), s.SingleLine(true))
				ui.Text(formatByteSize(f.Size)).Style(mutedCaption, s.SingleLine(true))
			})
			ui.Button("Remove").Key(rowKey + "-remove").
				Disabled(disabled).
				OnClick(v.act(func() { cs.removeAttachment(f.Path) }))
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
