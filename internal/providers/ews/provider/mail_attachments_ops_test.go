package provider_test

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"strings"
	"sync/atomic"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
	"einfach-mail/internal/providers/ews/wire"
)

func TestCapabilitiesForVersion_SendAttachments(t *testing.T) {
	t.Parallel()
	if provider.CapabilitiesForVersion(wire.Exchange2007SP1 - 1).Mail().Supports(domainaccount.MailActionSendAttachments) {
		t.Fatal("pre-2007 SP1 must not support MailActionSendAttachments")
	}
	for _, v := range []wire.Version{wire.Exchange2007SP1, wire.Exchange2010SP2, wire.Exchange2013SP1} {
		if !provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSendAttachments) {
			t.Errorf("version %v missing MailActionSendAttachments", v)
		}
	}
}

func TestEWSListAndDownloadAttachments(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "GetItem":
			if strings.Contains(body, `Id="msg-many"`) {
				var sb strings.Builder
				for i := range domainmail.MaxListedAttachments + 1 {
					fmt.Fprintf(&sb, `<t:FileAttachment><t:AttachmentId Id="a-%d"/><t:Name>f.txt</t:Name><t:ContentType>text/plain</t:ContentType><t:Size>1</t:Size></t:FileAttachment>`, i)
				}
				return http.StatusOK, srv.envelope(
					`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
						`<t:Message><t:ItemId Id="msg-many" ChangeKey="ck1"/><t:Attachments>` + sb.String() + `</t:Attachments></t:Message>` +
						`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
				)
			}
			return http.StatusOK, srv.envelope(
				`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
					`<t:Message><t:ItemId Id="msg-1" ChangeKey="ck-1"/><t:Attachments>` +
					`<t:FileAttachment><t:AttachmentId Id="att-photo"/><t:Name>photo.jpg</t:Name><t:ContentType>image/jpeg</t:ContentType><t:Size>10</t:Size><t:IsContactPhoto>true</t:IsContactPhoto></t:FileAttachment>` +
					`<t:FileAttachment><t:AttachmentId Id="att-1"/><t:Name>../plan.pdf</t:Name><t:ContentType>APPLICATION/PDF; name=x</t:ContentType><t:Size>7</t:Size><t:IsInline>false</t:IsInline></t:FileAttachment>` +
					`<t:ItemAttachment><t:AttachmentId Id="att-2"/><t:Name>nested.eml</t:Name><t:Size>bad</t:Size></t:ItemAttachment>` +
					`<t:ReferenceAttachment><t:AttachmentId Id="att-3"/><t:Name>cloud.docx</t:Name></t:ReferenceAttachment>` +
					`</t:Attachments></t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
			)
		case "GetAttachment":
			switch {
			case strings.Contains(body, `Id="att-1"`):
				return http.StatusOK, srv.envelope(
					`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>` +
						`<t:FileAttachment><t:AttachmentId Id="att-1" RootItemId="msg-1"/><t:Name>plan.pdf</t:Name><t:Content>` +
						base64.StdEncoding.EncodeToString([]byte("%PDF-1.7")) +
						`</t:Content></t:FileAttachment></m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
				)
			case strings.Contains(body, `Id="att-wrong-root"`):
				return http.StatusOK, srv.envelope(
					`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>` +
						`<t:FileAttachment><t:AttachmentId Id="att-wrong-root" RootItemId="other-msg"/><t:Name>plan.pdf</t:Name><t:Content>QQ==</t:Content></t:FileAttachment>` +
						`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
				)
			case strings.Contains(body, `Id="att-item"`):
				return http.StatusOK, srv.envelope(
					`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>` +
						`<t:ItemAttachment><t:AttachmentId Id="att-item" RootItemId="msg-1"/><t:Name>nested</t:Name></t:ItemAttachment>` +
						`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
				)
			case strings.Contains(body, `Id="att-invalid"`):
				return http.StatusOK, srv.envelope(
					`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorInvalidAttachmentId</m:ResponseCode></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
				)
			case strings.Contains(body, `Id="att-huge"`):
				huge := base64.StdEncoding.EncodeToString(make([]byte, int(domainmail.MaxAttachmentDownloadBytes)+3))
				return http.StatusOK, srv.envelope(
					`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>` +
						`<t:FileAttachment><t:AttachmentId Id="att-huge" RootItemId="msg-1"/><t:Name>huge.bin</t:Name><t:Content>` + huge + `</t:Content></t:FileAttachment>` +
						`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
				)
			}
		}
		return base(action, reqVersion, body)
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	folderID, _ := domainshared.NewFolderID("inbox")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID, _ := domainshared.NewMessageID("msg-1")

	list, err := prov.ListMessageAttachments(t.Context(), folder, msgID)
	if err != nil {
		t.Fatalf("ListMessageAttachments: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("len(list) = %d, want 3 (contact photo skipped)", len(list))
	}
	if list[0].Name() != "plan.pdf" || list[0].ContentType() != "application/pdf" || list[0].Kind() != domainmail.AttachmentKindFile {
		t.Fatalf("att 0 = name:%q ct:%q kind:%v", list[0].Name(), list[0].ContentType(), list[0].Kind())
	}
	if list[1].Kind() != domainmail.AttachmentKindItem || list[1].Size().IsSome() {
		t.Fatalf("att 1 = kind:%v sizeSome:%v", list[1].Kind(), list[1].Size().IsSome())
	}
	if list[2].Kind() != domainmail.AttachmentKindReference {
		t.Fatalf("att 2 kind = %v, want Reference", list[2].Kind())
	}

	manyID, _ := domainshared.NewMessageID("msg-many")
	if _, err := prov.ListMessageAttachments(t.Context(), folder, manyID); !errors.Is(err, appshared.ErrResourceLimitExceeded) {
		t.Fatalf("over limit err = %v, want ErrResourceLimitExceeded", err)
	}

	att1, _ := domainmail.NewAttachmentID("att-1")
	got, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, att1)
	if err != nil || string(got) != "%PDF-1.7" {
		t.Fatalf("DownloadMessageAttachment = %q, %v", got, err)
	}

	attWrongRoot, _ := domainmail.NewAttachmentID("att-wrong-root")
	if _, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attWrongRoot); !errors.Is(err, appshared.ErrInvalidResponse) {
		t.Fatalf("wrong root err = %v, want ErrInvalidResponse", err)
	}

	attItem, _ := domainmail.NewAttachmentID("att-item")
	if _, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attItem); !errors.Is(err, appmail.ErrAttachmentNotDownloadable) {
		t.Fatalf("item attachment err = %v, want ErrAttachmentNotDownloadable", err)
	}

	attInvalid, _ := domainmail.NewAttachmentID("att-invalid")
	if _, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attInvalid); !errors.Is(err, appmail.ErrAttachmentNotFound) {
		t.Fatalf("invalid attachment id err = %v, want ErrAttachmentNotFound", err)
	}

	attHuge, _ := domainmail.NewAttachmentID("att-huge")
	if _, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attHuge); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("huge attachment err = %v, want ErrAttachmentTooLarge", err)
	}
}

func TestEWSSendMailMultipartMixedAndErrors(t *testing.T) {
	t.Parallel()
	var capturedMIME []byte
	var createCalls atomic.Int32
	var mode atomic.Int32 // 0 = ok, 1 = ErrorMessageSizeExceeded, 2 = HTTP 500, 3/4 = message-level timeout/server fault
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		if action == "CreateItem" {
			createCalls.Add(1)
			switch mode.Load() {
			case 1:
				return http.StatusOK, srv.envelope(
					`<m:CreateItemResponse><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorMessageSizeExceeded</m:ResponseCode></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
				)
			case 2:
				return http.StatusInternalServerError, `internal error`
			case 3, 4:
				code := "ErrorTimeoutExpired"
				if mode.Load() == 4 {
					code = "ErrorInternalServerError"
				}
				return http.StatusOK, srv.envelope(
					`<m:CreateItemResponse><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Error"><m:ResponseCode>` + code + `</m:ResponseCode></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
				)
			}
			// Extract MimeContent base64 from SOAP XML
			var env struct {
				Body struct {
					CreateItem struct {
						Items struct {
							Message struct {
								MimeContent string `xml:"MimeContent"`
							} `xml:"Message"`
						} `xml:"Items"`
					} `xml:"CreateItem"`
				} `xml:"Body"`
			}
			if err := xml.Unmarshal([]byte(body), &env); err == nil {
				capturedMIME, _ = base64.StdEncoding.DecodeString(strings.TrimSpace(env.Body.CreateItem.Items.Message.MimeContent))
			}
			return http.StatusOK, srv.envelope(
				`<m:CreateItemResponse><m:ResponseMessages><m:CreateItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items/></m:CreateItemResponseMessage></m:ResponseMessages></m:CreateItemResponse>`,
			)
		}
		return base(action, reqVersion, body)
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	rec, _ := domainmail.ParseRecipient("bob@example.test")
	subj, _ := domainmail.ParseSubject("Quarterly Report")
	att1, _ := domainmail.NewOutgoingAttachment("../report.pdf", "application/pdf", []byte("%PDF-content"))
	att2, _ := domainmail.NewOutgoingAttachment("notes.txt", "text/plain", []byte("hello-notes"))
	draft, err := domainmail.NewDraft(rec, subj, "Please review.").WithAttachments([]domainmail.OutgoingAttachment{att1, att2})
	if err != nil {
		t.Fatalf("WithAttachments: %v", err)
	}

	if err := prov.SendMail(t.Context(), accountID, draft); err != nil {
		t.Fatalf("SendMail multipart: %v", err)
	}
	if createCalls.Load() != 1 {
		t.Fatalf("createCalls = %d, want 1", createCalls.Load())
	}

	parsed, err := mail.ReadMessage(bytes.NewReader(capturedMIME))
	if err != nil {
		t.Fatalf("mail.ReadMessage: %v\nraw:\n%s", err, capturedMIME)
	}
	mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/mixed" || params["boundary"] == "" {
		t.Fatalf("Content-Type = %q (%v)", parsed.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(parsed.Body, params["boundary"])

	// Part 1: text/plain
	p1, err := mr.NextPart()
	if err != nil {
		t.Fatalf("part 1: %v", err)
	}
	p1Raw, _ := io.ReadAll(p1)
	p1Decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(p1Raw), "\r", ""), "\n", ""))
	if err != nil || string(p1Decoded) != "Please review." {
		t.Fatalf("part 1 decoded = %q, %v", p1Decoded, err)
	}

	// Part 2: report.pdf
	p2, err := mr.NextPart()
	if err != nil {
		t.Fatalf("part 2: %v", err)
	}
	if p2.Header.Get("Content-Type") != "application/pdf" || !strings.Contains(p2.Header.Get("Content-Disposition"), "report.pdf") {
		t.Fatalf("part 2 headers: ct=%q disp=%q", p2.Header.Get("Content-Type"), p2.Header.Get("Content-Disposition"))
	}
	p2Raw, _ := io.ReadAll(p2)
	p2Decoded, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(p2Raw), "\r", ""), "\n", ""))
	if string(p2Decoded) != "%PDF-content" {
		t.Fatalf("part 2 decoded = %q", p2Decoded)
	}

	// Part 3: notes.txt
	p3, err := mr.NextPart()
	if err != nil {
		t.Fatalf("part 3: %v", err)
	}
	p3Raw, _ := io.ReadAll(p3)
	p3Decoded, _ := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(p3Raw), "\r", ""), "\n", ""))
	if string(p3Decoded) != "hello-notes" {
		t.Fatalf("part 3 decoded = %q", p3Decoded)
	}

	// ErrorMessageSizeExceeded maps to ErrAttachmentTooLarge and ErrSendRejected.
	mode.Store(1)
	err = prov.SendMail(t.Context(), accountID, draft)
	if !errors.Is(err, appmail.ErrAttachmentTooLarge) || !errors.Is(err, appmail.ErrSendRejected) {
		t.Fatalf("ErrorMessageSizeExceeded err = %v, want ErrAttachmentTooLarge & ErrSendRejected", err)
	}

	// HTTP 500 post-dispatch maps to ErrSendOutcomeUnknown without retry.
	createCalls.Store(0)
	mode.Store(2)
	err = prov.SendMail(t.Context(), accountID, draft)
	if !errors.Is(err, appmail.ErrSendOutcomeUnknown) {
		t.Fatalf("HTTP 500 err = %v, want ErrSendOutcomeUnknown", err)
	}
	if createCalls.Load() != 1 {
		t.Fatalf("HTTP 500 retried: calls = %d, want 1", createCalls.Load())
	}

	// An HTTP 200 SOAP response carrying a timeout or server fault is not a definite
	// rejection: the outcome is unknown and must keep the pending-send marker.
	for _, tc := range []struct {
		name string
		mode int32
	}{{"ErrorTimeoutExpired", 3}, {"ErrorInternalServerError", 4}} {
		createCalls.Store(0)
		mode.Store(tc.mode)
		err = prov.SendMail(t.Context(), accountID, draft)
		if !errors.Is(err, appmail.ErrSendOutcomeUnknown) || errors.Is(err, appmail.ErrSendRejected) {
			t.Fatalf("%s err = %v, want ErrSendOutcomeUnknown and not ErrSendRejected", tc.name, err)
		}
		if createCalls.Load() != 1 {
			t.Fatalf("%s retried: calls = %d, want 1", tc.name, createCalls.Load())
		}
	}
}

func TestMapSendResponseErrorKeepsTimeoutAndServerFaultUnknown(t *testing.T) {
	t.Parallel()
	for _, code := range []string{wire.CodeTimeoutExpired, wire.CodeInternalServerError} {
		err := provider.MapSendResponseErrorForTest(&wire.ResponseError{Code: code})
		if !errors.Is(err, appmail.ErrSendOutcomeUnknown) || errors.Is(err, appmail.ErrSendRejected) {
			t.Errorf("%s -> %v, want ErrSendOutcomeUnknown and not ErrSendRejected", code, err)
		}
	}
	err := provider.MapSendResponseErrorForTest(&wire.ResponseError{Code: "ErrorInvalidRecipients"})
	if !errors.Is(err, appmail.ErrSendRejected) || errors.Is(err, appmail.ErrSendOutcomeUnknown) {
		t.Errorf("ErrorInvalidRecipients -> %v, want ErrSendRejected only", err)
	}
}

func TestBuildMultipartMixedMIMEHeaderInjectionAndBase64Framing(t *testing.T) {
	t.Parallel()
	// 114 raw bytes encode to exactly 152 base64 characters: two full 76 character lines.
	payload := bytes.Repeat([]byte{0xAB}, 114)
	att, err := domainmail.NewOutgoingAttachment("data.bin", "application/octet-stream", payload)
	if err != nil {
		t.Fatal(err)
	}
	raw := provider.BuildMultipartMixedMIMEForTest(
		"alice@example.test\nBcc: evil@example.test",
		"Subject",
		"<id@example.test>\nX-Injected: yes",
		"body",
		[]domainmail.OutgoingAttachment{att},
	)

	// A bare CR must not survive either: only the CRLF line endings of the builder may.
	crRaw := provider.BuildMultipartMixedMIMEForTest("alice@example.test\rBcc: evil@example.test", "Subject", "", "body", []domainmail.OutgoingAttachment{att})
	if bytes.Contains(crRaw, []byte("\rBcc:")) || bytes.Contains(crRaw, []byte("\nBcc:")) {
		t.Fatal("bare CR in a header value injected a header line")
	}

	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	for _, injected := range []string{"Bcc", "X-Injected"} {
		if v := parsed.Header.Get(injected); v != "" {
			t.Fatalf("LF in a header value injected %s: %q", injected, v)
		}
	}
	if from := parsed.Header.Get("From"); !strings.Contains(from, "alice@example.test") || strings.ContainsAny(from, "\r\n") {
		t.Fatalf("From = %q, want LF replaced by a space", from)
	}
	if got := parsed.Header.Get("In-Reply-To"); got != "<id@example.test> X-Injected: yes" {
		t.Fatalf("In-Reply-To = %q, want LF replaced by a space", got)
	}

	_, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(parsed.Body, params["boundary"])
	if _, err := mr.NextPart(); err != nil {
		t.Fatalf("text part: %v", err)
	}
	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("attachment part: %v", err)
	}
	body, _ := io.ReadAll(part)
	lines := strings.Split(strings.TrimSuffix(string(body), "\r\n"), "\r\n")
	if len(lines) != 2 || len(lines[0]) != 76 || len(lines[1]) != 76 {
		t.Fatalf("base64 lines = %d (lengths %v), want two lines of exactly 76", len(lines), lineLengths(lines))
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.Join(lines, ""))
	if err != nil || !bytes.Equal(decoded, payload) {
		t.Fatalf("attachment round trip failed: %v", err)
	}
}

func lineLengths(lines []string) []int {
	out := make([]int, len(lines))
	for i, l := range lines {
		out[i] = len(l)
	}
	return out
}

func TestEWSDownloadAttachmentPostDecodeSizeLimit(t *testing.T) {
	t.Parallel()
	max := int(domainmail.MaxAttachmentDownloadBytes)
	// 25 MiB + 1 byte encodes to exactly EncodedLen(25 MiB) characters, so only the
	// post-decode length check can reject it.
	over := base64.StdEncoding.EncodeToString(make([]byte, max+1))
	if len(over) != base64.StdEncoding.EncodedLen(max) {
		t.Fatalf("test setup: encoded len %d != EncodedLen(max) %d", len(over), base64.StdEncoding.EncodedLen(max))
	}
	exact := base64.StdEncoding.EncodeToString(make([]byte, max))

	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2013SP1, false, func(action, reqVersion, body string) (int, string) {
		if action == "GetAttachment" {
			content := exact
			if strings.Contains(body, `Id="att-over"`) {
				content = over
			}
			return http.StatusOK, srv.envelope(
				`<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Attachments>` +
					`<t:FileAttachment><t:AttachmentId Id="att" RootItemId="msg-1"/><t:Name>big.bin</t:Name><t:Content>` + content + `</t:Content></t:FileAttachment>` +
					`</m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`,
			)
		}
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	folderID, _ := domainshared.NewFolderID("inbox")
	folder := domainmail.NewFolderReference(accountID, folderID)
	msgID, _ := domainshared.NewMessageID("msg-1")

	attOver, _ := domainmail.NewAttachmentID("att-over")
	if _, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attOver); !errors.Is(err, appmail.ErrAttachmentTooLarge) {
		t.Fatalf("25 MiB + 1 byte err = %v, want ErrAttachmentTooLarge", err)
	}
	attExact, _ := domainmail.NewAttachmentID("att-exact")
	got, err := prov.DownloadMessageAttachment(t.Context(), folder, msgID, attExact)
	if err != nil || len(got) != max {
		t.Fatalf("exactly 25 MiB = %d bytes, %v; want accepted", len(got), err)
	}
}
