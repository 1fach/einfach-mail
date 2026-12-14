package mail_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func newAttachmentWorkflowFixture(t *testing.T) (
	*appmail.MailWorkflow,
	*applicationtest.MailProvider,
	*applicationtest.MailCache,
	domainshared.AccountID,
	domainmail.FolderReference,
) {
	t.Helper()
	accountID := applicationtest.AccountID("acc-1")
	folder := applicationtest.FolderRef(accountID, "inbox")
	provider := applicationtest.NewMailProvider()
	cache := applicationtest.NewMailCache(accountID)
	reservations := appshared.NewReservationRegistry()
	recovery := appshared.NewAccountRecovery()
	wf := appmail.NewMailWorkflow(accountID, provider, cache, reservations, recovery)
	return wf, provider, cache, accountID, folder
}

func makeAttachment(t *testing.T, id, name, ct string, size domainshared.Option[int64], kind domainmail.AttachmentKind) domainmail.Attachment {
	t.Helper()
	attID, err := domainmail.NewAttachmentID(id)
	if err != nil {
		t.Fatalf("NewAttachmentID: %v", err)
	}
	att, err := domainmail.NewAttachment(attID, name, ct, size, kind, false)
	if err != nil {
		t.Fatalf("NewAttachment: %v", err)
	}
	return att
}

func TestListMessageAttachmentsBoundsAndAccountOwnership(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
	msgID := applicationtest.MessageID("msg-1")

	otherFolder := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
	if _, err := wf.ListMessageAttachments(ctx, otherFolder, msgID); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("wrong account err = %v, want ErrAccountMismatch", err)
	}
	if len(provider.Calls()) != 0 {
		t.Fatalf("provider called on account mismatch: %v", provider.Calls())
	}

	// Read-only account can still list attachments.
	provider.Capabilities = domainaccount.NewMailCapabilities()
	expected := makeAttachment(t, "att-1", "report.pdf", "application/pdf", domainshared.Some(int64(42)), domainmail.AttachmentKindFile)
	provider.AttachmentsByMessage = map[domainshared.MessageID][]domainmail.Attachment{
		msgID: {expected},
	}
	got, err := wf.ListMessageAttachments(ctx, folder, msgID)
	if err != nil || len(got) != 1 || got[0].ID() != expected.ID() {
		t.Fatalf("ListMessageAttachments = %v, %v", got, err)
	}

	// Over MaxListedAttachments is rejected with ErrResourceLimitExceeded.
	tooMany := make([]domainmail.Attachment, domainmail.MaxListedAttachments+1)
	for i := range tooMany {
		tooMany[i] = expected
	}
	provider.AttachmentsByMessage[msgID] = tooMany
	if _, err := wf.ListMessageAttachments(ctx, folder, msgID); !errors.Is(err, appshared.ErrResourceLimitExceeded) {
		t.Fatalf("over limit err = %v, want ErrResourceLimitExceeded", err)
	}
}

func TestDownloadMessageAttachmentValidationAndBounds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	wf, provider, _, _, folder := newAttachmentWorkflowFixture(t)
	msgID := applicationtest.MessageID("msg-1")

	// Read-only account can download file attachments.
	provider.Capabilities = domainaccount.NewMailCapabilities()
	fileAtt := makeAttachment(t, "att-1", "report.pdf", "application/pdf", domainshared.Some(int64(5)), domainmail.AttachmentKindFile)
	provider.AttachmentBytesByID = map[string][]byte{"att-1": []byte("%PDF-")}

	data, err := wf.DownloadMessageAttachment(ctx, folder, msgID, fileAtt)
	if err != nil || !bytes.Equal(data.Bytes(), []byte("%PDF-")) {
		t.Fatalf("DownloadMessageAttachment = %v, %v", data, err)
	}

	// Wrong account rejected before provider call.
	otherFolder := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
	if _, err := wf.DownloadMessageAttachment(ctx, otherFolder, msgID, fileAtt); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("wrong account err = %v, want ErrAccountMismatch", err)
	}

	// Non-file attachments refused before provider call.
	for _, kind := range []domainmail.AttachmentKind{domainmail.AttachmentKindItem, domainmail.AttachmentKindReference, domainmail.AttachmentKindOther} {
		nonFile := makeAttachment(t, "att-nonfile", "item", "application/octet-stream", domainshared.Some(int64(10)), kind)
		if _, err := wf.DownloadMessageAttachment(ctx, folder, msgID, nonFile); !errors.Is(err, appmail.ErrAttachmentNotDownloadable) {
			t.Fatalf("kind %v err = %v, want ErrAttachmentNotDownloadable", kind, err)
		}
	}

	// Known oversized or negative size refused before provider call.
	oversizedAtt := makeAttachment(t, "att-big", "big.pdf", "application/pdf", domainshared.Some(domainmail.MaxAttachmentDownloadBytes+1), domainmail.AttachmentKindFile)
	if _, err := wf.DownloadMessageAttachment(ctx, folder, msgID, oversizedAtt); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("known oversized err = %v, want ErrAttachmentTooLarge", err)
	}
	negSizeAtt := makeAttachment(t, "att-neg", "neg.pdf", "application/pdf", domainshared.Some(int64(-1)), domainmail.AttachmentKindFile)
	if _, err := wf.DownloadMessageAttachment(ctx, folder, msgID, negSizeAtt); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("negative size err = %v, want ErrAttachmentTooLarge", err)
	}

	// Provider returning more than MaxAttachmentDownloadBytes even when metadata size was unknown.
	unknownSizeAtt := makeAttachment(t, "att-unknown", "sneaky.pdf", "application/pdf", domainshared.None[int64](), domainmail.AttachmentKindFile)
	provider.DownloadAttachmentFn = func(domainmail.FolderReference, domainshared.MessageID, domainmail.AttachmentID) ([]byte, error) {
		return make([]byte, domainmail.MaxAttachmentDownloadBytes+1), nil
	}
	if _, err := wf.DownloadMessageAttachment(ctx, folder, msgID, unknownSizeAtt); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("payload over limit err = %v, want ErrAttachmentTooLarge", err)
	}
}

func TestSendMessageWithAttachmentsCapabilityAndMarkerSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	rec, _ := domainmail.ParseRecipient("bob@example.test")
	subj, _ := domainmail.ParseSubject("Files")
	att, err := domainmail.NewOutgoingAttachment("notes.txt", "text/plain", []byte("hello"))
	if err != nil {
		t.Fatalf("NewOutgoingAttachment: %v", err)
	}
	draftWithAtt, err := domainmail.NewDraft(rec, subj, "see attached").WithAttachments([]domainmail.OutgoingAttachment{att})
	if err != nil {
		t.Fatalf("WithAttachments: %v", err)
	}

	t.Run("missing SendAttachments capability refuses before staging marker", func(t *testing.T) {
		wf, provider, cache, _, _ := newAttachmentWorkflowFixture(t)
		provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)

		if _, err := wf.SendMessage(ctx, draftWithAtt, now); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMessage err = %v, want ErrUnsupportedOperation", err)
		}
		if _, found := cache.Pending(); found {
			t.Fatal("pending send marker was staged despite missing MailActionSendAttachments")
		}
		for _, call := range provider.Calls() {
			if call == "SendMail" {
				t.Fatal("SendMail dispatched without MailActionSendAttachments")
			}
		}
	})

	t.Run("with SendAttachments sends once and clears marker on accept", func(t *testing.T) {
		wf, provider, cache, _, _ := newAttachmentWorkflowFixture(t)
		outcome, err := wf.SendMessage(ctx, draftWithAtt, now)
		if err != nil || outcome.Kind != appmail.SendAccepted {
			t.Fatalf("SendMessage = %+v, %v", outcome, err)
		}
		if _, found := cache.Pending(); found {
			t.Fatal("pending send marker was not cleared after accept")
		}
		sent := provider.SentAttachments()
		if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0].Name() != "notes.txt" {
			t.Fatalf("unexpected sent attachments: %+v", sent)
		}
	})

	t.Run("pre-send upload error clears marker without retry", func(t *testing.T) {
		wf, provider, cache, _, _ := newAttachmentWorkflowFixture(t)
		provider.SendFn = func() error { return appmail.ErrAttachmentUploadFailed }
		_, err := wf.SendMessage(ctx, draftWithAtt, now)
		if !errors.Is(err, appmail.ErrAttachmentUploadFailed) {
			t.Fatalf("err = %v, want ErrAttachmentUploadFailed", err)
		}
		if _, found := cache.Pending(); found {
			t.Fatal("pending send marker remained after definite pre-send upload failure")
		}
	})

	t.Run("uncertain send retains marker without retry", func(t *testing.T) {
		wf, provider, cache, _, _ := newAttachmentWorkflowFixture(t)
		provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
		outcome, err := wf.SendMessage(ctx, draftWithAtt, now)
		if err != nil || outcome.Kind != appmail.SendOutcomeUnknown {
			t.Fatalf("SendMessage = %+v, %v", outcome, err)
		}
		if _, found := cache.Pending(); !found {
			t.Fatal("pending send marker was cleared despite ErrSendOutcomeUnknown")
		}
	})
}
