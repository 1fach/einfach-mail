package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListMessageAttachments reads on demand and persists nothing.
func (w *MailWorkflow) ListMessageAttachments(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) ([]domainmail.Attachment, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return nil, err
	}
	list, err := w.provider.ListMessageAttachments(ctx, folder, messageID)
	if err != nil {
		return nil, fmt.Errorf("list message attachments: %w", err)
	}
	if len(list) > domainmail.MaxListedAttachments {
		return nil, appshared.ErrResourceLimitExceeded
	}
	return list, nil
}

// ReserveAttachmentExport keeps the app running from download through the
// caller's local save. Preview downloads do not need this reservation.
func (w *MailWorkflow) ReserveAttachmentExport() (*appshared.Reservation, error) {
	return w.reservations.ReserveLocalWrite()
}

// DownloadMessageAttachment returns untrusted bytes and does not cache them.
func (w *MailWorkflow) DownloadMessageAttachment(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	attachment domainmail.Attachment,
) (domainmail.AttachmentData, error) {
	if err := w.ensureFolderAccount(folder); err != nil {
		return domainmail.AttachmentData{}, err
	}
	if attachment.ID().IsZero() {
		return domainmail.AttachmentData{}, appshared.ErrInvalidResponse
	}
	if attachment.Kind() != domainmail.AttachmentKindFile {
		return domainmail.AttachmentData{}, ErrAttachmentNotDownloadable
	}
	if size, known := attachment.Size().Get(); known {
		if size < 0 || size > domainmail.MaxAttachmentDownloadBytes {
			return domainmail.AttachmentData{}, ErrAttachmentTooLarge
		}
	}
	raw, err := w.provider.DownloadMessageAttachment(ctx, folder, messageID, attachment.ID())
	if err != nil {
		return domainmail.AttachmentData{}, fmt.Errorf("download message attachment: %w", err)
	}
	data, err := domainmail.NewAttachmentData(attachment, raw)
	if err != nil {
		if errors.Is(err, domainmail.ErrAttachmentTooLarge) {
			return domainmail.AttachmentData{}, ErrAttachmentTooLarge
		}
		return domainmail.AttachmentData{}, appshared.ErrInvalidResponse
	}
	return data, nil
}

// AttachmentPreview is an attachment's checked bytes for the in-app viewer. It
// lives in memory only and is never cached or written to disk.
type AttachmentPreview struct {
	kind domainmail.AttachmentPreviewKind
	data []byte
}

const redactedAttachmentPreview = "AttachmentPreview(" + domainshared.Redacted + ")"

func (p AttachmentPreview) Kind() domainmail.AttachmentPreviewKind { return p.kind }

// Bytes is the preview's own copy. Callers read it and never change it.
func (p AttachmentPreview) Bytes() []byte { return p.data }

func (AttachmentPreview) String() string   { return redactedAttachmentPreview }
func (AttachmentPreview) GoString() string { return redactedAttachmentPreview }
func (AttachmentPreview) Format(state fmt.State, _ rune) {
	domainshared.WriteFormatted(state, redactedAttachmentPreview)
}

// LoadAttachmentPreview fetches an attachment for the viewer. It refuses a
// type the app does not preview, or a declared size over the kind's cap,
// before any provider call, and returns no bytes unless they match the kind.
func (w *MailWorkflow) LoadAttachmentPreview(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	attachment domainmail.Attachment,
) (AttachmentPreview, error) {
	kind := domainmail.PreviewKindFor(attachment.Name(), attachment.ContentType())
	if kind == domainmail.PreviewNone {
		return AttachmentPreview{}, ErrAttachmentNotPreviewable
	}
	if size, known := attachment.Size().Get(); known && size > kind.MaxBytes() {
		return AttachmentPreview{}, domainmail.ErrAttachmentPreviewTooLarge
	}
	downloaded, err := w.DownloadMessageAttachment(ctx, folder, messageID, attachment)
	if err != nil {
		return AttachmentPreview{}, err
	}
	data := downloaded.Bytes()
	if err := domainmail.ClassifyAttachmentPreview(kind, data); err != nil {
		return AttachmentPreview{}, err
	}
	return AttachmentPreview{kind: kind, data: data}, nil
}
