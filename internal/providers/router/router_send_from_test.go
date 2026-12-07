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
	"einfach-mail/internal/providers/router"
)

func TestRouter_AliasSendsNeedTheAliasCapabilityBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("alias-acct")
	source := domainmail.NewReplySource(applicationtest.FolderRef(accountID, "inbox"), applicationtest.MessageID("m1"))
	alias := applicationtest.Must(domainmail.ParseRecipient("billing@example.test"))
	to := applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))
	subject := applicationtest.Must(domainmail.ParseSubject("Hello"))
	forwardTo := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{to}))
	replyAllTo := applicationtest.Must(domainmail.NewReplyAllRecipients([]domainmail.Recipient{to}, nil))
	sourceText := domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("original"))

	sends := map[string]func(r *router.AccountProviderRouter, withFrom bool) error{
		"SendMail": func(r *router.AccountProviderRouter, withFrom bool) error {
			draft := domainmail.NewDraft(to, subject, "body")
			if withFrom {
				draft = draft.WithFrom(alias)
			}
			return r.SendMail(context.Background(), accountID, draft)
		},
		"ReplyToMessage": func(r *router.AccountProviderRouter, withFrom bool) error {
			draft := domainmail.NewReplyDraft(source, "body")
			if withFrom {
				draft = draft.WithFrom(alias)
			}
			return r.ReplyToMessage(context.Background(), accountID, draft)
		},
		"CreateReplyAllDraft": func(r *router.AccountProviderRouter, withFrom bool) error {
			draft := domainmail.NewReplyAllDraft(source, replyAllTo, domainmail.NewPlainTextBody("body"))
			if withFrom {
				draft = draft.WithFrom(alias)
			}
			_, err := r.CreateReplyAllDraft(context.Background(), accountID, draft)
			return err
		},
		"CreateForwardDraft": func(r *router.AccountProviderRouter, withFrom bool) error {
			draft := domainmail.NewForwardDraft(source, forwardTo, domainmail.NewPlainTextBody("fyi"))
			if withFrom {
				draft = draft.WithFrom(alias)
			}
			_, err := r.CreateForwardDraft(context.Background(), accountID, draft.Compose(sourceText))
			return err
		},
	}
	sendActions := []domainaccount.MailAction{
		domainaccount.MailActionSend, domainaccount.MailActionReply, domainaccount.MailActionReplyAll, domainaccount.MailActionForward,
	}

	for name, send := range sends {
		for label, tc := range map[string]struct {
			actions  []domainaccount.MailAction
			withFrom bool
			wantErr  error
			wantSent int
		}{
			"primary address without alias support": {actions: sendActions, wantSent: 1},
			"alias without alias support":           {actions: sendActions, withFrom: true, wantErr: appshared.ErrUnsupportedOperation},
			"alias capability alone is not sending": {actions: []domainaccount.MailAction{domainaccount.MailActionSendFromAlias}, withFrom: true, wantErr: appshared.ErrUnsupportedOperation},
			"alias with alias support":              {actions: append([]domainaccount.MailAction{domainaccount.MailActionSendFromAlias}, sendActions...), withFrom: true, wantSent: 1},
		} {
			t.Run(name+"/"+label, func(t *testing.T) {
				t.Parallel()
				backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
					domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(tc.actions...), domainaccount.ViewOnlyCalendarCapabilities()))
				r := router.NewAccountProviderRouter(backend, nil, true)
				if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
					t.Fatalf("ConnectAccount: %v", err)
				}
				if err := send(r, tc.withFrom); !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
					t.Fatalf("%s error = %v, want %v", name, err, tc.wantErr)
				}
				if got := backend.MailProvider.Count(name); got != tc.wantSent {
					t.Fatalf("backend saw %d %s calls, want %d", got, name, tc.wantSent)
				}
			})
		}
	}
}

func TestRouter_VerifiedSendersNeedTheAliasCapability(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("alias-acct")
	for label, tc := range map[string]struct {
		caps     domainaccount.MailCapabilities
		wantErr  error
		wantSent int
	}{
		"sending is not alias sending": {caps: domainaccount.NewMailCapabilities(domainaccount.MailActionSend), wantErr: appshared.ErrUnsupportedOperation},
		"alias declared":               {caps: domainaccount.NewMailCapabilities(domainaccount.MailActionSendFromAlias), wantSent: 1},
	} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
				domainaccount.NewCapabilities(tc.caps, domainaccount.ViewOnlyCalendarCapabilities()))
			r := router.NewAccountProviderRouter(backend, nil, true)
			if _, err := r.ConnectAccount(context.Background(), appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
				t.Fatalf("ConnectAccount: %v", err)
			}
			if _, err := r.VerifiedSenders(context.Background(), accountID); !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("VerifiedSenders error = %v, want %v", err, tc.wantErr)
			}
			if got := backend.MailProvider.Count("VerifiedSenders"); got != tc.wantSent {
				t.Fatalf("backend saw %d lookups, want %d", got, tc.wantSent)
			}
		})
	}
}
