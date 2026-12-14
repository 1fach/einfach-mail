package router_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func connectRouterBackend(
	t *testing.T,
	kind appaccount.ProviderKind,
	accountID shared.AccountID,
	caps domainaccount.Capabilities,
) (*router.AccountProviderRouter, *fakeBackend) {
	t.Helper()
	backend := newFakeBackend(kind, accountID, caps)
	backend.savedID = shared.Some(accountID)
	var r *router.AccountProviderRouter
	if kind == appaccount.ProviderExchangeEws {
		r = router.NewAccountProviderRouter(nil, backend, false)
	} else {
		r = router.NewAccountProviderRouter(backend, nil, true)
	}
	if _, found, err := r.RestoreAccount(context.Background()); err != nil || !found {
		t.Fatalf("RestoreAccount = %v, %v", found, err)
	}
	return r, backend
}

func TestRouterReadOnlyAccountAllowsAttachmentListAndDownload(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("acc-ro")
	otherID := applicationtest.AccountID("acc-other")
	folder := applicationtest.FolderRef(accountID, "inbox")
	otherFolder := applicationtest.FolderRef(otherID, "inbox")
	msgID := applicationtest.MessageID("msg-1")
	attID := applicationtest.Must(domainmail.NewAttachmentID("att-1"))
	att := applicationtest.Must(domainmail.NewAttachment(attID, "doc.pdf", "application/pdf", shared.Some(int64(4)), domainmail.AttachmentKindFile, false))

	r, backend := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID, domainaccount.ReadOnlyMailCapabilities())
	backend.AttachmentsByMessage = map[shared.MessageID][]domainmail.Attachment{msgID: {att}}
	backend.AttachmentBytesByID = map[string][]byte{"att-1": []byte("%PDF")}

	list, err := r.ListMessageAttachments(ctx, folder, msgID)
	if err != nil || len(list) != 1 || list[0].ID() != attID {
		t.Fatalf("ListMessageAttachments = %v, %v", list, err)
	}
	raw, err := r.DownloadMessageAttachment(ctx, folder, msgID, attID)
	if err != nil || !bytes.Equal(raw, []byte("%PDF")) {
		t.Fatalf("DownloadMessageAttachment = %q, %v", raw, err)
	}

	// Wrong account rejected before dispatch.
	if _, err := r.ListMessageAttachments(ctx, otherFolder, msgID); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("ListMessageAttachments wrong account = %v, want ErrAccountMismatch", err)
	}
	if _, err := r.DownloadMessageAttachment(ctx, otherFolder, msgID, attID); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("DownloadMessageAttachment wrong account = %v, want ErrAccountMismatch", err)
	}
}

func TestRouterSendMailEnforcesSendAttachmentsCapability(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("acc-send")
	rec := applicationtest.Must(domainmail.ParseRecipient("dest@example.test"))
	alias := applicationtest.Must(domainmail.ParseRecipient("alias@example.test"))
	subj := applicationtest.Must(domainmail.ParseSubject("Report"))
	att := applicationtest.Must(domainmail.NewOutgoingAttachment("report.txt", "text/plain", []byte("hi")))
	plainDraft := domainmail.NewDraft(rec, subj, "body")
	attDraft := applicationtest.Must(plainDraft.WithAttachments([]domainmail.OutgoingAttachment{att}))
	aliasAttDraft := applicationtest.Must(plainDraft.WithFrom(alias).WithAttachments([]domainmail.OutgoingAttachment{att}))

	t.Run("send without SendAttachments blocks attachment draft but allows plain draft", func(t *testing.T) {
		caps := domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(domainaccount.MailActionSend), domainaccount.CalendarCapabilities{})
		r, backend := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID, caps)

		if err := r.SendMail(ctx, accountID, attDraft); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMail(attDraft) = %v, want ErrUnsupportedOperation", err)
		}
		if len(backend.SentAttachments()) != 0 {
			t.Fatal("backend dispatched SendMail without MailActionSendAttachments")
		}
		if err := r.SendMail(ctx, accountID, plainDraft); err != nil {
			t.Fatalf("SendMail(plainDraft) = %v", err)
		}
	})

	t.Run("SendAttachments without Send still blocks attachment draft", func(t *testing.T) {
		caps := domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(domainaccount.MailActionSendAttachments), domainaccount.CalendarCapabilities{})
		r, backend := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID, caps)

		if err := r.SendMail(ctx, accountID, attDraft); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMail(attDraft) = %v, want ErrUnsupportedOperation", err)
		}
		if len(backend.SentAttachments()) != 0 {
			t.Fatal("backend dispatched SendMail without MailActionSend")
		}
	})

	t.Run("alias attachment draft needs Send, SendFromAlias, and SendAttachments", func(t *testing.T) {
		capsNoAlias := domainaccount.NewCapabilities(
			domainaccount.NewMailCapabilities(domainaccount.MailActionSend, domainaccount.MailActionSendAttachments),
			domainaccount.CalendarCapabilities{},
		)
		r1, b1 := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID, capsNoAlias)
		if err := r1.SendMail(ctx, accountID, aliasAttDraft); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMail(aliasAttDraft) without alias cap = %v, want ErrUnsupportedOperation", err)
		}
		if len(b1.SentAttachments()) != 0 {
			t.Fatal("backend dispatched alias attachment send without MailActionSendFromAlias")
		}

		capsAll := domainaccount.NewCapabilities(
			domainaccount.NewMailCapabilities(domainaccount.MailActionSend, domainaccount.MailActionSendAttachments, domainaccount.MailActionSendFromAlias),
			domainaccount.CalendarCapabilities{},
		)
		r2, b2 := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID, capsAll)
		if err := r2.SendMail(ctx, accountID, aliasAttDraft); err != nil {
			t.Fatalf("SendMail(aliasAttDraft) with all caps = %v", err)
		}
		if len(b2.SentAttachments()) != 1 || len(b2.SentAttachments()[0]) != 1 {
			t.Fatalf("unexpected sent attachments: %+v", b2.SentAttachments())
		}
	})

	t.Run("backend capability drop blocks attachment draft", func(t *testing.T) {
		capsAll := domainaccount.NewCapabilities(
			domainaccount.NewMailCapabilities(domainaccount.MailActionSend, domainaccount.MailActionSendAttachments),
			domainaccount.CalendarCapabilities{},
		)
		r, backend := connectRouterBackend(t, appaccount.ProviderExchangeEws, accountID, capsAll)
		backend.MailProvider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSend)

		if err := r.SendMail(ctx, accountID, attDraft); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMail(attDraft) after backend cap drop = %v, want ErrUnsupportedOperation", err)
		}
	})
}
