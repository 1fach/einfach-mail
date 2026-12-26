package router_test

import (
	"context"
	"errors"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func TestRouter_ReplyContextAndDraftRecipientsFollowTheirCapabilities(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("ctx-acct")
	folderID, _ := domainshared.NewFolderID("inbox")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), applicationtest.MessageID("m1"))
	recipient, _ := domainmail.ParseRecipient("a@example.test")
	recipients, _ := domainmail.NewReplyAllRecipients([]domainmail.Recipient{recipient}, nil)
	draftID := applicationtest.MessageID("draft")

	tests := []struct {
		name         string
		actions      []domainaccount.MailAction
		wantContext  bool
		wantSetDraft bool
	}{
		{"read-only", nil, false, false},
		{"reply all", []domainaccount.MailAction{domainaccount.MailActionReplyAll}, true, true},
		{"forward", []domainaccount.MailAction{domainaccount.MailActionForward}, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			caps := domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(tc.actions...), domainaccount.FullCalendarCapabilities())
			backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, caps)
			r := router.NewAccountProviderRouter(backend, nil, true)
			if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
				t.Fatalf("ConnectAccount: %v", err)
			}
			_, ctxErr := r.ReadReplyContext(context.Background(), accountID, source)
			setErr := r.SetReplyAllDraftRecipients(context.Background(), accountID, draftID, recipients)
			for _, c := range []struct {
				name    string
				err     error
				allowed bool
			}{
				{"ReadReplyContext", ctxErr, tc.wantContext},
				{"SetReplyAllDraftRecipients", setErr, tc.wantSetDraft},
			} {
				if c.allowed {
					if c.err != nil || backend.MailProvider.Count(c.name) != 1 {
						t.Errorf("%s err=%v calls=%d, want dispatched once", c.name, c.err, backend.MailProvider.Count(c.name))
					}
					continue
				}
				if !errors.Is(c.err, appshared.ErrUnsupportedOperation) || backend.MailProvider.Count(c.name) != 0 {
					t.Errorf("%s err=%v calls=%d, want refused before dispatch", c.name, c.err, backend.MailProvider.Count(c.name))
				}
			}
		})
	}
}

func TestRouter_ReplyKindsCarryFilesOnlyWithSendAttachments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("files-acct")
	folderID, _ := domainshared.NewFolderID("inbox")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), applicationtest.MessageID("m1"))
	recipient, _ := domainmail.ParseRecipient("a@example.test")
	reply := applicationtest.Must(domainmail.NewReplyDraft(source, "hi").WithAttachments(
		[]domainmail.OutgoingAttachment{applicationtest.Must(domainmail.NewOutgoingAttachment("a.txt", "text/plain", []byte("x")))}))
	files := reply.Attachments()
	recipients, _ := domainmail.NewReplyAllRecipients([]domainmail.Recipient{recipient}, nil)
	replyAll := applicationtest.Must(domainmail.NewReplyAllDraft(source, recipients, domainmail.NewPlainTextBody("hi")).WithAttachments(files))
	forwardRecipients, _ := domainmail.NewRecipients([]domainmail.Recipient{recipient})
	forward := applicationtest.Must(domainmail.NewForwardDraft(source, forwardRecipients, domainmail.NewPlainTextBody("hi")).WithAttachments(files)).
		Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("original")))
	draftID := applicationtest.MessageID("draft")

	dispatch := map[string]func(*router.AccountProviderRouter) error{
		"ReplyToMessage": func(r *router.AccountProviderRouter) error { return r.ReplyToMessage(ctx, accountID, reply) },
		"CreateReplyAllDraft": func(r *router.AccountProviderRouter) error {
			_, err := r.CreateReplyAllDraft(ctx, accountID, replyAll)
			return err
		},
		"CreateForwardDraft": func(r *router.AccountProviderRouter) error {
			_, err := r.CreateForwardDraft(ctx, accountID, forward)
			return err
		},
		"AttachFilesToDraft": func(r *router.AccountProviderRouter) error {
			return r.AttachFilesToDraft(ctx, accountID, draftID, files)
		},
	}
	kinds := map[string]domainaccount.MailAction{
		"ReplyToMessage":      domainaccount.MailActionReply,
		"CreateReplyAllDraft": domainaccount.MailActionReplyAll,
		"CreateForwardDraft":  domainaccount.MailActionForward,
		"AttachFilesToDraft":  domainaccount.MailActionReplyAll,
	}
	for name, call := range dispatch {
		for _, withFiles := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				actions := []domainaccount.MailAction{kinds[name]}
				if withFiles {
					actions = append(actions, domainaccount.MailActionSendAttachments)
				}
				caps := domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(actions...), domainaccount.FullCalendarCapabilities())
				backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID, caps)
				r := router.NewAccountProviderRouter(backend, nil, true)
				if _, err := r.ConnectAccount(ctx, appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
					t.Fatalf("ConnectAccount: %v", err)
				}
				err := call(r)
				if withFiles {
					if err != nil || backend.MailProvider.Count(name) != 1 {
						t.Errorf("with SendAttachments: err=%v calls=%d, want dispatched once", err, backend.MailProvider.Count(name))
					}
					return
				}
				if !errors.Is(err, appshared.ErrUnsupportedOperation) || backend.MailProvider.Count(name) != 0 {
					t.Errorf("without SendAttachments: err=%v calls=%d, want refused before dispatch", err, backend.MailProvider.Count(name))
				}
			})
		}
	}
}
