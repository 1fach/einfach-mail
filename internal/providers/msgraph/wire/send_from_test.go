package wire_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// sentMessages holds the "message" object of each request the fixture received, by path.
type sentMessages struct {
	mu   sync.Mutex
	byOp map[string]map[string]any
}

func (s *sentMessages) get(path string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byOp[path]
}

func TestAPI_FromIsSentOnlyWhenAnAliasIsChosen(t *testing.T) {
	t.Parallel()
	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := mail.NewReplySource(mail.NewFolderReference(accID, folderID), msgID)
	to, _ := mail.ParseRecipient("bob@example.test")
	subject, _ := mail.ParseSubject("Hello")
	forwardTo, err := mail.NewRecipients([]mail.Recipient{to})
	if err != nil {
		t.Fatal(err)
	}
	alias, _ := mail.ParseRecipient("billing@example.test")
	wantFrom := map[string]any{"emailAddress": map[string]any{"address": "billing@example.test"}}
	sourceText := mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("original"))

	seen := &sentMessages{byOp: map[string]map[string]any{}}
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded struct {
			Message map[string]any `json:"message"`
		}
		_ = json.Unmarshal(raw, &decoded)
		seen.mu.Lock()
		seen.byOp[r.URL.Path] = decoded.Message
		seen.mu.Unlock()
		switch r.URL.Path {
		case "/v1.0/me/sendMail", "/v1.0/me/messages/msg-1/reply":
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-1"}`))
		}
	}))
	tok := syntheticToken(t)
	ctx := context.Background()

	tests := []struct {
		name string
		path string
		run  func(from shared.Option[mail.Recipient]) error
	}{
		{"sendMail", "/v1.0/me/sendMail", func(from shared.Option[mail.Recipient]) error {
			draft := mail.NewDraft(to, subject, "body")
			if a, ok := from.Get(); ok {
				draft = draft.WithFrom(a)
			}
			return api.SendMail(ctx, draft, tok)
		}},
		{"reply", "/v1.0/me/messages/msg-1/reply", func(from shared.Option[mail.Recipient]) error {
			draft := mail.NewReplyDraft(source, "body")
			if a, ok := from.Get(); ok {
				draft = draft.WithFrom(a)
			}
			return api.ReplyToMessage(ctx, draft, tok)
		}},
		{"createReplyAll", "/v1.0/me/messages/msg-1/createReplyAll", func(from shared.Option[mail.Recipient]) error {
			draft := mail.NewReplyAllDraft(source, replyAllRecipients(t, []string{"bob@example.test"}, nil), mail.NewPlainTextBody("body"))
			if a, ok := from.Get(); ok {
				draft = draft.WithFrom(a)
			}
			_, err := api.CreateReplyAllDraft(ctx, draft, tok)
			return err
		}},
		{"createForward", "/v1.0/me/messages/msg-1/createForward", func(from shared.Option[mail.Recipient]) error {
			draft := mail.NewForwardDraft(source, forwardTo, mail.NewPlainTextBody("fyi"))
			if a, ok := from.Get(); ok {
				draft = draft.WithFrom(a)
			}
			_, err := api.CreateForwardDraft(ctx, draft.Compose(sourceText), tok)
			return err
		}},
	}
	for _, tc := range tests {
		if err := tc.run(shared.None[mail.Recipient]()); err != nil {
			t.Fatalf("%s without From: %v", tc.name, err)
		}
		if message := seen.get(tc.path); message == nil {
			t.Fatalf("%s sent no message", tc.name)
		} else if _, present := message["from"]; present {
			t.Errorf("%s without a chosen sender sent from = %v, want the key omitted", tc.name, message["from"])
		}
		if err := tc.run(shared.Some(alias)); err != nil {
			t.Fatalf("%s with From: %v", tc.name, err)
		}
		if got := seen.get(tc.path)["from"]; !reflect.DeepEqual(got, wantFrom) {
			t.Errorf("%s from = %v, want %v", tc.name, got, wantFrom)
		}
	}
}
