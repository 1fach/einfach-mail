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

// loadOpenedMessageAttachments fetches attachment metadata on demand when the opened
// message has HasAttachments() == Some(true). Results are guarded by openAttachGen.
func (v *View) loadOpenedMessageAttachments() {
	post := v.surfacePoster()
	if v.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	hasAtt, known := v.detail.opened.Message().Metadata().HasAttachments().Get()
	if !known || !hasAtt {
		return
	}
	folder := v.readerFolder()
	msgID := v.detail.opened.Message().ID()
	v.openAttachGen++
	gen := v.openAttachGen
	v.detail.attachState = attachLoading
	v.detail.attachments = nil
	v.detail.attachErr = ""

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		list, err := workflow.ListMessageAttachments(ctx, folder, msgID)
		post(func() {
			if gen != v.openAttachGen || v.detail.kind != detailOpened || v.detail.opened.Message().ID() != msgID {
				return
			}
			if err != nil {
				v.detail.attachState = attachFailed
				v.detail.attachErr = attachmentListErrorMessage(err)
				return
			}
			v.detail.attachState = attachLoaded
			v.detail.attachments = list
		})
	}()
}

func (v *View) startSaveAttachment(att domainmail.Attachment) {
	post := v.surfacePoster()
	if v.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil ||
		v.opts.AttachmentFiles == nil || v.detail.attachSaveActive {
		return
	}
	if att.Kind() != domainmail.AttachmentKindFile || att.IsTooLargeToDownload() {
		return
	}
	folder := v.readerFolder()
	msgID := v.detail.opened.Message().ID()
	gen := v.openAttachGen
	files := v.opts.AttachmentFiles
	workflow := v.workflow
	ctx := v.rootCtx

	v.detail.attachSaveActive = true
	v.detail.attachSignInMsg = ""
	v.detail.attachSaveID = att.ID().Value()

	go func() {
		// Pick destination first before downloading untrusted bytes.
		destPath, chosen, pickErr := files.ChooseSavePath(ctx, att.Name())
		if pickErr != nil {
			post(func() {
				if gen != v.openAttachGen {
					return
				}
				v.detail.attachSaveActive = false
				v.detail.attachSaveID = ""
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not choose a save location for the attachment."})
			})
			return
		}
		if !chosen || destPath == "" {
			post(func() {
				if gen != v.openAttachGen {
					return
				}
				v.detail.attachSaveActive = false
				v.detail.attachSaveID = ""
			})
			return
		}

		data, dlErr := workflow.DownloadMessageAttachment(ctx, folder, msgID, att)
		if dlErr != nil {
			post(func() {
				if gen != v.openAttachGen {
					return
				}
				v.detail.attachSaveActive = false
				v.detail.attachSaveID = ""
				if errors.Is(dlErr, appshared.ErrSignInRequired) {
					// Signing in again is the user's to do, so the notice stays.
					v.detail.attachSignInMsg = attachmentDownloadErrorMessage(dlErr)
					return
				}
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: attachmentDownloadErrorMessage(dlErr)})
			})
			return
		}

		rawBytes := data.Bytes()
		if writeErr := files.WriteAttachmentFile(ctx, destPath, rawBytes); writeErr != nil {
			post(func() {
				if gen != v.openAttachGen {
					return
				}
				v.detail.attachSaveActive = false
				v.detail.attachSaveID = ""
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not save the attachment file safely to the chosen location."})
			})
			return
		}

		// Both the server-provided name and the user-chosen destination name must
		// pass: renaming report.txt to report.sh at save time must not enable Open.
		policy := domainmail.OpenPolicyBlocked
		if domainmail.EvaluateAttachmentOpenPolicy(att.Name(), att.ContentType(), rawBytes) == domainmail.OpenPolicyConfirm &&
			domainmail.EvaluateAttachmentOpenPolicy(filepath.Base(destPath), "", rawBytes) == domainmail.OpenPolicyConfirm {
			policy = domainmail.OpenPolicyConfirm
		}
		post(func() {
			if gen != v.openAttachGen {
				return
			}
			v.detail.attachSaveActive = false
			v.detail.attachSaveID = ""
			if v.detail.savedAttachments == nil {
				v.detail.savedAttachments = make(map[string]savedAttachmentInfo)
			}
			v.detail.savedAttachments[att.ID().Value()] = savedAttachmentInfo{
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

func (v *View) askOpenSavedAttachment(saved savedAttachmentInfo) {
	// Never allow opening blocked attachments directly.
	if saved.policy != domainmail.OpenPolicyConfirm || saved.path == "" || v.opts.AttachmentFiles == nil {
		return
	}
	v.confirmOpenAttach = true
	v.confirmOpenAttachPath = saved.path
}

func (v *View) confirmOpenSavedAttachment() {
	post := v.surfacePoster()
	path := v.confirmOpenAttachPath
	v.confirmOpenAttachPath = ""
	if path == "" || v.opts.AttachmentFiles == nil {
		return
	}
	gen := v.openAttachGen
	files := v.opts.AttachmentFiles
	go func() {
		err := files.OpenSavedFile(path)
		if err != nil {
			post(func() {
				if gen != v.openAttachGen {
					return
				}
				v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: "Could not open the saved attachment with the system application."})
			})
		}
	}()
}

func (v *View) buildOpenAttachmentConfirmDialog() {
	if !v.confirmOpenAttach {
		return
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep v.confirmOpenAttach in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(

		&v.confirmOpenAttach,
		"Open saved attachment?",
		"Only open attachments from senders you trust. Opening a saved file launches an external application.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Open"},
	) {
	case 1:
		v.confirmOpenSavedAttachment()
	case 0:
		v.confirmOpenAttachPath = ""
	}
}

func (v *View) buildMessageAttachmentsStrip(p theme.Palette) {
	if v.detail.kind != detailOpened || v.detail.attachState == attachIdle {
		return
	}
	if v.detail.attachState == attachLoaded && len(v.detail.attachments) == 0 {
		return
	}

	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(p.Content) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-attachments-strip").
		Style(s.Padding(theme.SpaceS, theme.SpaceL), s.Gap(theme.SpaceXS), s.BorderColor(p.Divider), s.Background(p.Content), s.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch v.detail.attachState {
			case attachLoading:
				ui.Row().Key("mail-attachments-loading").Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Role(ui.RoleStatus).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Paperclip).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Loading attachments…").Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
				})
			case attachFailed:
				components.InfoBar(components.InfoBarSpec{
					ID:              "mail-attachments-error",
					Tone:            theme.ToneError,
					Message:         v.detail.attachErr,
					Alert:           true,
					AccessibleLabel: v.detail.attachErr,
					ActionLabel:     "Retry",
					OnAction:        v.loadOpenedMessageAttachments,
				})
			case attachLoaded:
				if v.detail.attachSignInMsg != "" {
					components.InfoBar(components.InfoBarSpec{
						ID:              "mail-attachments-signin",
						Tone:            theme.ToneError,
						Message:         v.detail.attachSignInMsg,
						Alert:           true,
						AccessibleLabel: v.detail.attachSignInMsg,
					})
				}
				ui.Row().Key("mail-attachments-heading").Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Paperclip).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Textf("Attachments (%d)", len(v.detail.attachments)).
						Style(s.FontSize(theme.Caption()), s.FontWeight(s.Bold), s.TextColor(p.TextMuted))
				})
				ui.ScrollView().Key("mail-attachments-list").Style(s.MaxHeight(180)).Children(func() {
					ui.Column().Style(s.Gap(theme.SpaceXS)).Children(func() {
						for i, att := range v.detail.attachments {
							v.buildAttachmentRow(i, att, p)
						}
					})
				})
			}
		})
}

func (v *View) buildAttachmentRow(idx int, att domainmail.Attachment, p theme.Palette) {
	attID := att.ID().Value()
	saved, isSaved := v.detail.savedAttachments[attID]
	savingThis := v.detail.attachSaveActive && v.detail.attachSaveID == attID
	keyPrefix := "mail-att-" + strconv.Itoa(idx)

	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	row := ui.Row().Key(keyPrefix).
		Style(s.Padding(theme.SpaceXS, theme.SpaceS), s.Gap(theme.SpaceS), s.Align(s.Center), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard), s.Wrap(true)).
		Children(func() {
			ui.Column().Key(keyPrefix+"-meta").Style(s.Grow(1), s.MinWidth(160), s.Gap(theme.SpaceXXS)).Children(func() {
				ui.Text(att.Name()).Style(s.FontSize(theme.Body()), s.SingleLine(true))
				meta := formatAttachmentMeta(att)
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(meta).Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted), s.SingleLine(true))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if isSaved && saved.policy == domainmail.OpenPolicyBlocked {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Direct open blocked for safety — use Show in folder.").
						Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
				}
			})

			switch {
			case att.Kind() != domainmail.AttachmentKindFile:
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Not downloadable").Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
			case att.IsTooLargeToDownload():
				// TODO(mygo 1.0): .TextColor(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Too large (25 MiB limit)").Style(s.FontSize(theme.Caption()), s.TextColor(p.Warning.Base))
			default:
				saveLabel := "Save…"
				if savingThis {
					saveLabel = "Saving…"
				}
				attCopy := att
				ui.Button(saveLabel).Key(keyPrefix + "-save").
					Disabled(v.opts.AttachmentFiles == nil || v.detail.attachSaveActive).
					OnClick(v.bind(func() { v.startSaveAttachment(attCopy) }))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if isSaved {
					savedCopy := saved
					ui.Button("Show in folder").Key(keyPrefix + "-reveal").
						Disabled(v.opts.AttachmentFiles == nil).
						OnClick(v.bind(func() { v.showSavedAttachmentInFolder(savedCopy.path) }))
					if savedCopy.policy == domainmail.OpenPolicyConfirm {
						ui.Button("Open…").Key(keyPrefix + "-open").
							Disabled(v.opts.AttachmentFiles == nil).
							OnClick(v.bind(func() { v.askOpenSavedAttachment(savedCopy) }))
					}
				}
			}
		})
	if att.Kind() == domainmail.AttachmentKindFile && !att.IsTooLargeToDownload() {
		row.PopoverMenu(func(m *ui.Menu) { v.buildAttachmentMenu(m, att, saved, isSaved) }, components.GlassMenuOptions())
	}
}

// buildAttachmentMenu fills the right-click menu of an attachment: Save as…,
// then Open… and Show in folder once the file is saved. Open… appears only when
// the saved file's open policy asks first, so a blocked type never offers it,
// and choosing it asks for confirmation like the button does.
func (v *View) buildAttachmentMenu(m *ui.Menu, att domainmail.Attachment, saved savedAttachmentInfo, isSaved bool) {
	filesReady := v.opts.AttachmentFiles != nil
	canSave := filesReady && !v.detail.attachSaveActive
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if m.Item("Save as…").Disabled(!canSave).Chosen() && canSave {
		v.startSaveAttachment(att)
	}
	if !isSaved {
		return
	}
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if saved.policy == domainmail.OpenPolicyConfirm && m.Item("Open…").Disabled(!filesReady).Chosen() && filesReady {
		v.askOpenSavedAttachment(saved)
	}
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if m.Item("Show in folder").Disabled(!filesReady).Chosen() && filesReady {
		v.showSavedAttachmentInFolder(saved.path)
	}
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
