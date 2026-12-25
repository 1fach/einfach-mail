package wire_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

// quotedBodies returns a plain and a formatted body that each hold a quote, built
// the way the application builds them.
func quotedBodies(t *testing.T) (plain, formatted mail.OutgoingBody) {
	t.Helper()
	sender, err := mail.NewMailbox("ana@example.test", shared.Some("Ana Example"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := mail.NewMessageMetadata(
		mail.NewMessageOrigin(shared.Some(sender), shared.None[mail.Mailbox]()),
		time.Date(2026, time.December, 23, 9, 4, 5, 0, time.UTC), mail.ReadStateRead,
	).WithSubject(shared.Some("Quarterly plan"))
	quote := mail.NewReplyQuote(metadata, mail.MessageRecipients{}, "first line\nsecond line", "<p>first line</p><p>second line</p>")
	plain, err = quote.Compose(mail.NewPlainOutgoingBody("typed"))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := mail.NewHTMLOutgoingBody("<p>typed</p>", "typed")
	if err != nil {
		t.Fatal(err)
	}
	formatted, err = quote.Compose(typed)
	if err != nil {
		t.Fatal(err)
	}
	return plain, formatted
}

// TestAPI_ReplyAndReplyAllSendExactlyTheComposedQuotedBody pins that the quote the
// application composed is the whole message body on the wire, in one request.
func TestAPI_ReplyAndReplyAllSendExactlyTheComposedQuotedBody(t *testing.T) {
	t.Parallel()
	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := mail.NewReplySource(mail.NewFolderReference(accID, folderID), msgID)
	plain, formatted := quotedBodies(t)

	var mu sync.Mutex
	posts := map[string][]map[string]any{}
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		mu.Lock()
		posts[r.URL.Path] = append(posts[r.URL.Path], decoded)
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/createReplyAll") {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-ra-1"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	tok := syntheticToken(t)
	ctx := context.Background()

	for _, body := range []mail.OutgoingBody{plain, formatted} {
		if err := api.ReplyToMessage(ctx, mail.NewReplyDraft(source, "").WithOutgoingBody(body), tok); err != nil {
			t.Fatalf("ReplyToMessage: %v", err)
		}
		draft := mail.NewReplyAllDraft(source, replyAllRecipients(t, []string{"bob@example.test"}, nil), mail.NewPlainTextBody("")).WithOutgoingBody(body)
		if _, err := api.CreateReplyAllDraft(ctx, draft, tok); err != nil {
			t.Fatalf("CreateReplyAllDraft: %v", err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/v1.0/me/messages/msg-1/reply", "/v1.0/me/messages/msg-1/createReplyAll"} {
		if len(posts[path]) != 2 {
			t.Fatalf("%s got %d requests, want 2", path, len(posts[path]))
		}
		for i, want := range []map[string]any{
			{"contentType": "Text", "content": plain.PlainText()},
			{"contentType": "HTML", "content": formatted.HTML()},
		} {
			message, _ := posts[path][i]["message"].(map[string]any)
			got, _ := message["body"].(map[string]any)
			if got["contentType"] != want["contentType"] || got["content"] != want["content"] {
				t.Errorf("%s request %d body = %v, want %v", path, i, got, want)
			}
		}
	}
}
