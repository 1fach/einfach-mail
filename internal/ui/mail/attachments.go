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
	pane.detail.attachSignInMsg = ""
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
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not choose a save location for the attachment."})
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

		data, dlErr := workflow.DownloadMessageAttachment(ctx, folder, msgID, att)
		if dlErr != nil {
			v.postFor(pane, func() {
				if gen != pane.openAttachGen {
					return
				}
				pane.detail.attachSaveActive = false
				pane.detail.attachSaveID = ""
				if errors.Is(dlErr, appshared.ErrSignInRequired) {
					// Signing in again is the user's to do, so the notice stays.
					pane.detail.attachSignInMsg = attachmentDownloadErrorMessage(dlErr)
					return
				}
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: attachmentDownloadErrorMessage(dlErr)})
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
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not save the attachment file safely to the chosen location."})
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
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not open the saved attachment with the system application."})
			})
		}
	}()
}

func (v *View) buildOpenAttachmentConfirmDialog(pane *readerPane) {
	v.alert(
		func() bool { return pane.confirmOpenAttach },
		func() { pane.confirmOpenAttach, pane.confirmOpenAttachPath = false, "" },
		components.Fixed("Open saved attachment?"),
		components.Fixed("Only open attachments from senders you trust. Opening a saved file launches an external application."),
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Open", OnClick: v.actIn(pane, func() {
			pane.confirmOpenAttach = false
			v.confirmOpenSavedAttachment(pane)
		})},
	)
}

func (v *View) attachmentsStripVisible(pane *readerPane) bool {
	if pane.detail.kind != detailOpened || pane.detail.attachState == attachIdle {
		return false
	}
	return pane.detail.attachState != attachLoaded || len(pane.detail.attachments) > 0
}

func (v *View) buildMessageAttachmentsStrip(pane *readerPane) {
	p := theme.Of()
	v.show(func() bool { return v.attachmentsStripVisible(pane) }, func() {
		ui.Column().Key("mail-attachments-strip").
			Style(s.Padding(theme.SpaceS, theme.SpaceL), s.Gap(theme.SpaceXS), s.BorderColor(p.Divider), s.Background(p.Content), s.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				switchOn(v, func() attachmentListState { return pane.detail.attachState }, func(state attachmentListState) { v.buildAttachmentsState(pane, state) })
			})
	})
}

func (v *View) buildAttachmentsState(pane *readerPane, state attachmentListState) {
	p := theme.Of()
	caption := s.Of(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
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
		// The viewer's overlay covers this list, so it shows the notice itself.
		v.signInNotice(pane, "mail-attachments-signin", func() bool {
			return !pane.viewer.open() || pane.viewer.window != nil
		})
		attachments := pane.detail.attachments
		ui.Row().Key("mail-attachments-heading").Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(func() {
			ui.Icon(icons.Paperclip).Style(caption)
			ui.Text(fmt.Sprintf("Attachments (%d)", len(attachments))).Style(caption, s.FontWeight(s.Bold))
		})
		ui.ScrollView().Key("mail-attachments-list").Role(ui.RoleRegion).Label("Attachments").Style(s.MaxHeight(180)).Children(func() {
			ui.Column().Style(s.Gap(theme.SpaceXS)).Children(func() {
				for i, att := range attachments {
					v.buildAttachmentRow(pane, i, att)
				}
			})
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

func (v *View) buildAttachmentRow(pane *readerPane, idx int, att domainmail.Attachment) {
	p := theme.Of()
	attID := att.ID().Value()
	keyPrefix := "mail-att-" + strconv.Itoa(idx)
	caption := s.Of(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))

	row := ui.Row().Key(keyPrefix).
		Style(s.Padding(theme.SpaceXS, theme.SpaceS), s.Gap(theme.SpaceS), s.Align(s.Center), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard), s.Wrap(true)).
		Children(func() {
			// The tile and the name open the viewer, which shows a card for a
			// file it does not preview.
			ui.ButtonBase().Key(keyPrefix+"-preview").
				Label("Preview "+att.Name()).
				Style(s.Grow(1), s.MinWidth(160), s.Gap(theme.SpaceS), s.Align(s.Center), s.Padding(0), s.Background(s.Transparent), s.Radius(theme.RadiusControl)).
				OnClick(v.actIn(pane, func() { v.openViewer(pane, idx) })).
				Children(func() {
					buildTintTile(keyPrefix+"-tile", attachmentTint(att), viewerTileSize)
					ui.Column().Key(keyPrefix+"-meta").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
						ui.Text(att.Name()).Style(s.FontSize(theme.Body), s.SingleLine(true))
						ui.Text(formatAttachmentMeta(att)).Style(caption, s.SingleLine(true))
						v.show(v.savedAttachmentHasPolicy(pane, attID, domainmail.OpenPolicyBlocked), func() {
							ui.Text("Direct open blocked for safety — use Show in folder.").Style(caption)
						})
					})
				})

			switch {
			case att.Kind() != domainmail.AttachmentKindFile:
				ui.Text("Not downloadable").Style(caption)
			case att.IsTooLargeToDownload():
				ui.Text("Too large (25 MiB limit)").Style(s.FontSize(theme.Caption), s.TextColor(p.Warning.Base))
			default:
				v.buildAttachmentActions(pane, keyPrefix, att)
			}
		})
	if att.Kind() == domainmail.AttachmentKindFile && !att.IsTooLargeToDownload() {
		row.PopoverMenu(components.GlassMenu(v.followMenu(func(m *ui.Menu) { v.buildAttachmentMenu(pane, m, idx, att) })))
	}
}

func (v *View) buildAttachmentActions(pane *readerPane, keyPrefix string, att domainmail.Attachment) {
	attID := att.ID().Value()
	noFiles := v.opts.AttachmentFiles == nil
	saved := func(use func(savedAttachmentInfo)) func() {
		return v.actIn(pane, func() {
			if info, ok := v.savedAttachment(pane, attID); ok {
				use(info)
			}
		})
	}
	ui.Button(live(v, func() string {
		return pendingLabel(pane.detail.attachSaveActive && pane.detail.attachSaveID == attID, "Saving…", "Save…")
	})).Key(keyPrefix + "-save").
		Disabled(live(v, func() bool { return noFiles || pane.detail.attachSaveActive })).
		OnClick(v.actIn(pane, func() { v.startSaveAttachment(pane, att) }))
	v.show(func() bool { _, ok := v.savedAttachment(pane, attID); return ok }, func() {
		ui.Button("Show in folder").Key(keyPrefix + "-reveal").
			Disabled(noFiles).
			OnClick(saved(func(info savedAttachmentInfo) { v.showSavedAttachmentInFolder(info.path) }))
	})
	v.show(v.savedAttachmentHasPolicy(pane, attID, domainmail.OpenPolicyConfirm), func() {
		ui.Button("Open…").Key(keyPrefix + "-open").
			Disabled(noFiles).
			OnClick(saved(func(info savedAttachmentInfo) { v.askOpenSavedAttachment(pane, info) }))
	})
}

// buildAttachmentMenu offers Preview only for a type the viewer draws, and
// Open… only when the saved file's open policy asks first, so a blocked type
// never offers it. Open… asks for confirmation, as the button does.
func (v *View) buildAttachmentMenu(pane *readerPane, m *ui.Menu, idx int, att domainmail.Attachment) {
	filesReady := v.opts.AttachmentFiles != nil
	if attachmentPreviewKind(att) != domainmail.PreviewNone {
		m.Item("Preview").OnClick(v.actIn(pane, func() { v.openViewer(pane, idx) }))
		m.Separator()
	}
	m.Item("Save as…").
		Disabled(!filesReady || pane.detail.attachSaveActive).
		OnClick(v.actIn(pane, func() { v.startSaveAttachment(pane, att) }))
	saved, isSaved := v.savedAttachment(pane, att.ID().Value())
	if !isSaved {
		return
	}
	if saved.policy == domainmail.OpenPolicyConfirm {
		m.Item("Open…").Disabled(!filesReady).OnClick(v.actIn(pane, func() { v.askOpenSavedAttachment(pane, saved) }))
	}
	m.Item("Show in folder").Disabled(!filesReady).OnClick(v.actIn(pane, func() { v.showSavedAttachmentInFolder(saved.path) }))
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

// signInNotice shows the sign-in notice of a refused save while where also
// holds.
func (v *View) signInNotice(pane *readerPane, id string, where func() bool) {
	v.notice(func() (components.InfoBarSpec, bool) {
		return components.InfoBarSpec{
			ID:              id,
			Tone:            theme.ToneError,
			Message:         pane.detail.attachSignInMsg,
			Alert:           true,
			AccessibleLabel: pane.detail.attachSignInMsg,
		}, pane.detail.attachSignInMsg != "" && where()
	})
}
