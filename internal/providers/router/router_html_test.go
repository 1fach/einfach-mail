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

func TestRouterHTMLSendsNeedSendHTML(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("acc-html")
	folderID, _ := domainshared.NewFolderID("inbox")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), applicationtest.MessageID("m1"))
	to := applicationtest.Must(domainmail.ParseRecipient("dest@example.test"))
	subject := applicationtest.Must(domainmail.ParseSubject("Hello"))
	replyAllTo := applicationtest.Must(domainmail.NewReplyAllRecipients([]domainmail.Recipient{to}, nil))
	forwardTo := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{to}))
	html := applicationtest.Must(domainmail.NewHTMLOutgoingBody("<p>hi</p>", "hi"))

	type send struct {
		method string
		run    func(r *router.AccountProviderRouter, rich bool) error
	}
	forwardSubmission := func(rich bool) domainmail.ForwardSubmission {
		draft := domainmail.NewForwardDraft(source, forwardTo, domainmail.NewPlainTextBody("note"))
		if rich {
			draft = draft.WithOutgoingBody(html)
		}
		return draft.Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src")))
	}
	sends := []send{
		{"SendMail", func(r *router.AccountProviderRouter, rich bool) error {
			draft := domainmail.NewDraft(to, subject, "body")
			if rich {
				draft = draft.WithOutgoingBody(html)
			}
			return r.SendMail(ctx, accountID, draft)
		}},
		{"ReplyToMessage", func(r *router.AccountProviderRouter, rich bool) error {
			draft := domainmail.NewReplyDraft(source, "body")
			if rich {
				draft = draft.WithOutgoingBody(html)
			}
			return r.ReplyToMessage(ctx, accountID, draft)
		}},
		{"CreateReplyAllDraft", func(r *router.AccountProviderRouter, rich bool) error {
			draft := domainmail.NewReplyAllDraft(source, replyAllTo, domainmail.NewPlainTextBody("body"))
			if rich {
				draft = draft.WithOutgoingBody(html)
			}
			_, err := r.CreateReplyAllDraft(ctx, accountID, draft)
			return err
		}},
		{"CreateForwardDraft", func(r *router.AccountProviderRouter, rich bool) error {
			_, err := r.CreateForwardDraft(ctx, accountID, forwardSubmission(rich))
			return err
		}},
	}
	sendActions := domainaccount.NewMailCapabilities(
		domainaccount.MailActionSend, domainaccount.MailActionReply,
		domainaccount.MailActionReplyAll, domainaccount.MailActionForward,
	)
	withHTML := domainaccount.NewMailCapabilities(
		domainaccount.MailActionSend, domainaccount.MailActionReply,
		domainaccount.MailActionReplyAll, domainaccount.MailActionForward, domainaccount.MailActionSendHTML,
	)

	for _, s := range sends {
		t.Run(s.method, func(t *testing.T) {
			t.Parallel()
			noHTML, noHTMLBackend := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID,
				domainaccount.NewCapabilities(sendActions, domainaccount.CalendarCapabilities{}))
			if err := s.run(noHTML, true); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("HTML without SendHTML = %v, want ErrUnsupportedOperation", err)
			}
			if noHTMLBackend.MailProvider.Count(s.method) != 0 {
				t.Fatal("the backend received an HTML body without SendHTML")
			}
			if err := s.run(noHTML, false); err != nil {
				t.Fatalf("plain text without SendHTML = %v", err)
			}
			if noHTMLBackend.MailProvider.Count(s.method) != 1 {
				t.Fatal("a plain-text send was not dispatched without SendHTML")
			}

			full, fullBackend := connectRouterBackend(t, appaccount.ProviderMicrosoftGraph, accountID,
				domainaccount.NewCapabilities(withHTML, domainaccount.CalendarCapabilities{}))
			if err := s.run(full, true); err != nil {
				t.Fatalf("HTML with SendHTML = %v", err)
			}
			if fullBackend.MailProvider.Count(s.method) != 1 {
				t.Fatal("an HTML send was not dispatched with SendHTML")
			}
			bodies := fullBackend.MailProvider.SentOutgoingBodies()
			if len(bodies) != 1 || !bodies[0].IsHTML() {
				t.Fatalf("backend bodies = %v, want one HTML body", bodies)
			}
		})
	}

	t.Run("backend capability drop blocks HTML", func(t *testing.T) {
		t.Parallel()
		r, backend := connectRouterBackend(t, appaccount.ProviderExchangeEws, accountID,
			domainaccount.NewCapabilities(withHTML, domainaccount.CalendarCapabilities{}))
		backend.MailProvider.Capabilities = sendActions
		if err := sends[0].run(r, true); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SendMail after backend cap drop = %v, want ErrUnsupportedOperation", err)
		}
	})
}
