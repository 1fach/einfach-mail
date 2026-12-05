package wire_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

type recordedRequest struct {
	method string
	path   string
	body   any
}

func TestAPI_ReplyAllAndForwardDraftRequestShapes(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("inbox")
	msgID, _ := shared.NewMessageID("msg-1")
	source := mail.NewReplySource(mail.NewFolderReference(accID, folderID), msgID)
	first, _ := mail.ParseRecipient("eve@example.test")
	second, _ := mail.ParseRecipient("frank@example.test")
	recipients, err := mail.NewRecipients([]mail.Recipient{first, second})
	if err != nil {
		t.Fatalf("NewRecipients: %v", err)
	}
	forward := mail.NewForwardDraft(source, recipients, mail.NewPlainTextBody("FYI")).Compose(
		mail.NewForwardSourceText(
			mail.ForwardHeaders{}.WithFrom("Bob <bob@example.test>").WithSubject("Plan"),
			mail.NewPlainTextBody("Original body"),
		),
	)

	var mu sync.Mutex
	var seen []recordedRequest
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded any
		_ = json.Unmarshal(raw, &decoded)
		mu.Lock()
		seen = append(seen, recordedRequest{method: r.Method, path: r.URL.Path, body: decoded})
		mu.Unlock()
		switch r.URL.Path {
		case "/v1.0/me/messages/msg-1/createReplyAll":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-ra-1"}`))
		case "/v1.0/me/messages/msg-1/createForward":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-fw-1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	tok := syntheticToken(t)

	if id, err := api.CreateReplyAllDraft(context.Background(), mail.NewReplyAllDraft(source, replyAllRecipients(t, []string{"bob@example.test"}, nil), mail.NewPlainTextBody("Thanks all")), tok); err != nil || id.Value() != "draft-ra-1" {
		t.Fatalf("CreateReplyAllDraft = (%v, %v)", id, err)
	}
	if id, err := api.CreateForwardDraft(context.Background(), forward, tok); err != nil || id.Value() != "draft-fw-1" {
		t.Fatalf("CreateForwardDraft = (%v, %v)", id, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("requests = %d, want 2", len(seen))
	}
	wantReplyAll := map[string]any{
		"message": map[string]any{
			"body": map[string]any{"contentType": "Text", "content": "Thanks all"},
		},
	}
	if seen[0].method != http.MethodPost || !reflect.DeepEqual(seen[0].body, wantReplyAll) {
		t.Errorf("createReplyAll = %s %v, want POST %v", seen[0].method, seen[0].body, wantReplyAll)
	}
	fwdBody, _ := seen[1].body.(map[string]any)["message"].(map[string]any)
	if seen[1].method != http.MethodPost || fwdBody == nil {
		t.Fatalf("createForward = %s %v", seen[1].method, seen[1].body)
	}
	to, _ := json.Marshal(fwdBody["toRecipients"])
	if string(to) != `[{"emailAddress":{"address":"eve@example.test"}},{"emailAddress":{"address":"frank@example.test"}}]` {
		t.Errorf("createForward toRecipients = %s", to)
	}
	body, _ := fwdBody["body"].(map[string]any)
	content, _ := body["content"].(string)
	if body["contentType"] != "Text" || !strings.HasPrefix(content, "FYI") || !strings.Contains(content, "Original body") {
		t.Errorf("createForward body = %v", body)
	}
	for _, req := range seen {
		if !strings.HasPrefix(req.path, "/v1.0/") {
			t.Errorf("request path %q is not Graph v1.0", req.path)
		}
	}
}
