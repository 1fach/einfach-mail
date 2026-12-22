package provider_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

type graphRequest struct {
	method, path string
	body         map[string]any
}

// recordGraphWrites answers the Graph write endpoints of a send and records each request.
func recordGraphWrites(t *testing.T) (func(http.ResponseWriter, *http.Request), func() []graphRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []graphRequest
	handler := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		seen = append(seen, graphRequest{method: r.Method, path: r.URL.Path, body: body})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1.0/me/messages" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tmp-1"}`))
		case strings.HasSuffix(r.URL.Path, "/attachments"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"att-1"}`))
		case strings.HasSuffix(r.URL.Path, "/createReplyAll"), strings.HasSuffix(r.URL.Path, "/createForward"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-1"}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}
	return handler, func() []graphRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]graphRequest(nil), seen...)
	}
}

func bodyOf(t *testing.T, req graphRequest) map[string]any {
	t.Helper()
	container := req.body
	if message, ok := container["message"].(map[string]any); ok {
		container = message
	}
	body, ok := container["body"].(map[string]any)
	if !ok {
		t.Fatalf("%s %s has no body: %v", req.method, req.path, req.body)
	}
	return body
}

func TestProvider_HTMLBodiesUseTheHTMLContentTypeOnV1Only(t *testing.T) {
	t.Parallel()
	handler, requests := recordGraphWrites(t)
	p, accountID := connectWithMux(t, handler, nil)

	caps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !caps.Supports(domainaccount.MailActionSendHTML) {
		t.Fatalf("MailCapabilities = %v, %v; want SendHTML supported", caps, err)
	}

	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), msgID)
	recipient, _ := domainmail.ParseRecipient("to@example.test")
	subject, _ := domainmail.ParseSubject("Hello")
	rich, err := domainmail.NewHTMLOutgoingBody("<p><b>Rich</b></p>", "Rich")
	if err != nil {
		t.Fatal(err)
	}
	attachment, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
	withAttachment, err := domainmail.NewDraft(recipient, subject, "plain").WithOutgoingBody(rich).WithAttachments([]domainmail.OutgoingAttachment{attachment})
	if err != nil {
		t.Fatal(err)
	}
	recipients, _ := domainmail.NewRecipients([]domainmail.Recipient{recipient})
	forward := domainmail.NewForwardDraft(source, recipients, domainmail.NewPlainTextBody("note")).WithOutgoingBody(rich)
	sourceText := domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src"))

	steps := []struct {
		name, path string
		run        func() error
	}{
		{"send", "/v1.0/me/sendMail", func() error {
			return p.SendMail(context.Background(), accountID, domainmail.NewDraft(recipient, subject, "plain").WithOutgoingBody(rich))
		}},
		{"send with attachment", "/v1.0/me/messages", func() error {
			return p.SendMail(context.Background(), accountID, withAttachment)
		}},
		{"reply", "/v1.0/me/messages/msg-1/reply", func() error {
			return p.ReplyToMessage(context.Background(), accountID, domainmail.NewReplyDraft(source, "plain").WithOutgoingBody(rich))
		}},
		{"reply all", "/v1.0/me/messages/msg-1/createReplyAll", func() error {
			draft := domainmail.NewReplyAllDraft(source, mustReplyAllRecipients(t, "bob@example.test"), domainmail.NewPlainTextBody("plain")).WithOutgoingBody(rich)
			_, err := p.CreateReplyAllDraft(context.Background(), accountID, draft)
			return err
		}},
		{"forward", "/v1.0/me/messages/msg-1/createForward", func() error {
			_, err := p.CreateForwardDraft(context.Background(), accountID, forward.Compose(sourceText))
			return err
		}},
	}
	for _, step := range steps {
		before := len(requests())
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		var found bool
		for _, req := range requests()[before:] {
			if req.path != step.path {
				continue
			}
			found = true
			body := bodyOf(t, req)
			if body["contentType"] != "HTML" {
				t.Errorf("%s contentType = %v, want HTML", step.name, body["contentType"])
			}
			content, _ := body["content"].(string)
			if !strings.HasPrefix(content, "<p><b>Rich</b></p>") {
				t.Errorf("%s content = %q, want the sanitized HTML", step.name, content)
			}
		}
		if !found {
			t.Errorf("%s never called %s", step.name, step.path)
		}
	}
	for _, req := range requests() {
		if !strings.HasPrefix(req.path, "/v1.0/") || strings.Contains(req.path, "beta") {
			t.Errorf("request to %s left /v1.0/", req.path)
		}
	}
}

func TestProvider_PlainBodiesKeepTheTextContentType(t *testing.T) {
	t.Parallel()
	handler, requests := recordGraphWrites(t)
	p, accountID := connectWithMux(t, handler, nil)
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, folderID), msgID)
	recipient, _ := domainmail.ParseRecipient("to@example.test")
	subject, _ := domainmail.ParseSubject("Hello")
	attachment, _ := domainmail.NewOutgoingAttachment("f.txt", "text/plain", []byte("hi"))
	withAttachment, _ := domainmail.NewDraft(recipient, subject, "plain <b>text</b>").WithAttachments([]domainmail.OutgoingAttachment{attachment})

	if err := p.SendMail(context.Background(), accountID, domainmail.NewDraft(recipient, subject, "plain <b>text</b>")); err != nil {
		t.Fatal(err)
	}
	if err := p.SendMail(context.Background(), accountID, withAttachment); err != nil {
		t.Fatal(err)
	}
	if err := p.ReplyToMessage(context.Background(), accountID, domainmail.NewReplyDraft(source, "plain <b>text</b>")); err != nil {
		t.Fatal(err)
	}
	for _, req := range requests() {
		if strings.HasSuffix(req.path, "/attachments") || strings.HasSuffix(req.path, "/send") {
			continue
		}
		body := bodyOf(t, req)
		if body["contentType"] != "Text" || body["content"] != "plain <b>text</b>" {
			t.Errorf("%s body = %v, want the plain text unchanged", req.path, body)
		}
	}
}
