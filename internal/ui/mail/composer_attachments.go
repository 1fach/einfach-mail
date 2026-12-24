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

// buildAttachButton is the footer's paperclip. It shows only where files can be
// attached.
func (v *View) buildAttachButton(cs *composerState) {
	p := theme.Of()
	label := live(v, func() string { return pendingLabel(cs.attachPicking, "Choosing file…", "Attach file…") })
	size := theme.Length(theme.ControlHeight)
	v.show(func() bool { return v.canAttachFiles(cs) }, func() {
		ui.ButtonBase().Key(fmt.Sprintf("mail-attach-file-%d", cs.session)).
			Label(label).
			Tooltip(label).
			Disabled(live(v, func() bool {
				return v.composerFieldsDisabled() || cs.attachPicking || len(cs.attachments) >= domainmail.MaxOutgoingAttachments
			})).
			OnClick(v.act(v.pickComposerAttachments)).
			Style(
				s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusS),
				s.TextColor(p.TextMuted), s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
				s.Pressed(s.Background(p.Active)),
				s.Disabled(s.TextColor(p.TextDisabled)),
			).
			Children(func() {
				ui.Icon(icons.Paperclip).Style(s.FontSize(theme.Length(18)), s.Margin(0, s.AutoMargin))
			})
	})
}

// buildComposerAttachments lists the attached files as chips above the footer,
// and says why a file was refused.
func (v *View) buildComposerAttachments(cs *composerState) {
	disabled := live(v, func() bool { return v.composerFieldsDisabled() || cs.attachPicking })
	files := ui.NewMemoFunc(live(v, func() []SelectedLocalFile { return cs.attachments }), slices.Equal[[]SelectedLocalFile])
	v.show(func() bool { return v.canAttachFiles(cs) && (len(cs.attachments) > 0 || cs.attachErr != "") }, func() {
		ui.Column().Key(fmt.Sprintf("mail-composer-attachments-%d", cs.session)).
			Style(
				s.NoShrink(true), s.Gap(theme.SpaceS), s.Padding(theme.SpaceM, theme.SpaceXL),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(theme.Of().Divider),
			).
			Children(func() {
				v.show(func() bool { return cs.attachErr != "" }, func() {
					ui.Text(live(v, func() string { return cs.attachErr })).
						Role(ui.RoleAlert).
						Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().Danger.Base))
				})
				ui.Row().Style(s.Gap(theme.SpaceS), s.Wrap(true)).Children(func() {
					ui.For(files, func(f SelectedLocalFile) string { return f.Path }, func(f SelectedLocalFile) {
						v.buildComposerAttachmentChip(cs, f, disabled)
					})
				})
			})
	})
}

// buildComposerAttachmentChip is the reader's attachment chip for a file still
// on the disk, with its own remove button.
func (v *View) buildComposerAttachmentChip(cs *composerState, f SelectedLocalFile, disabled func() bool) {
	p := theme.Of()
	rowKey := composerAttachmentRowKey(cs.session, f.Path)
	name := domainmail.SanitizeAttachmentName(f.Name)
	meta := formatByteSize(f.Size)
	if label := attachmentTypeLabel(name); label != "" {
		meta = label + " · " + meta
	}
	ui.Row().Key(rowKey).
		Role(ui.RoleGroup).
		Label(name).
		Style(
			s.MaxWidth(theme.Length(attachmentChipMaxWidth)), s.MinWidth(0), s.Gap(theme.SpaceM-2), s.Align(s.Center),
			s.Padding(theme.SpaceS), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(attachmentChipRadius),
		).
		Children(func() {
			buildChipTile(rowKey+"-tile", kindTint(domainmail.PreviewKindFor(name, f.ContentType)))
			ui.Column().Style(s.MinWidth(0)).Children(func() {
				ui.Text(name).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(meta).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
			})
			size := theme.Length(theme.IconXS + 6)
			ui.ButtonBase().Key(rowKey+"-remove").
				Label("Remove "+name).
				Tooltip("Remove").
				Disabled(disabled).
				OnClick(v.act(func() { cs.removeAttachment(f.Path) })).
				Style(
					s.Width(size), s.Height(size), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
					s.TextColor(p.TextSubtle), s.Hover(s.Background(p.ListHover), s.TextColor(p.Text)),
					s.Pressed(s.Background(p.Active)),
					s.Disabled(s.TextColor(p.TextDisabled)),
				).
				Children(func() {
					ui.Icon(icons.Close).Style(s.FontSize(theme.Length(theme.IconXS)), s.Margin(0, s.AutoMargin))
				})
		})
}

// composerAttachmentRowKey derives the key from the path, so removing an
// earlier row does not shift the focus and state of later rows.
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
