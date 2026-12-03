package wire

import (
	"errors"
	"testing"
	"time"
)

func TestEncodeRequest_HeaderAndNamespaces(t *testing.T) {
	t.Parallel()
	xml := encode(t, GetFolder{IDs: CoreFolderIDs}, Exchange2010SP1)
	assertOrder(t, xml,
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<Envelope xmlns="http://schemas.xmlsoap.org/soap/envelope/">`,
		`<RequestServerVersion xmlns="http://schemas.microsoft.com/exchange/services/2006/types" Version="Exchange2010_SP1">`,
		`<GetFolder xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">`,
		`<BaseShape xmlns="http://schemas.microsoft.com/exchange/services/2006/types">IdOnly</BaseShape>`,
		`<ExtendedFieldURI xmlns="http://schemas.microsoft.com/exchange/services/2006/types" PropertyTag="0x10f4" PropertyType="Boolean">`,
		`<FolderIds><DistinguishedFolderId xmlns="http://schemas.microsoft.com/exchange/services/2006/types" Id="msgfolderroot">`,
		`Id="junkemail"`,
	)
	assertAbsent(t, xml, "TimeZoneContext", `Id="archive"`)
}

func TestEncodeRequest_VersionGate(t *testing.T) {
	t.Parallel()
	_, err := EncodeRequest(MarkAsJunk{IsJunk: true, IDs: ItemIDs{ItemID{ID: "a"}}}, Exchange2010SP2)
	var verr *VersionError
	if !errors.As(err, &verr) || !errors.Is(err, ErrUnsupportedVersion) || verr.Required != Exchange2013 {
		t.Fatalf("err = %v, want VersionError requiring Exchange2013", err)
	}
}

func TestEncodeRequest_TimeZoneContextFrom2010(t *testing.T) {
	t.Parallel()
	op := CreateCalendarItem{Event: CalendarEvent{
		Subject:  "Synthetic",
		Start:    time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC),
		End:      time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC),
		TimeZone: "W. Europe Standard Time",
	}}
	assertOrder(t, encode(t, op, Exchange2010),
		`<TimeZoneContext xmlns="http://schemas.microsoft.com/exchange/services/2006/types"><TimeZoneDefinition Id="W. Europe Standard Time">`)
	assertAbsent(t, encode(t, op, Exchange2007SP1), "TimeZoneContext", "StartTimeZone")
}

func TestDecodeResponse_ServerVersionAndPayload(t *testing.T) {
	t.Parallel()
	body := `<m:GetFolderResponse><m:ResponseMessages>` +
		`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
		`<m:Folders><t:Folder><t:FolderId Id="f1" ChangeKey="ck"/><t:DisplayName>Inbox</t:DisplayName></t:Folder></m:Folders>` +
		`</m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`
	resp, meta, err := DecodeResponse[FolderResponse](soapResponse(body))
	if err != nil {
		t.Fatal(err)
	}
	if meta.ServerVersion == nil || meta.ServerVersion.Negotiated() != Exchange2013SP1 || meta.Throttle != nil {
		t.Fatalf("meta = %+v", meta)
	}
	msg, err := resp.Messages.Single()
	if err != nil || msg.Err() != nil {
		t.Fatalf("message: %v %v", err, msg.Err())
	}
	if f := msg.Folders.Items[0]; f.FolderID.ID != "f1" || f.FolderID.ChangeKey != "ck" || f.DisplayName != "Inbox" {
		t.Fatalf("folder = %+v", f)
	}
}

func TestDecodeResponse_FaultWithoutHeader(t *testing.T) {
	t.Parallel()
	data := []byte(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">` +
		`<s:Body><s:Fault><faultcode xmlns:a="http://schemas.microsoft.com/exchange/services/2006/types">a:ErrorServerBusy</faultcode>` +
		`<faultstring xml:lang="en-US">The server cannot service this request right now.</faultstring>` +
		`<detail><e:ResponseCode xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">ErrorServerBusy</e:ResponseCode>` +
		`<e:Message xmlns:e="http://schemas.microsoft.com/exchange/services/2006/errors">busy</e:Message>` +
		`<t:MessageXml xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"><t:Value Name="BackOffMilliseconds">1500</t:Value></t:MessageXml>` +
		`</detail></s:Fault></s:Body></s:Envelope>`)
	_, meta, err := DecodeResponse[FolderResponse](data)
	var fault *SoapFault
	if !errors.As(err, &fault) {
		t.Fatalf("err = %v, want SoapFault", err)
	}
	if fault.FaultCode != "ErrorServerBusy" || fault.Code() != CodeServerBusy || fault.MessageXML.BackOff() != 1500*time.Millisecond {
		t.Fatalf("fault = %+v", fault)
	}
	if meta.ServerVersion != nil || meta.Throttle == nil || meta.Throttle.BackOff != 1500*time.Millisecond {
		t.Fatalf("meta = %+v", meta)
	}
	if !HasCode(err, CodeServerBusy) {
		t.Fatal("HasCode must see fault response codes")
	}
}

func TestDecodeResponse_FaultCodeWithoutDetail(t *testing.T) {
	t.Parallel()
	data := []byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>` +
		`<faultcode xmlns:a="x">a:ErrorInvalidServerVersion</faultcode><faultstring>bad</faultstring></s:Fault></s:Body></s:Envelope>`)
	_, meta, err := DecodeResponse[FolderResponse](data)
	if !HasCode(err, CodeInvalidServerVersion) || meta.Throttle != nil {
		t.Fatalf("err = %v meta = %+v", err, meta)
	}
}

func TestDecodeResponse_HTTP200Throttle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		class string
		code  string
		want  bool
	}{
		{name: "server busy error", class: "Error", code: CodeServerBusy, want: true},
		{name: "internal server error", class: "Error", code: CodeInternalServerError, want: true},
		{name: "warning never throttles", class: "Warning", code: CodeServerBusy},
		{name: "ordinary error", class: "Error", code: CodeItemNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="` + tt.class + `">` +
				`<m:MessageText>x</m:MessageText><m:ResponseCode>` + tt.code + `</m:ResponseCode>` +
				`<m:MessageXml><t:Value Name="BackOffMilliseconds">250</t:Value></m:MessageXml>` +
				`</m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`
			_, meta, err := DecodeResponse[ItemResponse](soapResponse(body))
			if err != nil {
				t.Fatal(err)
			}
			if got := meta.Throttle != nil; got != tt.want {
				t.Fatalf("throttle = %+v, want %v", meta.Throttle, tt.want)
			}
			if tt.want && meta.Throttle.BackOff != 250*time.Millisecond {
				t.Fatalf("backoff = %v", meta.Throttle.BackOff)
			}
		})
	}
}

func TestDecodeResponse_SanitizesIllegalCharacterReferences(t *testing.T) {
	t.Parallel()
	body := `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success">` +
		`<m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="i"/>` +
		`<t:Subject>a&#x0;b&#0;c&#x1F;d&#x9;e&amp;#x0;f` + "\x01" + `</t:Subject></t:Message></m:Items>` +
		`</m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`
	resp := decode[ItemResponse](t, body)
	if got := resp.Messages.Items[0].Items.Items[0].Subject; got != "abcd\te&#x0;f" {
		t.Fatalf("subject = %q", got)
	}
}

func TestDecodeResponse_RejectsNonSOAP(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"<html><body>Outlook Web App</body></html>", "", `<s:Envelope xmlns:s="x"><s:Body/></s:Envelope>`} {
		if _, _, err := DecodeResponse[FolderResponse]([]byte(data)); !errors.Is(err, ErrMalformedResponse) {
			t.Fatalf("DecodeResponse(%q) err = %v", data, err)
		}
	}
}

func TestResponseMessage_WarningIsNonFatal(t *testing.T) {
	t.Parallel()
	m := ResponseMessage{Class: ClassWarning, Code: "ErrorNameResolutionMultipleResults"}
	if m.Err() != nil || m.Warning() == nil || m.Warning().Code != "ErrorNameResolutionMultipleResults" {
		t.Fatalf("warning handling: %v %+v", m.Err(), m.Warning())
	}
	if (ResponseMessage{Class: ClassError, Code: "ErrorAccessDenied", Text: "private"}).Err().Error() != "ews response error: ErrorAccessDenied" {
		t.Fatal("error text must carry only the code")
	}
}

func TestMessageXML_BackOffCapped(t *testing.T) {
	t.Parallel()
	x := MessageXML{Values: []MessageValue{{Name: "BackOffMilliseconds", Value: "99999999999"}}}
	if x.BackOff() != MaxBackOff {
		t.Fatalf("BackOff = %v", x.BackOff())
	}
}
