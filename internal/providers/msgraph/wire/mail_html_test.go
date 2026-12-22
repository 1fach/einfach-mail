package wire_test

import (
	"encoding/json"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/wire"
)

func decodeBody(t *testing.T, payload []byte) map[string]string {
	t.Helper()
	var decoded struct {
		Message struct {
			Body map[string]string `json:"body"`
		} `json:"message"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded.Message.Body
}

func TestEncodeSendMailRequestBodyContentType(t *testing.T) {
	t.Parallel()
	recipient, _ := mail.ParseRecipient("to@example.test")
	subject, _ := mail.ParseSubject("Hello")
	rich, err := mail.NewHTMLOutgoingBody("<p>rich</p>", "rich")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		draft mail.Draft
		want  map[string]string
	}{
		{"plain", mail.NewDraft(recipient, subject, "plain"), map[string]string{"contentType": "Text", "content": "plain"}},
		{"html", mail.NewDraft(recipient, subject, "plain").WithOutgoingBody(rich), map[string]string{"contentType": "HTML", "content": "<p>rich</p>"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			payload, err := wire.EncodeSendMailRequest(tt.draft)
			if err != nil {
				t.Fatal(err)
			}
			got := decodeBody(t, payload)
			if got["contentType"] != tt.want["contentType"] || got["content"] != tt.want["content"] {
				t.Fatalf("body = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEncodeForwardDraftRequestBodyContentType(t *testing.T) {
	t.Parallel()
	accountID, _ := shared.NewAccountID("acc")
	folderID, _ := shared.NewFolderID("inbox")
	messageID, _ := shared.NewMessageID("m1")
	source := mail.NewReplySource(mail.NewFolderReference(accountID, folderID), messageID)
	recipient, _ := mail.ParseRecipient("to@example.test")
	recipients, _ := mail.NewRecipients([]mail.Recipient{recipient})
	sourceText := mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("<b>src</b>"))

	plain := mail.NewForwardDraft(source, recipients, mail.NewPlainTextBody("note")).Compose(sourceText)
	payload, err := wire.EncodeForwardDraftRequest(plain)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeBody(t, payload); got["contentType"] != "Text" || got["content"] != plain.Body().Value() {
		t.Fatalf("plain body = %v", got)
	}

	rich, _ := mail.NewHTMLOutgoingBody("<p>note</p>", "note")
	html := mail.NewForwardDraft(source, recipients, mail.NewPlainTextBody("")).WithOutgoingBody(rich).Compose(sourceText)
	payload, err = wire.EncodeForwardDraftRequest(html)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeBody(t, payload)
	if got["contentType"] != "HTML" || got["content"] != html.OutgoingBody().HTML() {
		t.Fatalf("html body = %v", got)
	}
}
