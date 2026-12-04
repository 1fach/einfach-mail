package autodiscover

import (
	"errors"
	"strings"
	"testing"
)

func settingsDoc(responseNS, protocols string) string {
	return `<?xml version="1.0" encoding="utf-8"?><Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006">` +
		`<Response` + responseNS + `><User><DisplayName>Synthetic</DisplayName></User><Account><AccountType>email</AccountType>` +
		`<Action>settings</Action>` + protocols + `</Account></Response></Autodiscover>`
}

const outlookXMLNS = ` xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a"`

func TestEncodeRequest(t *testing.T) {
	t.Parallel()
	got, err := encodeRequest("a&b@example.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<Autodiscover xmlns="` + requestNS + `"><Request>`,
		`<EMailAddress>a&amp;b@example.test</EMailAddress>`,
		`<AcceptableResponseSchema>` + outlookNS + `</AcceptableResponseSchema>`,
	} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("%q missing in %s", want, got)
		}
	}
}

func TestParseResponse_SelectsEWSURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, doc, want string
	}{
		{
			name: "outlook namespace, EXPR beats EXCH, ASUrl fallback despite differing EwsUrl casing",
			doc: settingsDoc(outlookXMLNS,
				`<Protocol><Type>EXCH</Type><EwsUrl>https://internal.example.test/EWS/Exchange.asmx</EwsUrl><ASUrl>https://INTERNAL.example.test/ews/exchange.asmx</ASUrl></Protocol>`+
					`<Protocol><Type>EXPR</Type><ASUrl>https://mail.example.test/EWS/Exchange.asmx</ASUrl></Protocol>`),
			want: "https://mail.example.test/EWS/Exchange.asmx",
		},
		{
			name: "omitted response namespace",
			doc:  settingsDoc("", `<Protocol><Type>WEB</Type><EwsUrl>https://web.example.test/EWS/Exchange.asmx</EwsUrl></Protocol>`),
			want: "https://web.example.test/EWS/Exchange.asmx",
		},
		{
			name: "type attribute and EwsUrl preferred within a protocol",
			doc: settingsDoc(outlookXMLNS, `<Protocol Type="mapiHttp" Version="1"><EwsUrl>https://ignored.example.test/</EwsUrl></Protocol>`+
				`<Protocol Type="EXHTTP"><ASUrl>https://as.example.test/</ASUrl><EwsUrl>https://ews.example.test/</EwsUrl></Protocol>`),
			want: "https://ews.example.test/",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseResponse([]byte(tt.doc))
			if err != nil || got.action != actionSettings || got.ewsURL != tt.want {
				t.Fatalf("parseResponse = %+v, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestParseResponse_Redirects(t *testing.T) {
	t.Parallel()
	addr, err := parseResponse([]byte(`<Autodiscover xmlns="` + responseNS + `"><Response` + outlookXMLNS + `><Account>` +
		`<Action>redirectAddr</Action><RedirectAddr>user@tenant.example.test</RedirectAddr></Account></Response></Autodiscover>`))
	if err != nil || addr.action != actionRedirectAddr || addr.redirectAddr != "user@tenant.example.test" {
		t.Fatalf("redirectAddr = %+v, %v", addr, err)
	}
	inferred, err := parseResponse([]byte(`<Autodiscover xmlns="` + responseNS + `"><Response><Account>` +
		`<RedirectUrl>https://other.example.test/autodiscover/autodiscover.xml</RedirectUrl></Account></Response></Autodiscover>`))
	if err != nil || inferred.action != actionRedirectURL {
		t.Fatalf("inferred redirectUrl = %+v, %v", inferred, err)
	}
}

func TestParseResponse_Rejects(t *testing.T) {
	t.Parallel()
	deep := `<Autodiscover xmlns="` + responseNS + `"><Response>` + strings.Repeat("<x>", maxDepth) + strings.Repeat("</x>", maxDepth) + `</Response></Autodiscover>`
	tests := []struct {
		name string
		doc  string
		want error
	}{
		{name: "html 200", doc: `<!DOCTYPE html><html><body>Welcome</body></html>`, want: errMalformed},
		{name: "doctype entity", doc: `<?xml version="1.0"?><!DOCTYPE a [<!ENTITY x "y">]><Autodiscover xmlns="` + responseNS + `"/>`, want: errMalformed},
		{name: "too deep", doc: deep, want: errMalformed},
		{name: "too large", doc: settingsDoc("", strings.Repeat(" ", MaxResponseBytes)), want: errMalformed},
		{name: "wrong root namespace", doc: `<Autodiscover xmlns="urn:other"><Response/></Autodiscover>`, want: errMalformed},
		{name: "no ews url", doc: settingsDoc(outlookXMLNS, `<Protocol><Type>EXCH</Type><Server>mbx</Server></Protocol>`), want: errNoEWSURL},
		{name: "unknown action", doc: `<Autodiscover xmlns="` + responseNS + `"><Response><Account><Action>mobileSync</Action></Account></Response></Autodiscover>`, want: errMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseResponse([]byte(tt.doc)); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}

	_, err := parseResponse([]byte(`<?xml version="1.0" encoding="utf-8"?><Autodiscover xmlns="` + responseNS + `"><Response>` +
		`<Error Time="10:00:00" Id="1"><ErrorCode>500</ErrorCode><Message>The e-mail address cannot be found.</Message><DebugData/></Error></Response></Autodiscover>`))
	var poxErr *POXError
	if !errors.As(err, &poxErr) || poxErr.Code != "500" {
		t.Fatalf("error response = %v", err)
	}
}

func TestRedirectTarget(t *testing.T) {
	t.Parallel()
	base := httpsEndpoint("autodiscover.example.test", 443)
	valid := map[string]string{
		"https://mail.example.test/autodiscover/autodiscover.xml?tenant=a&x=1": "https://mail.example.test/autodiscover/autodiscover.xml?tenant=a&x=1",
		"https://mail.example.test:8443/a":                                     "https://mail.example.test:8443/a",
		"/other/autodiscover.xml":                                              "https://autodiscover.example.test/other/autodiscover.xml",
	}
	for raw, want := range valid {
		got, err := redirectTarget(raw, base)
		if err != nil || got.String() != want {
			t.Errorf("redirectTarget(%q) = %v, %v; want %s", raw, got, err, want)
		}
	}
	invalid := []string{
		"http://mail.example.test/autodiscover/autodiscover.xml",
		"https://user:pw@mail.example.test/",
		"https://mail.example.test/#frag",
		"https://mail.example.test:0/",
		"https://mail.example.test:99999/",
		"https:///nohost",
		"ftp://mail.example.test/",
		"https://mail.example.test/" + strings.Repeat("a", maxRedirectURLBytes),
		"",
	}
	for _, raw := range invalid {
		if _, err := redirectTarget(raw, base); !errors.Is(err, ErrInvalidRedirect) {
			t.Errorf("redirectTarget(%q) err = %v", raw, err)
		}
	}
	if _, err := redirectTarget("//evil.test/x", &urlHTTP); !errors.Is(err, ErrInvalidRedirect) {
		t.Errorf("scheme-relative redirect from http must stay http and be rejected: %v", err)
	}
}

func TestSplitAddress(t *testing.T) {
	t.Parallel()
	if addr, domain, err := splitAddress("  Someone@Example.TEST "); err != nil || addr != "Someone@Example.TEST" || domain != "example.test" {
		t.Fatalf("splitAddress = %q %q %v", addr, domain, err)
	}
	for _, bad := range []string{"", "nobody", "@example.test", "a@", "a@localhost", "a@exa mple.test", "a@example.test/x", "a@-x.test", "a@ex:443.test"} {
		if _, _, err := splitAddress(bad); !errors.Is(err, ErrInvalidMailbox) {
			t.Errorf("splitAddress(%q) err = %v", bad, err)
		}
	}
}
