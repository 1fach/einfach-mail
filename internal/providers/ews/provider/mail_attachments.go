package provider

import (
	"context"
	"encoding/base64"
	"fmt"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews"
	"einfach-mail/internal/providers/ews/wire"
)

const codeInvalidAttachmentID = "ErrorInvalidAttachmentId"

// ListMessageAttachments implements [appmail.MailProvider]. It reads item:Attachments
// via GetItem (ShapeIDOnly), skips IsContactPhoto entries, bounds the list at
// MaxListedAttachments, and sanitizes attachment names and content types.
func (p *Provider) ListMessageAttachments(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
) ([]domainmail.Attachment, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return nil, err
	}
	resp, err := ews.Call[wire.ItemResponse](ctx, session.ews, wire.GetItemAttachments{
		IDs: wire.ItemIDs{wire.ItemID{ID: messageID.Value()}},
	})
	if err != nil {
		return nil, mapMessageReadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return nil, mapMessageReadError(msgErr)
	}
	it, err := msg.Items.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	session.rememberItemID(it.ItemID)

	out := make([]domainmail.Attachment, 0, len(it.Attachments.Items))
	for _, raw := range it.Attachments.Items {
		if raw.IsContactPhoto {
			continue
		}
		if len(out) >= domainmail.MaxListedAttachments {
			return nil, appshared.ErrResourceLimitExceeded
		}
		attID, err := domainmail.NewAttachmentID(raw.AttachmentID.ID)
		if err != nil {
			return nil, appshared.ErrInvalidResponse
		}
		sizeOpt := domainshared.None[int64]()
		if sz, known := raw.Size.Get(); known {
			sizeOpt = domainshared.Some(sz)
		}
		att, err := domainmail.NewAttachment(
			attID,
			raw.Name,
			raw.ContentType,
			sizeOpt,
			mapEWSAttachmentKind(raw.XMLName.Local),
			raw.IsInline,
		)
		if err != nil {
			return nil, appshared.ErrInvalidResponse
		}
		out = append(out, att)
	}
	return out, nil
}

// DownloadMessageAttachment implements [appmail.MailProvider]. It calls GetAttachment,
// verifies FileAttachment kind and optional RootItemID ownership, and enforces
// MaxAttachmentDownloadBytes both before and after base64 decoding.
func (p *Provider) DownloadMessageAttachment(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	attachmentID domainmail.AttachmentID,
) ([]byte, error) {
	session, err := p.requireSession(folder.AccountID())
	if err != nil {
		return nil, err
	}
	resp, err := ews.Call[wire.AttachmentResponse](ctx, session.ews, wire.GetAttachment{
		IDs: []string{attachmentID.Value()},
	})
	if err != nil {
		return nil, mapAttachmentDownloadError(err)
	}
	msg, err := resp.Messages.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	if msgErr := msg.Err(); msgErr != nil {
		return nil, mapAttachmentDownloadError(msgErr)
	}
	att, err := msg.Attachments.Single()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	if att.XMLName.Local != "FileAttachment" {
		return nil, appmail.ErrAttachmentNotDownloadable
	}
	if att.AttachmentID.RootItemID != "" && att.AttachmentID.RootItemID != messageID.Value() {
		return nil, appshared.ErrInvalidResponse
	}
	maxEncoded := base64.StdEncoding.EncodedLen(int(domainmail.MaxAttachmentDownloadBytes))
	if nonWhitespaceLen(att.Content) > maxEncoded {
		return nil, appmail.ErrAttachmentTooLarge
	}
	decoded, err := att.Decode()
	if err != nil {
		return nil, appshared.ErrInvalidResponse
	}
	if int64(len(decoded)) > domainmail.MaxAttachmentDownloadBytes {
		return nil, appmail.ErrAttachmentTooLarge
	}
	return decoded, nil
}

func mapEWSAttachmentKind(localName string) domainmail.AttachmentKind {
	switch localName {
	case "FileAttachment":
		return domainmail.AttachmentKindFile
	case "ItemAttachment":
		return domainmail.AttachmentKindItem
	case "ReferenceAttachment":
		return domainmail.AttachmentKindReference
	default:
		return domainmail.AttachmentKindOther
	}
}

func mapAttachmentDownloadError(err error) error {
	if wire.HasCode(err, wire.CodeItemNotFound, codeInvalidAttachmentID) {
		return fmt.Errorf("%w: %w", appmail.ErrAttachmentNotFound, err)
	}
	return mapCommonError(err)
}

func nonWhitespaceLen(s string) int {
	n := 0
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		default:
			n++
		}
	}
	return n
}
