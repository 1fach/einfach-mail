package provider_test

import (
	"encoding/base64"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
)

func ewsMailbox(address string) string {
	return `<t:Mailbox><t:EmailAddress>` + address + `</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox>`
}

// replyAllSource builds a synthetic source message GetItem response. The
// connected synthetic account owns alice@example.test.
func replyAllSource(from, replyTo string, to, cc []string, hasAttachments bool) string {
	var b strings.Builder
	b.WriteString(`<t:Message><t:ItemId Id="src-1" ChangeKey="ck-s"/><t:Subject>Project Plan</t:Subject>`)
	b.WriteString(`<t:HasAttachments>` + map[bool]string{true: "true", false: "false"}[hasAttachments] + `</t:HasAttachments>`)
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

type replyAllFixture struct {
	prov      *provider.Provider
	accountID domainshared.AccountID
	source    domainmail.ReplySource

	mu      sync.Mutex
	actions []string
	mime    string
}

func newReplyAllFixture(t *testing.T, sourceXML string) *replyAllFixture {
	t.Helper()
	f := &replyAllFixture{}
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "GetItem":
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages>` +
					`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					sourceXML +
					`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "CreateItem":
			f.mu.Lock()
			f.actions = append(f.actions, action)
			if raw, err := base64.StdEncoding.DecodeString(extractXMLText(body, "MimeContent")); err == nil {
				f.mime = string(raw)
			}
			f.mu.Unlock()
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages>` +
					`<m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="draft-out-1" ChangeKey="ck-do"/></t:Message>` +
					`</m:Items></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
			)
		default:
			f.mu.Lock()
			f.actions = append(f.actions, action)
			f.mu.Unlock()
			return base(action, reqVersion, body)
		}
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inboxFID, _ := domainshared.NewFolderID("inbox-id")
	srcID, _ := domainshared.NewMessageID("src-1")
	f.prov, f.accountID = prov, accountID
	f.source = domainmail.NewReplySource(domainmail.NewFolderReference(accountID, inboxFID), srcID)
	return f
}

func parseRecipients(t *testing.T, values ...string) []domainmail.Recipient {
	t.Helper()
	var out []domainmail.Recipient
	for _, v := range values {
		r, err := domainmail.ParseRecipient(v)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func mimeHeader(mime, name string) string {
	for line := range strings.SplitSeq(mime, "\r\n") {
		if value, ok := strings.CutPrefix(line, name+": "); ok {
			return value
		}
	}
	return ""
}

func TestMailSend_ReadReplyContextReportsAddressingAndDroppedAttachments(t *testing.T) {
	t.Parallel()
	self := parseRecipients(t, "alice@example.test")[0]
	for _, hasAttachments := range []bool{true, false} {
		f := newReplyAllFixture(t, replyAllSource("bob@example.test", "lists@example.test",
			[]string{"alice@example.test", "carol@example.test"}, []string{"dave@example.test"}, hasAttachments))
		got, err := f.prov.ReadReplyContext(t.Context(), f.accountID, f.source)
		if err != nil {
			t.Fatalf("ReadReplyContext: %v", err)
		}
		recipients, err := got.Addressing().ReplyAll(self)
		if err != nil {
			t.Fatalf("ReplyAll: %v", err)
		}
		var to, cc []string
		for _, r := range recipients.To() {
			to = append(to, r.Value())
		}
		for _, r := range recipients.Cc() {
			cc = append(cc, r.Value())
		}
		if !slices.Equal(to, []string{"lists@example.test", "carol@example.test"}) || !slices.Equal(cc, []string{"dave@example.test"}) {
			t.Errorf("To=%q Cc=%q", to, cc)
		}
		if got.ForwardOmitsAttachments() != hasAttachments {
			t.Errorf("ForwardOmitsAttachments = %v, want %v: the EWS forward is plain-text MIME and drops attachments", got.ForwardOmitsAttachments(), hasAttachments)
		}
	}
}

// An unknown HasAttachments must not hide the notice: the source may have
// attachments that the plain-text forward drops, so only a known false is quiet.
func TestMailSend_ReadReplyContextFailsClosedOnUnknownAttachments(t *testing.T) {
	t.Parallel()
	known := `<t:HasAttachments>false</t:HasAttachments>`
	for name, replacement := range map[string]string{
		"missing":     ``,
		"empty":       `<t:HasAttachments/>`,
		"invalid":     `<t:HasAttachments>maybe</t:HasAttachments>`,
		"wrong case":  `<t:HasAttachments>TRUE</t:HasAttachments>`,
		"known false": known,
		"known 0":     `<t:HasAttachments>0</t:HasAttachments>`,
		"known true":  `<t:HasAttachments>true</t:HasAttachments>`,
		"known 1":     `<t:HasAttachments>1</t:HasAttachments>`,
	} {
		wantNotice := name != "known false" && name != "known 0"
		source := strings.Replace(
			replyAllSource("bob@example.test", "", []string{"alice@example.test"}, nil, false),
			known, replacement, 1)
		f := newReplyAllFixture(t, source)
		got, err := f.prov.ReadReplyContext(t.Context(), f.accountID, f.source)
		if err != nil {
			t.Fatalf("%s: ReadReplyContext: %v", name, err)
		}
		if got.ForwardOmitsAttachments() != wantNotice {
			t.Errorf("%s: ForwardOmitsAttachments = %v, want %v", name, got.ForwardOmitsAttachments(), wantNotice)
		}
	}
}

func TestMailSend_CreateReplyAllDraftUsesExactlyTheGivenRecipients(t *testing.T) {
	t.Parallel()
	// The source names other people. Only the shown set may be addressed.
	f := newReplyAllFixture(t, replyAllSource("bob@example.test", "", []string{"alice@example.test", "mallory@example.test"}, []string{"eve@example.test"}, false))
	recipients, err := domainmail.NewReplyAllRecipients(parseRecipients(t, "bob@example.test", "carol@example.test"), parseRecipients(t, "dave@example.test"))
	if err != nil {
		t.Fatal(err)
	}
	draft := domainmail.NewReplyAllDraft(f.source, recipients, domainmail.NewPlainTextBody("Thanks"))

	id, err := f.prov.CreateReplyAllDraft(t.Context(), f.accountID, draft)
	if err != nil || id.Value() != "draft-out-1" {
		t.Fatalf("CreateReplyAllDraft = %v, %v", id, err)
	}
	f.mu.Lock()
	mime := f.mime
	f.mu.Unlock()
	if got := mimeHeader(mime, "To"); got != "bob@example.test, carol@example.test" {
		t.Errorf("To = %q", got)
	}
	if got := mimeHeader(mime, "Cc"); got != "dave@example.test" {
		t.Errorf("Cc = %q", got)
	}
	if strings.Contains(mime, "mallory@") || strings.Contains(mime, "eve@") {
		t.Errorf("MIME addresses someone outside the shown set:\n%s", mime)
	}

	before := len(f.actionsSnapshot())
	if err := f.prov.SetReplyAllDraftRecipients(t.Context(), f.accountID, id, recipients); err != nil {
		t.Fatalf("SetReplyAllDraftRecipients: %v", err)
	}
	if len(f.actionsSnapshot()) != before {
		t.Error("the EWS draft already carries the shown set, so confirming it must not dispatch another request")
	}
}

func (f *replyAllFixture) actionsSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.actions)
}
