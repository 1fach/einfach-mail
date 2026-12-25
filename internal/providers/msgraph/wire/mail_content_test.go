package wire_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func decodeContent(t *testing.T, raw string) mail.MessageContent {
	t.Helper()
	content, err := wire.DecodeMessageContent([]byte(raw))
	if err != nil {
		t.Fatalf("DecodeMessageContent(%s): %v", raw, err)
	}
	return content
}

func names(list []mail.Addressee) []string {
	out := make([]string, len(list))
	for i, addressee := range list {
		out[i] = addressee.Name()
	}
	return out
}

func TestDecodeMessageContentReadsBodyAndAllThreeRecipientLists(t *testing.T) {
	t.Parallel()
	content := decodeContent(t, `{
		"body":{"contentType":"html","content":"<p>Hi</p>"},
		"toRecipients":[{"emailAddress":{"name":"Ada Lin","address":"ada@example.test"}},{"emailAddress":{"name":"Elena Rostova","address":"elena@example.test"}}],
		"ccRecipients":[{"emailAddress":{"name":"Samira Khan","address":"samira@example.test"}}],
		"bccRecipients":[{"emailAddress":{"address":"quiet@example.test"}}]
	}`)
	if content.Body().ContentType() != mail.BodyTypeHTML || content.Body().Content() != "<p>Hi</p>" {
		t.Fatalf("body = %v", content.Body())
	}
	recipients := content.Recipients()
	if got := names(recipients.To()); len(got) != 2 || got[0] != "Ada Lin" || got[1] != "Elena Rostova" {
		t.Errorf("To = %v", got)
	}
	if got := names(recipients.Cc()); len(got) != 1 || got[0] != "Samira Khan" {
		t.Errorf("Cc = %v", got)
	}
	bcc := recipients.Bcc()
	if len(bcc) != 1 || bcc[0].Name() != "" || !bcc[0].Address().IsSome() {
		t.Errorf("Bcc = %v, want one address-only entry", bcc)
	}
	if recipients.Unlisted() != 0 {
		t.Errorf("Unlisted = %d, want 0", recipients.Unlisted())
	}
}

func TestDecodeMessageContentToleratesOddRecipients(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		json         string
		wantTo       []string
		wantUnlisted int
	}{
		"fields absent":         {`{"body":{"contentType":"text","content":"x"}}`, nil, 0},
		"lists null":            {`{"body":{"contentType":"text","content":"x"},"toRecipients":null,"ccRecipients":null,"bccRecipients":null}`, nil, 0},
		"list is not an array":  {`{"body":{"contentType":"text","content":"x"},"toRecipients":"nobody","ccRecipients":7,"bccRecipients":{}}`, nil, 0},
		"null name":             {`{"body":{"contentType":"text","content":"x"},"toRecipients":[{"emailAddress":{"name":null,"address":"a@example.test"}}]}`, []string{""}, 0},
		"missing address":       {`{"body":{"contentType":"text","content":"x"},"toRecipients":[{"emailAddress":{"name":"Name Only"}}]}`, []string{"Name Only"}, 0},
		"legacy DN address":     {`{"body":{"contentType":"text","content":"x"},"toRecipients":[{"emailAddress":{"name":"Legacy","address":"/O=EXAMPLE/OU=EXCHANGE/CN=RECIPIENTS/CN=LEGACY"}}]}`, []string{"Legacy"}, 0},
		"no email address":      {`{"body":{"contentType":"text","content":"x"},"toRecipients":[{}, {"emailAddress":null}, {"emailAddress":{"name":"Kept"}}]}`, []string{"Kept"}, 2},
		"element not an object": {`{"body":{"contentType":"text","content":"x"},"toRecipients":[1,"two",null,{"emailAddress":{"name":"Kept"}}]}`, []string{"Kept"}, 3},
		"name with direction":   {`{"body":{"contentType":"text","content":"x"},"toRecipients":[{"emailAddress":{"name":"Ada\u202eLin","address":"a@example.test"}}]}`, []string{"Ada Lin"}, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			recipients := decodeContent(t, tc.json).Recipients()
			got := names(recipients.To())
			if strings.Join(got, "|") != strings.Join(tc.wantTo, "|") || recipients.Unlisted() != tc.wantUnlisted {
				t.Errorf("To = %q, unlisted %d, want %q and %d", got, recipients.Unlisted(), tc.wantTo, tc.wantUnlisted)
			}
		})
	}
}

func TestDecodeMessageContentCapsAndCountsLongLists(t *testing.T) {
	t.Parallel()
	var to strings.Builder
	for i := range 1200 {
		if i > 0 {
			to.WriteString(",")
		}
		to.WriteString(`{"emailAddress":{"name":"Name","address":"n@example.test"}}`)
	}
	content := decodeContent(t, `{"body":{"contentType":"text","content":"x"},"toRecipients":[`+to.String()+`],"ccRecipients":[{"emailAddress":{"name":"Cc"}}],"bccRecipients":[{"emailAddress":{"name":"Bcc"}}]}`)
	recipients := content.Recipients()
	if len(recipients.To()) != mail.MaxListedRecipients || len(recipients.Cc()) != 0 || len(recipients.Bcc()) != 0 || recipients.Unlisted() != 202 {
		t.Fatalf("lists %d, %d, %d, unlisted %d, want 1000, 0, 0, 202", len(recipients.To()), len(recipients.Cc()), len(recipients.Bcc()), recipients.Unlisted())
	}
}

func TestDecodeMessageContentStillRejectsABadBody(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		json string
		want error
	}{
		"not json":     {`nope`, transport.ErrInvalidResponse},
		"no body":      {`{"toRecipients":[]}`, transport.ErrInvalidResponse},
		"no content":   {`{"body":{"contentType":"text"}}`, transport.ErrInvalidResponse},
		"unknown type": {`{"body":{"contentType":"rtf","content":"x"}}`, transport.ErrInvalidRecord},
	} {
		if _, err := wire.DecodeMessageContent([]byte(tc.json)); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
}

func TestAPIFetchMessageContentAsksForBodyAndRecipientsOnly(t *testing.T) {
	t.Parallel()
	var query string
	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("$select")
		_, _ = w.Write([]byte(`{"body":{"contentType":"text","content":"hello"},"toRecipients":[{"emailAddress":{"name":"Ada Lin","address":"ada@example.test"}}]}`))
	}))
	messageID, _ := shared.NewMessageID("msg-1")
	content, err := api.FetchMessageContent(context.Background(), messageID, syntheticToken(t))
	if err != nil {
		t.Fatalf("FetchMessageContent: %v", err)
	}
	if query != "body,toRecipients,ccRecipients,bccRecipients" {
		t.Errorf("$select = %q", query)
	}
	if content.Body().Content() != "hello" || len(content.Recipients().To()) != 1 {
		t.Errorf("content was not decoded")
	}
}
