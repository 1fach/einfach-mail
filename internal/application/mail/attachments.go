package mail

import (
	"context"
	"errors"
	"fmt"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListMessageAttachments reads attachment metadata for messageID on demand.
// It performs no write and persists nothing in the local cache.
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

// DownloadMessageAttachment downloads untrusted bytes for one file attachment
// on demand, enforcing file kind and MaxAttachmentDownloadBytes without caching.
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
