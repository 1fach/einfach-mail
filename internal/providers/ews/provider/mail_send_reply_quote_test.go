package provider_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// TestMailSend_ReplyAndReplyAllMIMECarryExactlyTheComposedQuotedBody pins that
// the quote the application composed is the whole body of the MIME message, in
// the plain part and the HTML part, with one CreateItem for the reply.
func TestMailSend_ReplyAndReplyAllMIMECarryExactlyTheComposedQuotedBody(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var mimes [][]byte
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "CreateItem":
			if raw, err := base64.StdEncoding.DecodeString(extractXMLText(body, "MimeContent")); err == nil {
				mu.Lock()
				mimes = append(mimes, raw)
				mu.Unlock()
			}
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages>` +
					`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="draft-out-1" ChangeKey="ck-do"/></t:Message>` +
					`</m:Items></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
			)
		case "GetItem":
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="src-1" ChangeKey="ck-s"/><t:Subject>Project Plan</t:Subject>` +
					`<t:DateTimeReceived>2026-05-01T08:00:00Z</t:DateTimeReceived>` +
					`<t:From><t:Mailbox><t:Name>Bob</t:Name><t:EmailAddress>bob@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
					`<t:ToRecipients><t:Mailbox><t:EmailAddress>alice@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:ToRecipients>` +
					`<t:InternetMessageId>&lt;src1@example.test&gt;</t:InternetMessageId>` +
					`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inboxID, _ := domainshared.NewFolderID("inbox-id")
	srcID, _ := domainshared.NewMessageID("src-1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, inboxID), srcID)

	sender, err := domainmail.NewMailbox("ana@example.test", domainshared.Some("Ana Example"))
	if err != nil {
		t.Fatal(err)
	}
	metadata := domainmail.NewMessageMetadata(
		domainmail.NewMessageOrigin(domainshared.Some(sender), domainshared.None[domainmail.Mailbox]()),
		time.Date(2026, time.December, 23, 9, 4, 5, 0, time.UTC), domainmail.ReadStateRead,
	).WithSubject(domainshared.Some("Quarterly plan"))
	quote := domainmail.NewReplyQuote(metadata, domainmail.MessageRecipients{}, "first line\nsecond line", "<p>first line</p><p>second line</p>")
	plain, err := quote.Compose(domainmail.NewPlainOutgoingBody("typed"))
	if err != nil {
		t.Fatal(err)
	}
	typed, err := domainmail.NewHTMLOutgoingBody("<p>typed</p>", "typed")
	if err != nil {
		t.Fatal(err)
	}
	formatted, err := quote.Compose(typed)
	if err != nil {
		t.Fatal(err)
	}

	if err := prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "").WithOutgoingBody(plain)); err != nil {
		t.Fatalf("ReplyToMessage (plain): %v", err)
	}
	if err := prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "").WithOutgoingBody(formatted)); err != nil {
		t.Fatalf("ReplyToMessage (formatted): %v", err)
	}
	for _, body := range []domainmail.OutgoingBody{plain, formatted} {
		draft := domainmail.NewReplyAllDraft(source, shownReplyAll(t), domainmail.NewPlainTextBody("")).WithOutgoingBody(body)
		if _, err := prov.CreateReplyAllDraft(t.Context(), accountID, draft); err != nil {
			t.Fatalf("CreateReplyAllDraft: %v", err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(mimes) != 4 {
		t.Fatalf("CreateItem carried %d messages, want 4", len(mimes))
	}
	for i, raw := range mimes {
		want := plain
		if i%2 == 1 {
			want = formatted
		}
		_, leaves := parseMIME(t, raw)
		if len(leaves) == 0 || leaves[0].mediaType != "text/plain" || normalizeNewlines(leaves[0].content) != want.PlainText() {
			t.Errorf("message %d plain part = %+v, want %q", i, leaves, want.PlainText())
		}
		if want.IsHTML() {
			if len(leaves) != 2 || !strings.Contains(leaves[1].content, want.HTML()) {
				t.Errorf("message %d html part = %+v, want it to hold %q", i, leaves, want.HTML())
			}
		} else if len(leaves) != 1 {
			t.Errorf("message %d has %d parts, want only text/plain", i, len(leaves))
		}
	}
}

func normalizeNewlines(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }
