package provider_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/ews/provider"
)

const (
	smtpAda   = `<t:Mailbox><t:Name>Ada Lin</t:Name><t:EmailAddress>ada@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox>`
	smtpQuiet = `<t:Mailbox><t:Name>Quiet Person</t:Name><t:EmailAddress>quiet@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox>`
	nameOnly  = `<t:Mailbox><t:Name>Elena Rostova</t:Name></t:Mailbox>`
	privateDL = `<t:Mailbox><t:Name>Design Team</t:Name><t:MailboxType>PrivateDL</t:MailboxType><t:ItemId Id="dl-1" ChangeKey="ck"/></t:Mailbox>`
)

func exMailbox(n int) string {
	return fmt.Sprintf(`<t:Mailbox><t:Name>Legacy %d</t:Name><t:EmailAddress>/O=EX/CN=LEGACY%d</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox>`, n, n)
}

// recipientsXML renders the recipient elements of one item.
func recipientsXML(to, cc, bcc []string) string {
	var out strings.Builder
	for _, group := range []struct {
		element string
		list    []string
	}{{"ToRecipients", to}, {"CcRecipients", cc}, {"BccRecipients", bcc}} {
		if len(group.list) > 0 {
			out.WriteString("<t:" + group.element + ">" + strings.Join(group.list, "") + "</t:" + group.element + ">")
		}
	}
	return out.String()
}

// mimeItem answers the IncludeMimeContent request with a one-line text message.
func mimeItem(srv *syntheticEWS, element, recipients string) (int, string) {
	mime := "Subject: x\r\nMIME-Version: 1.0\r\nContent-Type: text/plain\r\n\r\nhello"
	return http.StatusOK, srv.envelope(
		`<m:GetItemResponse><m:ResponseMessages>` +
			`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
			`<t:` + element + `><t:ItemId Id="m-1"/><t:MimeContent CharacterSet="UTF-8">` + base64.StdEncoding.EncodeToString([]byte(mime)) + `</t:MimeContent>` +
			recipients + `</t:` + element + `>` +
			`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`,
	)
}

func resolveReply(srv *syntheticEWS, smtp string) (int, string) {
	return http.StatusOK, srv.envelope(
		`<m:ResolveNamesResponse><m:ResponseMessages>` +
			`<m:ResolveNamesResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:ResolutionSet TotalItemsInView="1" IncludesLastItemInRange="true">` +
			`<t:Resolution><t:Mailbox><t:Name>Resolved</t:Name></t:Mailbox>` +
			`<t:Contact><t:EmailAddresses><t:Entry Key="EmailAddress1">SMTP:` + smtp + `</t:Entry></t:EmailAddresses></t:Contact></t:Resolution>` +
			`</m:ResolutionSet></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`,
	)
}

type contentFixture struct {
	prov   *provider.Provider
	folder domainmail.FolderReference
	srv    *syntheticEWS
}

// newContentFixture serves an Exchange whose answers to handler win. A handler
// that returns no body leaves the request to the default folder bootstrap.
func newContentFixture(
	t *testing.T,
	prof serverProfile,
	configure func(*provider.Provider),
	handler func(srv *syntheticEWS, action, body string) (int, string),
) *contentFixture {
	t.Helper()
	f := &contentFixture{}
	base := defaultBootstrapHandler(&f.srv)
	f.srv = newSyntheticEWS(t, prof, false, func(action, reqVersion, body string) (int, string) {
		if status, reply := handler(f.srv, action, body); reply != "" {
			return status, reply
		}
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, f.srv, appaccount.EwsAuthBasic)
	if configure != nil {
		configure(prov)
	}
	folderID, _ := domainshared.NewFolderID("inbox-id")
	f.prov, f.folder = prov, domainmail.NewFolderReference(accountID, folderID)
	return f
}

func (f *contentFixture) open(t *testing.T) (domainmail.MessageContent, error) {
	t.Helper()
	id, _ := domainshared.NewMessageID("m-1")
	return f.prov.FetchMessageContent(t.Context(), f.folder, id)
}

func (f *contentFixture) requests(action string) []capturedSOAP {
	var found []capturedSOAP
	for _, request := range f.srv.recorded() {
		if request.Action == action {
			found = append(found, request)
		}
	}
	return found
}

func listed(list []domainmail.Addressee) string {
	entries := make([]string, len(list))
	for i, addressee := range list {
		entries[i] = addressee.Name()
		if address, ok := addressee.Address().Get(); ok {
			entries[i] += "<" + address.Value() + ">"
		}
	}
	return strings.Join(entries, ",")
}

func TestFetchMessageContentReadsToCcAndBccInTheBodyRequest(t *testing.T) {
	t.Parallel()
	for _, prof := range []serverProfile{profile2010RTM, profile2016} {
		for _, element := range []string{"Message", "MeetingRequest", "PostItem"} {
			t.Run(prof.name+"/"+element, func(t *testing.T) {
				t.Parallel()
				f := newContentFixture(t, prof, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
					if action != "GetItem" {
						return 0, ""
					}
					return mimeItem(srv, element, recipientsXML(
						[]string{smtpAda, nameOnly, privateDL},
						[]string{smtpQuiet},
						[]string{`<t:Mailbox><t:EmailAddress>bcc@example.test</t:EmailAddress></t:Mailbox>`},
					))
				})
				content, err := f.open(t)
				if err != nil {
					t.Fatalf("FetchMessageContent: %v", err)
				}
				if content.Body().Content() != "hello" {
					t.Errorf("body = %q", content.Body().Content())
				}
				recipients := content.Recipients()
				if got, want := listed(recipients.To()), "Ada Lin<ada@example.test>,Elena Rostova,Design Team"; got != want {
					t.Errorf("To = %q, want %q", got, want)
				}
				if got, want := listed(recipients.Cc()), "Quiet Person<quiet@example.test>"; got != want {
					t.Errorf("Cc = %q, want %q", got, want)
				}
				if got, want := listed(recipients.Bcc()), "<bcc@example.test>"; got != want {
					t.Errorf("Bcc = %q, want %q", got, want)
				}
				if recipients.Unlisted() != 0 {
					t.Errorf("Unlisted = %d, want 0", recipients.Unlisted())
				}
				items := f.requests("GetItem")
				if len(items) != 1 {
					t.Fatalf("GetItem requests = %d, want one that carries body and recipients", len(items))
				}
				for _, want := range []string{"IncludeMimeContent", "message:ToRecipients", "message:CcRecipients", "message:BccRecipients"} {
					if !strings.Contains(items[0].Body, want) {
						t.Errorf("request lacks %s:\n%s", want, items[0].Body)
					}
				}
			})
		}
	}
}

func TestFetchMessageContentReadsRecipientsOnTheBodyFallbackToo(t *testing.T) {
	t.Parallel()
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, body string) (int, string) {
		if action != "GetItem" {
			return 0, ""
		}
		if strings.Contains(body, "IncludeMimeContent") {
			return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="m-1"/></t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
		}
		return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>` +
			`<t:Message><t:ItemId Id="m-1"/><t:Body BodyType="HTML">&lt;p&gt;Hi&lt;/p&gt;</t:Body>` + recipientsXML([]string{smtpAda}, nil, []string{smtpQuiet}) + `</t:Message>` +
			`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	})
	content, err := f.open(t)
	if err != nil {
		t.Fatalf("FetchMessageContent: %v", err)
	}
	if content.Body().Content() != "<p>Hi</p>" || listed(content.Recipients().To()) != "Ada Lin<ada@example.test>" || listed(content.Recipients().Bcc()) != "Quiet Person<quiet@example.test>" {
		t.Fatalf("content = %v / %s / %s", content.Body().Content(), listed(content.Recipients().To()), listed(content.Recipients().Bcc()))
	}
	items := f.requests("GetItem")
	if len(items) != 2 || !strings.Contains(items[1].Body, "message:BccRecipients") || !strings.Contains(items[1].Body, "item:Body") {
		t.Fatalf("the fallback request must carry the body and recipient paths, got %d requests", len(items))
	}
}

func TestFetchMessageContentOpensWithoutRecipientsWhenTheServerRejectsTheProperty(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"ErrorInvalidPropertyRequest", "ErrorInvalidPropertyForOperation", "ErrorSchemaValidation"} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, body string) (int, string) {
				if action != "GetItem" {
					return 0, ""
				}
				if strings.Contains(body, "message:BccRecipients") {
					return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Error"><m:ResponseCode>` + code + `</m:ResponseCode></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
				}
				return mimeItem(srv, "Message", "")
			})
			content, err := f.open(t)
			if err != nil {
				t.Fatalf("a rejected recipient property must not stop the message opening: %v", err)
			}
			if content.Body().Content() != "hello" || len(content.Recipients().To()) != 0 {
				t.Fatalf("content = %q, %d recipients", content.Body().Content(), len(content.Recipients().To()))
			}
			items := f.requests("GetItem")
			last := items[len(items)-1].Body
			if strings.Contains(last, "message:") {
				t.Errorf("the last attempt must not ask for recipients:\n%s", last)
			}
		})
	}
}

func TestFetchMessageContentDoesNotRetryOtherFailures(t *testing.T) {
	t.Parallel()
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
		if action != "GetItem" {
			return 0, ""
		}
		return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorItemNotFound</m:ResponseCode></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	})
	if _, err := f.open(t); !errors.Is(err, appmail.ErrMessageChanged) {
		t.Fatalf("err = %v, want ErrMessageChanged", err)
	}
	if got := len(f.requests("GetItem")); got != 1 {
		t.Fatalf("GetItem requests = %d, want 1", got)
	}
}

func TestFetchMessageContentLooksUpAtMostFiveNewLegacyAddresses(t *testing.T) {
	t.Parallel()
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, body string) (int, string) {
		switch action {
		case "GetItem":
			// Seven legacy recipients over To and Cc.
			return mimeItem(srv, "Message", recipientsXML(
				[]string{exMailbox(0), exMailbox(1), exMailbox(2), exMailbox(3)},
				[]string{exMailbox(4), exMailbox(5), exMailbox(6)}, nil))
		case "ResolveNames":
			for n := range 7 {
				if strings.Contains(body, fmt.Sprintf("/O=EX/CN=LEGACY%d<", n)) {
					return resolveReply(srv, fmt.Sprintf("legacy%d@example.test", n))
				}
			}
		}
		return 0, ""
	})
	content, err := f.open(t)
	if err != nil {
		t.Fatalf("FetchMessageContent: %v", err)
	}
	if got := len(f.requests("ResolveNames")); got != 5 {
		t.Fatalf("ResolveNames calls = %d, want 5", got)
	}
	recipients := content.Recipients()
	if got, want := listed(recipients.To()), "Legacy 0<legacy0@example.test>,Legacy 1<legacy1@example.test>,Legacy 2<legacy2@example.test>,Legacy 3<legacy3@example.test>"; got != want {
		t.Errorf("To = %q, want %q", got, want)
	}
	if got, want := listed(recipients.Cc()), "Legacy 4<legacy4@example.test>,Legacy 5,Legacy 6"; got != want {
		t.Errorf("Cc = %q, want %q", got, want)
	}

	// The second open finds five in the session and spends its own budget on
	// the other two.
	if _, err := f.open(t); err != nil {
		t.Fatalf("second FetchMessageContent: %v", err)
	}
	if got := len(f.requests("ResolveNames")); got != 7 {
		t.Fatalf("ResolveNames calls after the second open = %d, want 7", got)
	}
}

func TestFetchMessageContentKeepsAnUnresolvableLegacyEntryByNameOnly(t *testing.T) {
	t.Parallel()
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
		switch action {
		case "GetItem":
			return mimeItem(srv, "Message", recipientsXML([]string{
				exMailbox(0),
				`<t:Mailbox><t:EmailAddress>/O=EX/CN=NONAME</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox>`,
			}, nil, nil))
		case "ResolveNames":
			return http.StatusOK, srv.envelope(`<m:ResolveNamesResponse><m:ResponseMessages><m:ResolveNamesResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorNameResolutionNoResults</m:ResponseCode></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`)
		}
		return 0, ""
	})
	content, err := f.open(t)
	if err != nil {
		t.Fatalf("FetchMessageContent: %v", err)
	}
	recipients := content.Recipients()
	if got := listed(recipients.To()); got != "Legacy 0" || recipients.Unlisted() != 1 {
		t.Fatalf("To = %q, unlisted %d, want the named entry and one unlisted", got, recipients.Unlisted())
	}
	for _, entry := range recipients.To() {
		if entry.Address().IsSome() {
			t.Error("a legacy distinguished name must never become an address")
		}
	}
}

func TestFetchMessageContentOpensWithNamesOnlyWhenTheLookupWindowEnds(t *testing.T) {
	t.Parallel()
	var (
		mu     sync.Mutex
		cancel context.CancelFunc
	)
	f := newContentFixture(t, profile2013SP1,
		func(prov *provider.Provider) {
			prov.EndRecipientLookupsWith(func(parent context.Context) (context.Context, context.CancelFunc) {
				ctx, stop := context.WithCancel(parent)
				mu.Lock()
				cancel = stop
				mu.Unlock()
				return ctx, stop
			})
		},
		func(srv *syntheticEWS, action, _ string) (int, string) {
			switch action {
			case "GetItem":
				return mimeItem(srv, "Message", recipientsXML([]string{exMailbox(0), exMailbox(1), exMailbox(2)}, nil, nil))
			case "ResolveNames":
				// The first lookup is the slow one: the window ends while it runs.
				mu.Lock()
				stop := cancel
				mu.Unlock()
				stop()
				return http.StatusInternalServerError, srv.soapFault("ErrorInternalServerError")
			}
			return 0, ""
		})
	content, err := f.open(t)
	if err != nil {
		t.Fatalf("a slow lookup must not fail the message: %v", err)
	}
	if content.Body().Content() != "hello" {
		t.Errorf("body = %q", content.Body().Content())
	}
	if got, want := listed(content.Recipients().To()), "Legacy 0,Legacy 1,Legacy 2"; got != want {
		t.Errorf("To = %q, want names only: %q", got, want)
	}
	if got := len(f.requests("ResolveNames")); got != 1 {
		t.Errorf("ResolveNames calls = %d, want 1: no new lookup after the window ended", got)
	}
}

func TestFetchMessageContentDoesNotRememberAFailedLookup(t *testing.T) {
	t.Parallel()
	var healthy atomic.Bool
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
		switch action {
		case "GetItem":
			return mimeItem(srv, "Message", recipientsXML([]string{exMailbox(0)}, nil, nil))
		case "ResolveNames":
			if !healthy.Load() {
				return http.StatusInternalServerError, srv.soapFault("ErrorInternalServerError")
			}
			return resolveReply(srv, "legacy0@example.test")
		}
		return 0, ""
	})
	first, err := f.open(t)
	if err != nil || listed(first.Recipients().To()) != "Legacy 0" {
		t.Fatalf("first open = %q, %v, want the name only and no error", listed(first.Recipients().To()), err)
	}
	healthy.Store(true)
	second, err := f.open(t)
	if err != nil || listed(second.Recipients().To()) != "Legacy 0<legacy0@example.test>" {
		t.Fatalf("second open = %q, %v, want the address once the server answers", listed(second.Recipients().To()), err)
	}
}

func TestRecipientLookupsEndOneSecondAfterTheyStartByDefault(t *testing.T) {
	t.Parallel()
	f := newContentFixture(t, profile2013SP1, nil, func(*syntheticEWS, string, string) (int, string) { return 0, "" })
	left := f.prov.RecipientLookupWindowLeft(t.Context())
	if left <= 500*time.Millisecond || left > time.Second {
		t.Fatalf("the default window has %v left, want a little under 1s", left)
	}
}

func perItemError(srv *syntheticEWS, code string) (int, string) {
	return http.StatusOK, srv.envelope(`<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Error"><m:ResponseCode>` + code + `</m:ResponseCode></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
}

// The MIME read with recipients is rejected for them. What the fallback then
// does decides whether a read without recipients follows.
func TestFetchMessageContentRetriesWithoutRecipientsAfterARejectedMimeRead(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		fallback    func(srv *syntheticEWS) (int, string)
		wantErr     error
		wantRequest int
	}{
		"fallback fails for another reason": {
			fallback:    func(srv *syntheticEWS) (int, string) { return perItemError(srv, "ErrorCorruptData") },
			wantRequest: 3,
		},
		"fallback rejects them too": {
			fallback:    func(srv *syntheticEWS) (int, string) { return perItemError(srv, "ErrorInvalidPropertyRequest") },
			wantRequest: 3,
		},
		"message is gone": {
			fallback:    func(srv *syntheticEWS) (int, string) { return perItemError(srv, "ErrorItemNotFound") },
			wantErr:     appmail.ErrMessageChanged,
			wantRequest: 2,
		},
		"mailbox is denied": {
			fallback:    func(srv *syntheticEWS) (int, string) { return perItemError(srv, "ErrorAccessDenied") },
			wantErr:     appshared.ErrAccessDenied,
			wantRequest: 2,
		},
		"connection is lost": {
			fallback:    func(srv *syntheticEWS) (int, string) { return http.StatusBadGateway, "<html>bad gateway</html>" },
			wantErr:     appshared.ErrServiceUnavailable,
			wantRequest: 2,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, body string) (int, string) {
				if action != "GetItem" {
					return 0, ""
				}
				withRecipients := strings.Contains(body, "message:BccRecipients")
				switch mime := strings.Contains(body, "IncludeMimeContent"); {
				case mime && withRecipients:
					return perItemError(srv, "ErrorInvalidPropertyRequest")
				case mime:
					return mimeItem(srv, "Message", "")
				case withRecipients:
					return tc.fallback(srv)
				default:
					return perItemError(srv, "ErrorCorruptData")
				}
			})
			content, err := f.open(t)
			if got := len(f.requests("GetItem")); got != tc.wantRequest {
				t.Errorf("GetItem requests = %d, want %d", got, tc.wantRequest)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil || content.Body().Content() != "hello" || len(content.Recipients().To()) != 0 {
				t.Errorf("content = %q, err %v, want the body and no recipients", content.Body().Content(), err)
			}
		})
	}
}

func TestFetchMessageContentSpendsTheLookupBudgetOnFailedLookupsToo(t *testing.T) {
	t.Parallel()
	for name, failure := range map[string]func(srv *syntheticEWS) (int, string){
		"response error": func(srv *syntheticEWS) (int, string) {
			return http.StatusOK, srv.envelope(`<m:ResolveNamesResponse><m:ResponseMessages><m:ResolveNamesResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorNameResolutionNoMailbox</m:ResponseCode></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`)
		},
		"soap fault": func(srv *syntheticEWS) (int, string) {
			return http.StatusInternalServerError, srv.soapFault("ErrorInternalServerError")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			legacy := make([]string, 12)
			for i := range legacy {
				legacy[i] = exMailbox(i)
			}
			f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
				switch action {
				case "GetItem":
					return mimeItem(srv, "Message", recipientsXML(legacy, nil, nil))
				case "ResolveNames":
					return failure(srv)
				}
				return 0, ""
			})
			content, err := f.open(t)
			if err != nil {
				t.Fatalf("failed lookups must not fail the message: %v", err)
			}
			if got := len(f.requests("ResolveNames")); got != 5 {
				t.Errorf("ResolveNames calls = %d, want 5", got)
			}
			if got := len(content.Recipients().To()); got != 12 {
				t.Errorf("listed %d recipients, want all 12 by name", got)
			}
		})
	}
}

func TestFetchMessageContentTakesAnAddressOnlyFromSMTPOrNoRoutingType(t *testing.T) {
	t.Parallel()
	mailbox := func(name, address, routing string) string {
		out := `<t:Mailbox><t:Name>` + name + `</t:Name>`
		if address != "" {
			out += `<t:EmailAddress>` + address + `</t:EmailAddress>`
		}
		if routing != "" {
			out += `<t:RoutingType>` + routing + `</t:RoutingType>`
		}
		return out + `</t:Mailbox>`
	}
	f := newContentFixture(t, profile2013SP1, nil, func(srv *syntheticEWS, action, _ string) (int, string) {
		switch action {
		case "GetItem":
			return mimeItem(srv, "Message", recipientsXML([]string{
				mailbox("Smtp", "smtp@example.test", "SMTP"),
				mailbox("Bare", "bare@example.test", ""),
				mailbox("Prefixed", "SMTP:prefixed@example.test", "smtp"),
				mailbox("System", "system@example.test", "SYSTEM"),
				mailbox("Pdl", "pdl@example.test", "MAPIPDL"),
				mailbox("Notes", "User/Org@Domain", "NOTES"),
				mailbox("Sip", "sip:sip@example.test", "SIP"),
				mailbox("SmtpLegacy", "/o=Org/cn=a@b.test", "SMTP"),
				mailbox("SmtpLegacyUpper", "/O=Org/cn=a@b.test", "SMTP"),
				mailbox("BareLegacy", "/O=Org/ou=Group/cn=Recipients/cn=ab", ""),
			}, nil, nil))
		case "ResolveNames":
			return perItemError(srv, "ErrorNameResolutionNoResults")
		}
		return 0, ""
	})
	content, err := f.open(t)
	if err != nil {
		t.Fatalf("FetchMessageContent: %v", err)
	}
	want := "Smtp<smtp@example.test>,Bare<bare@example.test>,Prefixed<prefixed@example.test>,System,Pdl,Notes,Sip,SmtpLegacy,SmtpLegacyUpper,BareLegacy"
	if got := listed(content.Recipients().To()); got != want {
		t.Errorf("To = %q, want %q", got, want)
	}
	if got := len(f.requests("ResolveNames")); got != 0 {
		t.Errorf("ResolveNames calls = %d, want none for anything but routing type EX", got)
	}
}
