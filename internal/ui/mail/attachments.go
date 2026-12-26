package mail

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

type attachmentListState int

const (
	attachIdle attachmentListState = iota
	attachLoading
	attachLoaded
	attachFailed
)

type savedAttachmentInfo struct {
	path   string
	policy domainmail.AttachmentOpenPolicy
}

func (v *View) loadOpenedMessageAttachments(pane *readerPane) {
	if pane.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	hasAtt, known := pane.detail.opened.Message().Metadata().HasAttachments().Get()
	if !known || !hasAtt {
		return
	}
	folder := v.readerFolder(pane)
	msgID := pane.detail.opened.Message().ID()
	pane.openAttachGen++
	gen := pane.openAttachGen
	pane.viewer.close()
	pane.detail.attachState = attachLoading
	pane.detail.attachments = nil
	pane.detail.attachErr = ""

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		list, err := workflow.ListMessageAttachments(ctx, folder, msgID)
		v.postFor(pane, func() {
			if gen != pane.openAttachGen || pane.detail.kind != detailOpened || pane.detail.opened.Message().ID() != msgID {
				return
			}
			if err != nil {
				pane.detail.attachState = attachFailed
				pane.detail.attachErr = attachmentListErrorMessage(err)
				return
			}
			pane.detail.attachState = attachLoaded
			pane.detail.attachments = list
		})
	}()
}

func (v *View) startSaveAttachment(pane *readerPane, att domainmail.Attachment) {
	v.saveAttachment(pane, att, nil)
}

func (v *View) saveAttachment(pane *readerPane, att domainmail.Attachment, viewer PopoutWindow) {
	if pane.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil ||
		v.opts.AttachmentFiles == nil || pane.detail.attachSaveActive {
		return
	}
	if att.Kind() != domainmail.AttachmentKindFile || att.IsTooLargeToDownload() {
		return
	}
	folder := v.readerFolder(pane)
	msgID := pane.detail.opened.Message().ID()
	gen := pane.openAttachGen
	files := v.opts.AttachmentFiles
	workflow := v.workflow
	ctx := v.rootCtx

	pane.detail.attachSaveActive = true
	pane.detail.failure = readerFailure{}
	pane.detail.attachSaveID = att.ID().Value()

	v.attachSavesInFlight++
	go func() {
		// The count is the view's, so it ends with the save even when the window
		// closed or docked back and drops the result.
		defer v.postUI(func() { v.attachSavesInFlight-- })
		// Pick destination first before downloading untrusted bytes.
		destPath, chosen, pickErr := files.ChooseSavePath(ctx, att.Name())
		if pickErr != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
				v.attachmentSaveFailed(pane, viewer, "Could not choose a save location for the attachment.", false)
			})
			return
		}
		if !chosen || destPath == "" {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
			})
			return
		}

		reservation, err := workflow.ReserveAttachmentExport()
		if err != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
				v.attachmentSaveFailed(pane, viewer, "Restart is in progress. The attachment was not saved.", false)
			})
			return
		}
		defer reservation.Release()

		data, dlErr := workflow.DownloadMessageAttachment(ctx, folder, msgID, att)
		if dlErr != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
				v.attachmentSaveFailed(pane, viewer, attachmentDownloadErrorMessage(dlErr), errors.Is(dlErr, appshared.ErrSignInRequired))
			})
			return
		}

		rawBytes := data.Bytes()
		if writeErr := files.WriteAttachmentFile(ctx, destPath, rawBytes); writeErr != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
				v.attachmentSaveFailed(pane, viewer, "Could not save the attachment file safely to the chosen location.", false)
			})
			return
		}

		// Both the server-provided name and the user-chosen destination name
		// must pass: renaming report.txt to report.sh at save time must not
		// enable Open.
		policy := domainmail.OpenPolicyBlocked
		if domainmail.EvaluateAttachmentOpenPolicy(att.Name(), att.ContentType(), rawBytes) == domainmail.OpenPolicyConfirm &&
			domainmail.EvaluateAttachmentOpenPolicy(filepath.Base(destPath), "", rawBytes) == domainmail.OpenPolicyConfirm {
			policy = domainmail.OpenPolicyConfirm
		}
		v.postFor(pane, func() {
			if gen != pane.openAttachGen {
				return
			}
			pane.detail.attachSaveActive = false
			pane.detail.attachSaveID = ""
			// Bytes the viewer found not to match their type never open
			// directly, whichever window previewed them and when.
			if v.previewMismatches[previewMismatchKey{msgID, att.ID().Value()}] {
				policy = domainmail.OpenPolicyBlocked
			}
			if pane.detail.savedAttachments == nil {
				pane.detail.savedAttachments = make(map[string]savedAttachmentInfo)
			}
			pane.detail.savedAttachments[att.ID().Value()] = savedAttachmentInfo{
				path:   destPath,
				policy: policy,
			}
			v.notify(components.StatusToastSpec{
				Kind:        components.StatusSuccess,
				Message:     "Attachment saved.",
				ActionLabel: showInFolderLabel,
				OnAction:    func() { v.showSavedAttachmentInFolder(destPath) },
			})
		})
	}()
}

func (v *View) attachmentSaveFailed(pane *readerPane, viewer PopoutWindow, message string, signIn bool) {
	if viewer != nil && pane.viewer.window != viewer {
		return
	}
	if viewer != nil || signIn {
		pane.detail.failure = readerFailure{message: message, signIn: signIn, viewer: viewer}
		return
	}
	v.failedIn(pane, message)
}

func (v *View) showSavedAttachmentInFolder(path string) {
	if v.opts.AttachmentFiles == nil || path == "" {
		return
	}
	files := v.opts.AttachmentFiles
	go func() {
		files.ShowInFolder(path)
	}()
}

func (v *View) askOpenSavedAttachment(pane *readerPane, saved savedAttachmentInfo) {
	// Never allow opening blocked attachments directly.
	if saved.policy != domainmail.OpenPolicyConfirm || saved.path == "" || v.opts.AttachmentFiles == nil {
		return
	}
	pane.confirmOpenAttach = true
	pane.confirmOpenAttachPath = saved.path
}

func (v *View) confirmOpenSavedAttachment(pane *readerPane) {
	path := pane.confirmOpenAttachPath
	pane.confirmOpenAttachPath = ""
	if path == "" || v.opts.AttachmentFiles == nil {
		return
	}
	gen := pane.openAttachGen
	files := v.opts.AttachmentFiles
	go func() {
		err := files.OpenSavedFile(path)
		if err != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				v.failedIn(pane, "Could not open the saved attachment with the system application.")
			})
		}
	}()
}

func (v *View) buildOpenAttachmentConfirmDialog(pane *readerPane) {
	v.confirm(confirmSpec{
		open:      func() bool { return pane.confirmOpenAttach },
		dismissed: func() { pane.confirmOpenAttach, pane.confirmOpenAttachPath = false, "" },
		title:     components.Fixed("Open saved attachment?"),
		message:   components.Fixed("Only open attachments from senders you trust. Opening a saved file launches an external application."),
		cancel:    "Cancel",
		action: confirmAction{label: "Open", onClick: v.actIn(pane, func() {
			pane.confirmOpenAttach = false
			v.confirmOpenSavedAttachment(pane)
		})},
	})
}

func (v *View) attachmentsStripVisible(pane *readerPane) bool {
	if pane.detail.kind != detailOpened || pane.detail.attachState == attachIdle {
		return false
	}
	return pane.detail.attachState != attachLoaded || len(pane.detail.attachments) > 0
}

func (v *View) buildMessageAttachmentsStrip(pane *readerPane) {
	v.show(func() bool { return v.attachmentsStripVisible(pane) }, func() {
		ui.Column().Key("mail-attachments-strip").
			Style(s.NoShrink(true), s.Gap(theme.SpaceXS)).
			Children(func() {
				switchOn(v, func() attachmentListState { return pane.detail.attachState }, func(state attachmentListState) { v.buildAttachmentsState(pane, state) })
			})
	})
}

func (v *View) buildAttachmentsState(pane *readerPane, state attachmentListState) {
	p := theme.Of()
	caption := s.Of(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle))
	switch state {
	case attachLoading:
		ui.Row().Key("mail-attachments-loading").Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Role(ui.RoleStatus).Children(func() {
			ui.Icon(icons.Paperclip).Style(caption)
			ui.Text("Loading attachments…").Style(caption)
		})
	case attachFailed:
		v.notice(func() (components.InfoBarSpec, bool) {
			return components.InfoBarSpec{
				ID:              "mail-attachments-error",
				Tone:            theme.ToneError,
				Message:         pane.detail.attachErr,
				Alert:           true,
				AccessibleLabel: pane.detail.attachErr,
				ActionLabel:     "Retry",
				OnAction:        func() { v.loadOpenedMessageAttachments(pane) },
			}, pane.detail.attachState == attachFailed
		})
	case attachLoaded:
		attachments := pane.detail.attachments
		ui.Row().Key("mail-attachments-list").Role(ui.RoleRegion).Label("Attachments").
			Style(s.Gap(theme.SpaceS), s.Wrap(true)).
			Children(func() {
				for i, att := range attachments {
					v.buildAttachmentChip(pane, i, att)
				}
			})
	}
}

func (v *View) savedAttachment(pane *readerPane, id string) (savedAttachmentInfo, bool) {
	saved, ok := pane.detail.savedAttachments[id]
	return saved, ok
}

func (v *View) savedAttachmentHasPolicy(pane *readerPane, id string, policy domainmail.AttachmentOpenPolicy) func() bool {
	return func() bool {
		saved, ok := v.savedAttachment(pane, id)
		return ok && saved.policy == policy
	}
}

// The attachment chip's tile, paddings and widest size, from the design.
const (
	attachmentChipTile     float32 = 32
	attachmentChipMaxWidth float32 = 320
	attachmentChipRadius   float32 = 10
)

// buildAttachmentChip is a chip that hugs its name. A click opens the viewer,
// which shows a card for a file it does not preview, and a right click offers
// the file's other commands.
func (v *View) buildAttachmentChip(pane *readerPane, idx int, att domainmail.Attachment) {
	p := theme.Of()
	attID := att.ID().Value()
	keyPrefix := "mail-att-" + strconv.Itoa(idx)
	blocked := v.savedAttachmentHasPolicy(pane, attID, domainmail.OpenPolicyBlocked)
	meta := live(v, func() string {
		text := attachmentTypeLabel(att.Name()) + " · " + formatAttachmentMeta(att)
		switch {
		case att.Kind() != domainmail.AttachmentKindFile:
			text += " · Not downloadable"
		case att.IsTooLargeToDownload():
			text += " · Too large (25 MiB limit)"
		case blocked():
			text += " · " + attachmentOpenBlocked
		}
		return text
	})

	chip := ui.ButtonBase().Key(keyPrefix).
		Label("Preview "+att.Name()).
		OnClick(v.actIn(pane, func() { v.openViewer(pane, idx) })).
		Style(
			s.MaxWidth(theme.Length(attachmentChipMaxWidth)), s.MinWidth(0), s.Gap(theme.SpaceM-2), s.Align(s.Center),
			s.Padding(theme.SpaceS, theme.SpaceM, theme.SpaceS, theme.SpaceS),
			s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(attachmentChipRadius),
			s.Hover(s.Background(p.ListHover.Over(p.Muted))), s.Pressed(s.Background(p.Active.Over(p.Muted))),
			theme.QuickColors,
		).
		Children(func() {
			buildChipTile(keyPrefix+"-tile", attachmentTint(att))
			ui.Column().Key(keyPrefix + "-meta").Style(s.MinWidth(0)).Children(func() {
				ui.Text(att.Name()).Style(s.FontSize(theme.Label), s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(meta).Style(s.FontSize(theme.Caption), s.TextColor(p.TextSubtle), s.SingleLine(true))
			})
		})
	if att.Kind() == domainmail.AttachmentKindFile && !att.IsTooLargeToDownload() {
		chip.PopoverMenu(components.GlassMenu(v.followMenu(func(m *ui.Menu) { v.buildAttachmentMenu(pane, m, idx, att) })))
	}
}

// attachmentOpenBlocked is what a chip says of a saved file whose type is never
// opened from here.
const attachmentOpenBlocked = "Open blocked for safety"

// buildChipTile is the tinted square before a chip's name.
func buildChipTile(key string, tint previewTint) {
	ui.Box().Key(key).
		Style(
			s.Width(theme.Length(attachmentChipTile)), s.Height(theme.Length(attachmentChipTile)), s.NoShrink(true),
			s.Radius(theme.RadiusXS), s.Background(tint.soft), s.TextColor(tint.ink),
			s.Align(s.Center), s.Justify(s.Center),
		).
		Children(func() {
			ui.Icon(tint.icon).Style(s.FontSize(theme.Length(attachmentChipTile * 0.55)))
		})
}

// buildAttachmentMenu offers Preview only for a type the viewer draws, and
// Open… only when the saved file's open policy asks first, so a blocked type
// never offers it. Open… asks for confirmation.
func (v *View) buildAttachmentMenu(pane *readerPane, m *ui.Menu, idx int, att domainmail.Attachment) {
	filesReady := v.opts.AttachmentFiles != nil
	if attachmentPreviewKind(att) != domainmail.PreviewNone {
		components.MenuItem(m, components.MenuItemSpec{
			Label: "Preview", Icon: icons.Eye,
			OnClick: v.actIn(pane, func() { v.openViewer(pane, idx) }),
		})
		m.Separator()
	}
	components.MenuItem(m, components.MenuItemSpec{
		Label: "Save as…", Icon: icons.Download, Disabled: !filesReady || pane.detail.attachSaveActive,
		OnClick: v.actIn(pane, func() { v.startSaveAttachment(pane, att) }),
	})
	saved, isSaved := v.savedAttachment(pane, att.ID().Value())
	if !isSaved {
		return
	}
	if saved.policy == domainmail.OpenPolicyConfirm {
		components.MenuItem(m, components.MenuItemSpec{
			Label: "Open…", Icon: icons.PopOut, Disabled: !filesReady,
			OnClick: v.actIn(pane, func() { v.askOpenSavedAttachment(pane, saved) }),
		})
	}
	components.MenuItem(m, components.MenuItemSpec{
		Label: "Show in folder", Icon: icons.Folder, Disabled: !filesReady,
		OnClick: v.actIn(pane, func() { v.showSavedAttachmentInFolder(saved.path) }),
	})
}

func formatAttachmentMeta(att domainmail.Attachment) string {
	sizeText := formatOptionalByteSize(att.Size())
	if att.IsInline() {
		return sizeText + " · Inline"
	}
	return sizeText
}

func formatOptionalByteSize(size domainshared.Option[int64]) string {
	n, ok := size.Get()
	if !ok || n < 0 {
		return "Size unknown"
	}
	return formatByteSize(n)
}

func formatByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

func attachmentListErrorMessage(err error) string {
	switch {
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Sign-in is required before loading attachments."
	case errors.Is(err, appshared.ErrResourceLimitExceeded):
		return "This message has more attachments than can be listed at once."
	case errors.Is(err, appmail.ErrMessageChanged):
		return "This message is no longer available on the server."
	default:
		return "Attachments could not be loaded right now."
	}
}

func attachmentDownloadErrorMessage(err error) string {
	switch {
	case errors.Is(err, appmail.ErrAttachmentNotFound):
		return "This attachment is no longer available on the server."
	case errors.Is(err, appmail.ErrAttachmentNotDownloadable):
		return "This attachment type cannot be downloaded."
	case errors.Is(err, appmail.ErrAttachmentTooLarge):
		return "This attachment exceeds the 25 MiB download limit."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Sign-in is required before downloading attachments."
	default:
		return "The attachment could not be downloaded right now."
	}
}

func (v *View) failureNotice(pane *readerPane, id string, where func(readerFailure) bool) {
	v.notice(func() (components.InfoBarSpec, bool) {
		d := &pane.detail
		failure := d.failure
		spec := components.InfoBarSpec{
			ID:              id,
			Tone:            theme.ToneError,
			Message:         failure.message,
			Alert:           true,
			AccessibleLabel: failure.message,
		}
		if failure.signIn {
			spec.Icon = icons.ShieldWarning
		} else {
			spec.ActionLabel = "Dismiss"
			spec.OnAction = func() { d.failure = readerFailure{} }
		}
		return spec, failure.message != "" && where(failure)
	})
}
