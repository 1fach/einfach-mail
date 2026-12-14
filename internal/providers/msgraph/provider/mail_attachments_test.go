package provider_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

func TestProvider_AttachmentsListDownloadAndSend(t *testing.T) {
	t.Parallel()

	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"value":[{"@odata.type":"#microsoft.graph.fileAttachment","id":"att-1","name":"notes.txt","contentType":"text/plain","size":5,"isInline":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments/att-1/$value":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1/attachments/missing/$value":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tmp-1"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/tmp-1/attachments":
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		case r.Method == http.MethodDelete && r.URL.Path == "/v1.0/me/messages/tmp-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionSendAttachments) {
		t.Fatalf("MailCapabilities = %v, %v; want SendAttachments supported", caps, err)
	}

	folderID, _ := shared.NewFolderID("inbox")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID, _ := shared.NewMessageID("msg-1")

	list, err := p.ListMessageAttachments(context.Background(), folder, msgID)
	if err != nil || len(list) != 1 || list[0].Name() != "notes.txt" {
		t.Fatalf("ListMessageAttachments = %v, %v", list, err)
	}

	attID, _ := domainmail.NewAttachmentID("att-1")
	raw, err := p.DownloadMessageAttachment(context.Background(), folder, msgID, attID)
	if err != nil || string(raw) != "hello" {
		t.Fatalf("DownloadMessageAttachment = %q, %v", raw, err)
	}

	missingID, _ := domainmail.NewAttachmentID("missing")
	if _, err := p.DownloadMessageAttachment(context.Background(), folder, msgID, missingID); !errors.Is(err, appmail.ErrAttachmentNotFound) {
		t.Fatalf("missing attachment err = %v, want ErrAttachmentNotFound", err)
	}

	// Send with attachment where POST /attachments returns 413 -> maps to ErrAttachmentTooLarge.
	rec, _ := domainmail.ParseRecipient("dest@example.test")
	subj, _ := domainmail.ParseSubject("Files")
	out, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
	draft, _ := domainmail.NewDraft(rec, subj, "body").WithAttachments([]domainmail.OutgoingAttachment{out})
	if err := p.SendMail(context.Background(), accountID, draft); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("SendMail 413 err = %v, want ErrAttachmentTooLarge", err)
	}
}
