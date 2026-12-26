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

// canAttachFiles is true in every mode where the account can send the message
// kind and attach files. A bound draft is already on the server.
func (v *View) canAttachFiles(cs *composerState) bool {
	return cs != nil &&
		v.opts.AttachmentFiles != nil &&
		(cs.bound || v.mailCaps().Supports(cs.sendAction())) &&
		v.mailCaps().Supports(domainaccount.MailActionSendAttachments)
}

// sendAction is the account capability that sends this kind of message.
func (cs *composerState) sendAction() domainaccount.MailAction { return sendActionOf(cs.mode) }

func sendActionOf(mode composerMode) domainaccount.MailAction {
	switch mode {
	case composerReply:
		return domainaccount.MailActionReply
	case composerReplyAll:
		return domainaccount.MailActionReplyAll
	case composerForward:
		return domainaccount.MailActionForward
	default:
		return domainaccount.MailActionSend
	}
}

// keptFiles are the files of the bound draft that a save would leave on it.
func (cs *composerState) keptFiles() []domainmail.Attachment {
	if !cs.bound {
		return nil
	}
	return slices.DeleteFunc(cs.draft.Attachments(), func(a domainmail.Attachment) bool {
		return slices.Contains(cs.removed, a.ID())
	})
}

// attachedCount is every file the message would carry: those kept on the draft
// and those picked.
func (cs *composerState) attachedCount() int {
	return len(cs.keptFiles()) + len(cs.attachments)
}

// changesFiles is true once a save has files to upload or to take off.
func (cs *composerState) changesFiles() bool {
	return len(cs.attachments) > 0 || len(cs.removed) > 0
}

func (cs *composerState) totalAttachedBytes() int64 {
	var total int64
	for _, f := range cs.keptFiles() {
		if size, ok := f.Size().Get(); ok {
			total += size
		}
	}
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
		if cs.attachedCount() >= domainmail.MaxOutgoingAttachments {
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

// removeDraftFile takes a file of the bound draft off the next save. The server
// keeps it until that save runs.
func (cs *composerState) removeDraftFile(id domainmail.AttachmentID) {
	if !cs.bound || slices.Contains(cs.removed, id) {
		return
	}
	cs.removed = append(slices.Clone(cs.removed), id)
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
				return v.composerFieldsDisabled() || cs.attachPicking || cs.attachedCount() >= domainmail.MaxOutgoingAttachments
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
	kept := ui.NewMemoFunc(live(v, cs.keptFiles), sameDraftFileList)
	v.show(func() bool {
		return (v.canAttachFiles(cs) || len(cs.keptFiles()) > 0) && (cs.attachedCount() > 0 || cs.attachErr != "")
	}, func() {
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
					ui.For(kept, func(f domainmail.Attachment) string { return f.ID().Value() }, func(f domainmail.Attachment) {
						v.buildDraftFileChip(cs, f, disabled)
					})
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
	v.buildOutgoingFileChip(composerAttachmentRowKey(cs.session, f.Path), f.Name, f.ContentType, f.Size, disabled,
		func() { cs.removeAttachment(f.Path) })
}

// buildDraftFileChip is the chip of a file the bound draft already holds on the
// server. Its remove button takes it off the next save.
func (v *View) buildDraftFileChip(cs *composerState, f domainmail.Attachment, disabled func() bool) {
	size, _ := f.Size().Get()
	v.buildOutgoingFileChip(composerAttachmentRowKey(cs.session, "server:"+f.ID().Value()), f.Name(), f.ContentType(), size, disabled,
		func() { cs.removeDraftFile(f.ID()) })
}

// sameDraftFileList compares what a chip shows, so a rebuilt list of the same
// files keeps its rows.
func sameDraftFileList(a, b []domainmail.Attachment) bool {
	return slices.EqualFunc(a, b, func(x, y domainmail.Attachment) bool {
		xs, _ := x.Size().Get()
		ys, _ := y.Size().Get()
		return x.ID() == y.ID() && x.Name() == y.Name() && xs == ys
	})
}

func (v *View) buildOutgoingFileChip(rowKey, rawName, contentType string, size int64, disabled func() bool, remove func()) {
	p := theme.Of()
	name := domainmail.SanitizeAttachmentName(rawName)
	meta := formatByteSize(size)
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
			buildChipTile(rowKey+"-tile", kindTint(domainmail.PreviewKindFor(name, contentType)))
			ui.Column().Style(s.MinWidth(0)).Children(func() {
				ui.Text(name).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(meta).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
			})
			iconSize := theme.Length(theme.IconXS + 6)
			ui.ButtonBase().Key(rowKey+"-remove").
				Label("Remove "+name).
				Tooltip("Remove").
				Disabled(disabled).
				OnClick(v.act(remove)).
				Style(
					s.Width(iconSize), s.Height(iconSize), s.NoShrink(true), s.Padding(0), s.Radius(theme.RadiusPill),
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
