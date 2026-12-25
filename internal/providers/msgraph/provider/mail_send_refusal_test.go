package provider_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// TestProvider_SendRefusalMeansTheSameInEveryPath checks that a 403 is told apart by its Graph
// error code in each way a message is submitted, and that each request is made once.
func TestProvider_SendRefusalMeansTheSameInEveryPath(t *testing.T) {
	t.Parallel()
	var status atomic.Int32
	var code atomic.Value
	var refusals atomic.Int32
	handler := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		refusals.Add(1)
		w.WriteHeader(int(status.Load()))
		if c, _ := code.Load().(string); c != "" {
			_, _ = w.Write([]byte(`{"error":{"code":"` + c + `","message":"synthetic personal text"}}`))
		}
	}
	p, accountID := connectWithMux(t, handler, nil)

	to, _ := domainmail.ParseRecipient("to@example.test")
	subject, _ := domainmail.ParseSubject("Hello")
	plain := domainmail.NewDraft(to, subject, "body")
	file, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
	withFile, err := plain.WithAttachments([]domainmail.OutgoingAttachment{file})
	if err != nil {
		t.Fatal(err)
	}
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	draftID, _ := shared.NewMessageID("draft-1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), msgID)
	recipients, _ := domainmail.NewRecipients([]domainmail.Recipient{to})
	forward := domainmail.NewForwardDraft(source, recipients, domainmail.NewPlainTextBody("note")).
		Compose(domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src")))

	paths := map[string]func() error{
		"new message": func() error { return p.SendMail(context.Background(), accountID, plain) },
		"new message with attachments, draft refused": func() error {
			return p.SendMail(context.Background(), accountID, withFile)
		},
		"reply": func() error {
			return p.ReplyToMessage(context.Background(), accountID, domainmail.NewReplyDraft(source, "thanks"))
		},
		"reply all": func() error {
			_, err := p.CreateReplyAllDraft(context.Background(), accountID,
				domainmail.NewReplyAllDraft(source, mustReplyAllRecipients(t, "bob@example.test"), domainmail.NewPlainTextBody("thanks")))
			return err
		},
		"forward": func() error {
			_, err := p.CreateForwardDraft(context.Background(), accountID, forward)
			return err
		},
		"send created draft": func() error { return p.SendDraft(context.Background(), accountID, draftID) },
	}
	cases := []struct {
		name   string
		status int
		code   string
		want   error
		not    []error
	}{
		{"missing permission", http.StatusForbidden, "ErrorAccessDenied", appmail.ErrSendPermissionRequired,
			[]error{appmail.ErrSendBlocked, appmail.ErrSendRefused}},
		{"account suspended", http.StatusForbidden, "ErrorAccountSuspend", appmail.ErrSendBlocked,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendRefused}},
		{"sending quota reached", http.StatusForbidden, "ErrorSubmissionQuotaExceeded", appmail.ErrSendBlocked,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendRefused}},
		{"full mailbox", http.StatusForbidden, "ErrorQuotaExceeded", appmail.ErrMailboxFull,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendBlocked, appmail.ErrSendRefused}},
		{"unknown code", http.StatusForbidden, "ErrorSomethingNew", appmail.ErrSendRefused,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendBlocked, appmail.ErrSendRejected}},
		{"no code", http.StatusForbidden, "", appmail.ErrSendRefused,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendBlocked, appmail.ErrSendRejected}},
		{"refused sender", http.StatusForbidden, "ErrorSendAsDenied", appmail.ErrSenderRejected,
			[]error{appmail.ErrSendPermissionRequired, appmail.ErrSendBlocked, appmail.ErrSendRefused}},
	}
	for _, tc := range cases {
		status.Store(int32(tc.status))
		code.Store(tc.code)
		for name, call := range paths {
			before := refusals.Load()
			err := call()
			if !errors.Is(err, tc.want) {
				t.Errorf("%s via %s: error = %v, want %v", tc.name, name, err, tc.want)
			}
			for _, other := range tc.not {
				if errors.Is(err, other) {
					t.Errorf("%s via %s: error = %v, must not be %v", tc.name, name, err, other)
				}
			}
			if errors.Is(err, appmail.ErrSendOutcomeUnknown) {
				t.Errorf("%s via %s: a refusal must stay definite", tc.name, name)
			}
			if err != nil && strings.Contains(err.Error(), "synthetic personal text") {
				t.Errorf("%s via %s: the server's message text reached the error: %v", tc.name, name, err)
			}
			if got := refusals.Load() - before; got != 1 {
				t.Errorf("%s via %s: %d refused requests, want exactly 1 and no retry", tc.name, name, got)
			}
		}
	}
}

// TestProvider_SendRefusalWhileAttachingIsTheSameAsAtTheSend covers a refusal after the
// temporary draft exists, when the attachment is added.
func TestProvider_SendRefusalWhileAttachingIsTheSameAsAtTheSend(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		body string
		want error
	}{
		"missing permission": {`{"error":{"code":"ErrorAccessDenied","message":"x"}}`, appmail.ErrSendPermissionRequired},
		"blocked account":    {`{"error":{"code":"ErrorAccountSuspend","message":"x"}}`, appmail.ErrSendBlocked},
		"full mailbox":       {`{"error":{"code":"ErrorQuotaExceeded","message":"x"}}`, appmail.ErrMailboxFull},
		"unknown code":       {`{"error":{"code":"ErrorSomethingNew","message":"x"}}`, appmail.ErrSendRefused},
		"no body":            {``, appmail.ErrSendRefused},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, accountID, graph := newDraftProvider(t, map[string]func(http.ResponseWriter, *http.Request){
				"POST /v1.0/me/messages":                   respond(http.StatusCreated, `{"id":"tmp-1"}`),
				"POST /v1.0/me/messages/tmp-1/attachments": respond(http.StatusForbidden, tc.body),
				"DELETE /v1.0/me/messages/tmp-1":           respond(http.StatusNoContent, ``),
			})
			to, _ := domainmail.ParseRecipient("to@example.test")
			subject, _ := domainmail.ParseSubject("Hello")
			file, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
			draft, err := domainmail.NewDraft(to, subject, "body").WithAttachments([]domainmail.OutgoingAttachment{file})
			if err != nil {
				t.Fatal(err)
			}
			if err := p.SendMail(context.Background(), accountID, draft); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := len(graph.seen(http.MethodPost, "/v1.0/me/messages/tmp-1/send")); got != 0 {
				t.Errorf("send requests = %d, want none after a refused attachment", got)
			}
			if got := len(graph.seen(http.MethodPost, "/v1.0/me/messages/tmp-1/attachments")); got != 1 {
				t.Errorf("attachment requests = %d, want 1 and no retry", got)
			}
		})
	}
}
