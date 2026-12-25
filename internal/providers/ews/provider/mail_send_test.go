package provider_test

import (
	"encoding/base64"
	"encoding/xml"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
)

func TestMailSend_SendReplyReplyAllForwardAndBcc(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var lastMIME string
	var sawBccElement, sawSendOnly, sawSendItem bool
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "CreateItem":
			mu.Lock()
			if s := extractXMLText(body, "MimeContent"); s != "" {
				if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
					lastMIME = string(raw)
				}
			}
			if strings.Contains(body, `<BccRecipients>`) && strings.Contains(body, `bcc@example.test`) {
				sawBccElement = true
			}
			if strings.Contains(body, `MessageDisposition="SendOnly"`) {
				sawSendOnly = true
			}
			mu.Unlock()

			if strings.Contains(body, `MessageDisposition="SaveOnly"`) {
				return http.StatusOK, srv.envelope(
					`<m:CreateItemResponse><m:ResponseMessages>` +
						`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="draft-out-1" ChangeKey="ck-do"/></t:Message>` +
						`</m:Items></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages>` +
					`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items/></m:CreateItemResponseMessage>` +
					`</m:ResponseMessages></m:CreateItemResponse>`,
			)
		case "GetItem":
			if strings.Contains(body, `Id="draft-out-1"`) {
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="draft-out-1" ChangeKey="ck-do"/></t:Message>` +
						`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			if strings.Contains(body, `>Best</BodyType>`) {
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="src-1" ChangeKey="ck-s"/><t:Body BodyType="HTML">&lt;p&gt;Original&lt;br/&gt;Line 2&lt;/p&gt;</t:Body></t:Message>` +
						`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			if strings.Contains(body, `IncludeMimeContent`) {
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages>` +
						`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="src-1"/></t:Message>` +
						`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="src-1" ChangeKey="ck-s"/><t:Subject>Project Plan</t:Subject>` +
					`<t:DateTimeReceived>2026-05-01T08:00:00Z</t:DateTimeReceived>` +
					`<t:From><t:Mailbox><t:Name>Bob</t:Name><t:EmailAddress>bob@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
					`<t:ToRecipients><t:Mailbox><t:EmailAddress>alice@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox><t:Mailbox><t:EmailAddress>carol@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:ToRecipients>` +
					`<t:CcRecipients><t:Mailbox><t:EmailAddress>dave@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:CcRecipients>` +
					`<t:InternetMessageId>&lt;src1@example.test&gt;</t:InternetMessageId>` +
					`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "SendItem":
			mu.Lock()
			sawSendItem = strings.Contains(body, `SaveItemToFolder="true"`) && strings.Contains(body, `Id="draft-out-1"`)
			mu.Unlock()
			return http.StatusOK, srv.envelope(
				`<m:SendItemResponse><m:ResponseMessages>` +
					`<m:SendItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:SendItemResponseMessage>` +
					`</m:ResponseMessages></m:SendItemResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inboxFID, _ := domainshared.NewFolderID("inbox-id")
	inbox := domainmail.NewFolderReference(accountID, inboxFID)
	srcID, _ := domainshared.NewMessageID("src-1")
	source := domainmail.NewReplySource(inbox, srcID)

	rec, _ := domainmail.ParseRecipient("bob@example.test")
	subj, _ := domainmail.ParseSubject("Hello")
	if err := prov.SendMail(t.Context(), accountID, domainmail.NewDraft(rec, subj, "Body text")); err != nil {
		t.Fatalf("SendMail err = %v", err)
	}

	if err := prov.SendMimeMessage(t.Context(), accountID, provider.MimeMessageDraft{
		To:      []string{"bob@example.test"},
		Bcc:     []string{"bcc@example.test"},
		Subject: "Secret BCC",
		Body:    "Hi",
	}); err != nil {
		t.Fatalf("SendMimeMessage err = %v", err)
	}
	mu.Lock()
	mimeSnapshot := lastMIME
	hasBcc, hasSendOnly := sawBccElement, sawSendOnly
	mu.Unlock()
	if !hasBcc || !hasSendOnly || strings.Contains(strings.ToLower(mimeSnapshot), "bcc:") {
		t.Fatalf("BCC/SendOnly check failed: hasBcc=%v hasSendOnly=%v mime=%q", hasBcc, hasSendOnly, mimeSnapshot)
	}

	if err := prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "Thanks!")); err != nil {
		t.Fatalf("ReplyToMessage err = %v", err)
	}
	mu.Lock()
	replyMIME := lastMIME
	mu.Unlock()
	if !containsAll(replyMIME, "To: bob@example.test", "Subject: Re: Project Plan", "In-Reply-To: <src1@example.test>") {
		t.Fatalf("unexpected reply MIME:\n%s", replyMIME)
	}

	srcText, err := prov.ReadForwardSourceText(t.Context(), accountID, source)
	if err != nil {
		t.Fatalf("ReadForwardSourceText err = %v", err)
	}
	if !strings.Contains(srcText.Body().Value(), "Original\nLine 2") {
		t.Fatalf("unexpected forward source body: %q", srcText.Body().Value())
	}

	replyAllID, err := prov.CreateReplyAllDraft(t.Context(), accountID, domainmail.NewReplyAllDraft(source, shownReplyAll(t), domainmail.NewPlainTextBody("All!")))
	if err != nil || replyAllID.Value() != "draft-out-1" {
		t.Fatalf("CreateReplyAllDraft = %v, %v", replyAllID, err)
	}
	mu.Lock()
	replyAllMIME := lastMIME
	mu.Unlock()
	if strings.Contains(replyAllMIME, "To: alice@example.test") || !strings.Contains(replyAllMIME, "carol@example.test") || !strings.Contains(replyAllMIME, "Cc: dave@example.test") {
		t.Fatalf("unexpected reply-all recipients:\n%s", replyAllMIME)
	}

	fwdRec, _ := domainmail.ParseRecipient("eve@example.test")
	fwdRecs, _ := domainmail.NewRecipients([]domainmail.Recipient{fwdRec})
	fwdDraft := domainmail.NewForwardDraft(source, fwdRecs, domainmail.NewPlainTextBody("FYI"))
	fwdID, err := prov.CreateForwardDraft(t.Context(), accountID, fwdDraft.Compose(srcText))
	if err != nil || fwdID.Value() != "draft-out-1" {
		t.Fatalf("CreateForwardDraft = %v, %v", fwdID, err)
	}

	if err := prov.SendDraft(t.Context(), accountID, fwdID); err != nil {
		t.Fatalf("SendDraft err = %v", err)
	}
	mu.Lock()
	didSendItem := sawSendItem
	mu.Unlock()
	if !didSendItem {
		t.Fatal("expected SendItem call for SendDraft")
	}
	// Reply all and forward read their recipients from the server as they did
	// before the reader learned to show them, and ask for no Bcc.
	for _, request := range srv.recorded() {
		if request.Action == "GetItem" && strings.Contains(request.Body, "message:BccRecipients") {
			t.Fatalf("a compose read asked for Bcc recipients:\n%s", request.Body)
		}
	}
}

func TestMailSend_UncertainSendNeverRetries(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	attempts := 0
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		if action == "CreateItem" {
			mu.Lock()
			attempts++
			mu.Unlock()
			return http.StatusBadGateway, "bad gateway"
		}
		return base(action, reqVersion, body)
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	rec, _ := domainmail.ParseRecipient("bob@example.test")
	subj, _ := domainmail.ParseSubject("Important")
	err := prov.SendMail(t.Context(), accountID, domainmail.NewDraft(rec, subj, "Body"))
	if !errors.Is(err, appmail.ErrSendOutcomeUnknown) {
		t.Fatalf("expected ErrSendOutcomeUnknown, got %v", err)
	}
	mu.Lock()
	n := attempts
	mu.Unlock()
	if n != 1 {
		t.Fatalf("send must never auto-retry; attempts=%d", n)
	}
}

func extractXMLText(doc, localName string) string {
	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == localName {
			var val string
			if err := dec.DecodeElement(&val, &se); err == nil {
				return val
			}
		}
	}
}

func shownReplyAll(t *testing.T) domainmail.ReplyAllRecipients {
	t.Helper()
	recipients, err := domainmail.NewReplyAllRecipients(
		parseRecipients(t, "bob@example.test", "carol@example.test"), parseRecipients(t, "dave@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	return recipients
}
