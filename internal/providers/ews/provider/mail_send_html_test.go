package provider_test

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

const richFragment = "<p><b>Rich</b> text</p>"

// mimePart is one decoded leaf of a parsed message.
type mimePart struct {
	mediaType, disposition, content string
}

// parseMIME parses raw with net/mail and walks its multipart tree, returning
// the media types of each multipart level and the decoded leaves.
func parseMIME(t *testing.T, raw []byte) (structure []string, leaves []mimePart) {
	t.Helper()
	message, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("net/mail rejected the message: %v\n%s", err, raw)
	}
	var walk func(header map[string][]string, body io.Reader)
	walk = func(header map[string][]string, body io.Reader) {
		mediaType, params, err := mime.ParseMediaType(firstOf(header, "Content-Type"))
		if err != nil {
			t.Fatalf("Content-Type: %v", err)
		}
		if strings.HasPrefix(mediaType, "multipart/") {
			structure = append(structure, mediaType)
			reader := multipart.NewReader(body, params["boundary"])
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					return
				}
				if err != nil {
					t.Fatalf("multipart: %v", err)
				}
				walk(part.Header, part)
			}
		}
		if enc := firstOf(header, "Content-Transfer-Encoding"); enc != "base64" {
			t.Errorf("%s transfer encoding = %q, want base64", mediaType, enc)
		}
		encoded, _ := io.ReadAll(body)
		decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(encoded)), ""))
		if err != nil {
			t.Fatalf("%s is not base64: %v", mediaType, err)
		}
		leaves = append(leaves, mimePart{mediaType: mediaType, disposition: firstOf(header, "Content-Disposition"), content: string(decoded)})
	}
	walk(message.Header, message.Body)
	return structure, leaves
}

func firstOf(header map[string][]string, name string) string {
	for key, values := range header {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}

func TestBuildComposeMIME_HTMLAlternative(t *testing.T) {
	t.Parallel()
	raw := provider.BuildHTMLComposeMIMEForTest("me@example.test", "Hello", "Rich text", richFragment, true, nil)
	structure, leaves := parseMIME(t, raw)
	if len(structure) != 1 || structure[0] != "multipart/alternative" {
		t.Fatalf("structure = %v, want one multipart/alternative", structure)
	}
	if len(leaves) != 2 || leaves[0].mediaType != "text/plain" || leaves[1].mediaType != "text/html" {
		t.Fatalf("leaves = %+v, want text/plain then text/html", leaves)
	}
	if leaves[0].content != "Rich text" {
		t.Errorf("plain part = %q", leaves[0].content)
	}
	wantHTML := `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>` + richFragment + `</body></html>`
	if leaves[1].content != wantHTML {
		t.Errorf("html part = %q, want %q", leaves[1].content, wantHTML)
	}
	if !strings.Contains(string(raw), `boundary="einfachmail-alt-`) || !strings.Contains(string(raw), "charset=utf-8") {
		t.Errorf("headers lack the alternative boundary or the charset:\n%s", raw)
	}
}

func TestBuildComposeMIME_EmptyHTMLBodyStaysAlternative(t *testing.T) {
	t.Parallel()
	raw := provider.BuildHTMLComposeMIMEForTest("me@example.test", "Hello", "", "", true, nil)
	structure, leaves := parseMIME(t, raw)
	if len(structure) != 1 || structure[0] != "multipart/alternative" {
		t.Fatalf("structure = %v, want one multipart/alternative", structure)
	}
	if len(leaves) != 2 || leaves[0].mediaType != "text/plain" || leaves[1].mediaType != "text/html" {
		t.Fatalf("leaves = %+v, want text/plain then text/html", leaves)
	}
	wantHTML := `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body></body></html>`
	if leaves[1].content != wantHTML {
		t.Errorf("html part = %q, want %q", leaves[1].content, wantHTML)
	}
}

func TestBuildComposeMIME_HTMLWithAttachmentsNestsAlternative(t *testing.T) {
	t.Parallel()
	first, _ := domainmail.NewOutgoingAttachment("a.txt", "text/plain", []byte("alpha"))
	second, _ := domainmail.NewOutgoingAttachment("b.bin", "application/octet-stream", []byte{0, 1, 2})
	raw := provider.BuildHTMLComposeMIMEForTest("me@example.test", "Hello", "Rich text", richFragment, true, []domainmail.OutgoingAttachment{first, second})
	structure, leaves := parseMIME(t, raw)
	if len(structure) != 2 || structure[0] != "multipart/mixed" || structure[1] != "multipart/alternative" {
		t.Fatalf("structure = %v, want multipart/mixed containing multipart/alternative", structure)
	}
	if len(leaves) != 4 {
		t.Fatalf("leaves = %+v, want text, html and two attachments", leaves)
	}
	if leaves[0].mediaType != "text/plain" || leaves[1].mediaType != "text/html" {
		t.Errorf("alternative order = %s, %s", leaves[0].mediaType, leaves[1].mediaType)
	}
	if leaves[2].content != "alpha" || !strings.Contains(leaves[2].disposition, `filename=a.txt`) {
		t.Errorf("first attachment = %+v", leaves[2])
	}
	if leaves[3].content != "\x00\x01\x02" || !strings.Contains(leaves[3].disposition, "b.bin") {
		t.Errorf("second attachment = %+v", leaves[3])
	}
	for _, prefix := range []string{`boundary="einfachmail-mix-`, `boundary="einfachmail-alt-`} {
		if !strings.Contains(string(raw), prefix) {
			t.Errorf("message lacks %s", prefix)
		}
	}
}

func TestBuildComposeMIME_PlainTextPathsStayPlain(t *testing.T) {
	t.Parallel()
	raw := provider.BuildHTMLComposeMIMEForTest("me@example.test", "Hello", "Plain <b>text</b>", "", false, nil)
	structure, leaves := parseMIME(t, raw)
	if len(structure) != 0 || len(leaves) != 1 || leaves[0].mediaType != "text/plain" || leaves[0].content != "Plain <b>text</b>" {
		t.Fatalf("plain message = %v %+v", structure, leaves)
	}
	if strings.Contains(string(raw), "text/html") || strings.Contains(string(raw), "multipart") {
		t.Fatalf("a plain message gained HTML or multipart:\n%s", raw)
	}

	att, _ := domainmail.NewOutgoingAttachment("a.txt", "text/plain", []byte("alpha"))
	mixed := provider.BuildMultipartMixedMIMEForTest("me@example.test", "Hello", "", "Plain", []domainmail.OutgoingAttachment{att})
	structure, leaves = parseMIME(t, mixed)
	if len(structure) != 1 || structure[0] != "multipart/mixed" || len(leaves) != 2 || leaves[0].mediaType != "text/plain" {
		t.Fatalf("plain attachment message = %v %+v", structure, leaves)
	}
}

func TestCapabilitiesForVersion_SendHTMLNeedsExchange2007SP1(t *testing.T) {
	t.Parallel()
	for _, version := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2010, wire.Exchange2013, wire.Exchange2013SP1} {
		if !provider.CapabilitiesForVersion(version).Mail().Supports(domainaccount.MailActionSendHTML) {
			t.Errorf("version %v lacks SendHTML", version)
		}
	}
	older := provider.CapabilitiesForVersion(wire.Exchange2007SP1 - 1)
	if older.Mail().Supports(domainaccount.MailActionSendHTML) || !older.Mail().IsReadOnly() {
		t.Fatalf("a server before Exchange 2007 SP1 must be read-only without SendHTML: %v", older.Mail())
	}
}

// captureMIME answers the EWS calls of a send and records each CreateItem's MIME.
func captureMIME(t *testing.T) (*syntheticEWS, func() [][]byte) {
	t.Helper()
	var mu sync.Mutex
	var captured [][]byte
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "CreateItem":
			if encoded := extractXMLText(body, "MimeContent"); encoded != "" {
				if raw, err := base64.StdEncoding.DecodeString(encoded); err == nil {
					mu.Lock()
					captured = append(captured, raw)
					mu.Unlock()
				}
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
					`<t:From><t:Mailbox><t:Name>Bob</t:Name><t:EmailAddress>bob@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:From>` +
					`<t:InternetMessageId>&lt;src1@example.test&gt;</t:InternetMessageId>` +
					`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})
	return srv, func() [][]byte {
		mu.Lock()
		defer mu.Unlock()
		return append([][]byte(nil), captured...)
	}
}

func TestMailSend_HTMLBodiesGoOutAsMultipartAlternative(t *testing.T) {
	t.Parallel()
	srv, captured := captureMIME(t)
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	inboxFID, _ := domainshared.NewFolderID("inbox-id")
	srcID, _ := domainshared.NewMessageID("src-1")
	source := domainmail.NewReplySource(domainmail.NewFolderReference(accountID, inboxFID), srcID)
	rec, _ := domainmail.ParseRecipient("bob@example.test")
	subj, _ := domainmail.ParseSubject("Hello")
	rich, err := domainmail.NewHTMLOutgoingBody(richFragment, "Rich text")
	if err != nil {
		t.Fatal(err)
	}
	att, _ := domainmail.NewOutgoingAttachment("a.txt", "text/plain", []byte("alpha"))
	withAtt, err := domainmail.NewDraft(rec, subj, "").WithOutgoingBody(rich).WithAttachments([]domainmail.OutgoingAttachment{att})
	if err != nil {
		t.Fatal(err)
	}
	fwdRecs, _ := domainmail.NewRecipients([]domainmail.Recipient{rec})
	forward := domainmail.NewForwardDraft(source, fwdRecs, domainmail.NewPlainTextBody("")).WithOutgoingBody(rich)
	forwardSource := domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("<i>src</i>"))

	steps := []struct {
		name       string
		run        func() error
		wantStruct []string
		wantHTML   string
	}{
		{"send", func() error {
			return prov.SendMail(t.Context(), accountID, domainmail.NewDraft(rec, subj, "").WithOutgoingBody(rich))
		}, []string{"multipart/alternative"}, richFragment},
		{"send with attachment", func() error { return prov.SendMail(t.Context(), accountID, withAtt) },
			[]string{"multipart/mixed", "multipart/alternative"}, richFragment},
		{"reply", func() error {
			return prov.ReplyToMessage(t.Context(), accountID, domainmail.NewReplyDraft(source, "").WithOutgoingBody(rich))
		}, []string{"multipart/alternative"}, richFragment},
		{"reply all", func() error {
			_, err := prov.CreateReplyAllDraft(t.Context(), accountID, domainmail.NewReplyAllDraft(source, shownReplyAll(t), domainmail.NewPlainTextBody("")).WithOutgoingBody(rich))
			return err
		}, []string{"multipart/alternative"}, richFragment},
		{"forward", func() error {
			_, err := prov.CreateForwardDraft(t.Context(), accountID, forward.Compose(forwardSource))
			return err
		}, []string{"multipart/alternative"}, richFragment + "<hr><p><b>---------- Forwarded message ----------</b></p><pre>&lt;i&gt;src&lt;/i&gt;</pre>"},
	}
	for _, step := range steps {
		before := len(captured())
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		all := captured()
		if len(all) != before+1 {
			t.Fatalf("%s sent %d CreateItem requests, want exactly one", step.name, len(all)-before)
		}
		structure, leaves := parseMIME(t, all[before])
		if strings.Join(structure, ",") != strings.Join(step.wantStruct, ",") {
			t.Errorf("%s structure = %v, want %v", step.name, structure, step.wantStruct)
		}
		if len(leaves) < 2 || leaves[0].mediaType != "text/plain" || leaves[1].mediaType != "text/html" {
			t.Fatalf("%s leaves = %+v", step.name, leaves)
		}
		if !strings.Contains(leaves[1].content, "<body>"+step.wantHTML+"</body>") {
			t.Errorf("%s html = %q, want body %q", step.name, leaves[1].content, step.wantHTML)
		}
	}
}
