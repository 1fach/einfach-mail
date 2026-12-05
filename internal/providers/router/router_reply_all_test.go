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
