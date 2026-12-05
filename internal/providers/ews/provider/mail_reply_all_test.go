package provider_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func ewsMailbox(address string) string {
	return `<t:Mailbox><t:EmailAddress>` + address + `</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox>`
}

// replyAllSource builds a synthetic source message GetItem response. The
// connected synthetic account owns alice@example.test.
func replyAllSource(from, replyTo string, to, cc []string) string {
	var b strings.Builder
	b.WriteString(`<t:Message><t:ItemId Id="src-1" ChangeKey="ck-s"/><t:Subject>Project Plan</t:Subject>`)
	b.WriteString(`<t:From>` + ewsMailbox(from) + `</t:From>`)
	if replyTo != "" {
		b.WriteString(`<t:ReplyTo>` + ewsMailbox(replyTo) + `</t:ReplyTo>`)
	}
	b.WriteString(`<t:ToRecipients>`)
	for _, addr := range to {
		b.WriteString(ewsMailbox(addr))
	}
	b.WriteString(`</t:ToRecipients><t:CcRecipients>`)
	for _, addr := range cc {
		b.WriteString(ewsMailbox(addr))
	}
	b.WriteString(`</t:CcRecipients><t:InternetMessageId>&lt;src1@example.test&gt;</t:InternetMessageId></t:Message>`)
	return b.String()
}

func TestMailSend_ReplyAllExpandsRecipientsWithoutSelf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		from    string
		replyTo string
		to, cc  []string
		wantTo  string
		wantCc  string
	}{
		{
			name:   "message from someone else drops self and keeps order",
			from:   "bob@example.test",
			to:     []string{"alice@example.test", "carol@example.test"},
			cc:     []string{"dave@example.test"},
			wantTo: "bob@example.test, carol@example.test",
			wantCc: "dave@example.test",
		},
		{
			name:   "message sent by self goes to the original recipients",
			from:   "alice@example.test",
			to:     []string{"bob@example.test"},
			cc:     []string{"carol@example.test"},
			wantTo: "bob@example.test",
			wantCc: "carol@example.test",
		},
		{
			name:    "self is matched case-insensitively in Reply-To, To and Cc",
			from:    "bob@example.test",
			replyTo: "Alice@Example.Test",
			to:      []string{"ALICE@example.test", "carol@example.test"},
			cc:      []string{"Alice@example.test"},
			wantTo:  "carol@example.test",
		},
		{
			name:   "duplicates collapse across To and Cc and keep the first role",
			from:   "bob@example.test",
			to:     []string{"BOB@example.test", "carol@example.test", "carol@example.test"},
			cc:     []string{"Carol@example.test", "dave@example.test", "dave@example.test"},
			wantTo: "bob@example.test, carol@example.test",
			wantCc: "dave@example.test",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mime, err := createReplyAllDraftMIME(t, replyAllSource(tc.from, tc.replyTo, tc.to, tc.cc))
			if err != nil {
				t.Fatalf("CreateReplyAllDraft: %v", err)
			}
			if got := mimeHeader(mime, "To"); got != tc.wantTo {
				t.Errorf("To = %q, want %q\n%s", got, tc.wantTo, mime)
			}
			if got := mimeHeader(mime, "Cc"); got != tc.wantCc {
				t.Errorf("Cc = %q, want %q\n%s", got, tc.wantCc, mime)
			}
		})
	}
}

func mimeHeader(mime, name string) string {
	for line := range strings.SplitSeq(mime, "\r\n") {
		if value, ok := strings.CutPrefix(line, name+": "); ok {
			return value
		}
	}
	return ""
}

func TestMailSend_ReplyAllWithNoOtherRecipientIsRejectedBeforeCreate(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	creates := 0
	_, err := runReplyAll(t, replyAllSource("alice@example.test", "", []string{"alice@example.test"}, nil), func() {
		mu.Lock()
		creates++
		mu.Unlock()
	})
	if !errors.Is(err, appmail.ErrSendRejected) {
		t.Fatalf("CreateReplyAllDraft error = %v, want ErrSendRejected", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if creates != 0 {
		t.Fatalf("CreateItem dispatched %d times for a reply-all with no recipient other than self", creates)
	}
}

func createReplyAllDraftMIME(t *testing.T, source string) (string, error) {
	t.Helper()
	var mu sync.Mutex
	var captured string
	_, err := runReplyAll(t, source, func() {}, func(mime string) {
		mu.Lock()
		captured = mime
		mu.Unlock()
	})
	mu.Lock()
	defer mu.Unlock()
	return captured, err
}

func runReplyAll(t *testing.T, source string, onCreate func(), onMIME ...func(string)) (domainshared.MessageID, error) {
	t.Helper()
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "GetItem":
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					source +
					`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "CreateItem":
			onCreate()
			if raw, err := base64.StdEncoding.DecodeString(extractXMLText(body, "MimeContent")); err == nil {
				for _, f := range onMIME {
					f(string(raw))
				}
			}
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages>` +
					`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="draft-out-1" ChangeKey="ck-do"/></t:Message>` +
					`</m:Items></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inboxFID, _ := domainshared.NewFolderID("inbox-id")
	srcID, _ := domainshared.NewMessageID("src-1")
	src := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, inboxFID), srcID)
	return prov.CreateReplyAllDraft(t.Context(), accountID, domainmail.NewReplyAllDraft(src, domainmail.NewPlainTextBody("Thanks")))
}
