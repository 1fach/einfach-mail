package provider_test

import (
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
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

const draftOpTagXML = `<t:ExtendedProperty><t:ExtendedFieldURI PropertySetId="4c2a2922-972e-54f9-bf4a-21e6b6d66d82" PropertyName="EinfachMailDraftOperationId" PropertyType="String"/><t:Value>%s</t:Value></t:ExtendedProperty>`

// draftServer scripts the EWS actions a draft test needs and counts every request by action.
type draftServer struct {
	mu      sync.Mutex
	bodies  map[string][]string
	handler map[string]func(body string) (int, string)
}

func (d *draftServer) count(action string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.bodies[action])
}

func (d *draftServer) last(action string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	list := d.bodies[action]
	if len(list) == 0 {
		return ""
	}
	return plainXML(list[len(list)-1])
}

var xmlnsAttr = regexp.MustCompile(` xmlns="[^"]*"`)

// plainXML drops namespace declarations, which Go's encoder repeats on every element, so
// assertions read as plain element names.
func plainXML(body string) string { return xmlnsAttr.ReplaceAllString(body, "") }

func newDraftProvider(t *testing.T, scripts map[string]func(body string) (int, string)) (*provider.Provider, domainshared.AccountID, *draftServer, *syntheticEWS) {
	t.Helper()
	d := &draftServer{bodies: map[string][]string{}, handler: scripts}
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2016, false, func(action, reqVersion, body string) (int, string) {
		d.mu.Lock()
		script := d.handler[action]
		if script != nil {
			d.bodies[action] = append(d.bodies[action], body)
		}
		d.mu.Unlock()
		if script != nil {
			return script(body)
		}
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)
	return prov, accountID, d, srv
}

func ok(srv func() *syntheticEWS, body string) func(string) (int, string) {
	return func(string) (int, string) { return http.StatusOK, srv().envelope(body) }
}

func itemMessage(action, item string) string {
	return `<m:` + action + `Response><m:ResponseMessages><m:` + action + `ResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
		`<m:Items>` + item + `</m:Items></m:` + action + `ResponseMessage></m:ResponseMessages></m:` + action + `Response>`
}

func errorMessage(action, code string) string {
	return `<m:` + action + `Response><m:ResponseMessages><m:` + action + `ResponseMessage ResponseClass="Error"><m:MessageText>x</m:MessageText>` +
		`<m:ResponseCode>` + code + `</m:ResponseCode></m:` + action + `ResponseMessage></m:ResponseMessages></m:` + action + `Response>`
}

func simpleOK(action string) string {
	return `<m:` + action + `Response><m:ResponseMessages><m:` + action + `ResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode></m:` + action + `ResponseMessage></m:ResponseMessages></m:` + action + `Response>`
}

// draftItemXML renders a GetItem answer for a draft, each field replaceable by overrides.
func draftItemXML(overrides map[string]string) string {
	fields := map[string]string{
		"itemid":      `<t:ItemId Id="draft-1" ChangeKey="ck-1"/>`,
		"class":       `<t:ItemClass>IPM.Note</t:ItemClass>`,
		"subject":     `<t:Subject>Synthetic subject</t:Subject>`,
		"body":        `<t:Body BodyType="Text">Synthetic body</t:Body>`,
		"attachments": `<t:HasAttachments>false</t:HasAttachments>`,
		"isdraft":     `<t:IsDraft>true</t:IsDraft>`,
		"to":          `<t:ToRecipients><t:Mailbox><t:Name>Bob</t:Name><t:EmailAddress>bob@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:ToRecipients>`,
		"cc":          ``,
		"bcc":         ``,
		"tag":         ``,
	}
	for key, value := range overrides {
		fields[key] = value
	}
	var b strings.Builder
	b.WriteString(`<t:Message>`)
	for _, key := range []string{"itemid", "class", "subject", "body", "attachments", "isdraft", "tag", "to", "cc", "bcc"} {
		b.WriteString(fields[key])
	}
	b.WriteString(`</t:Message>`)
	return b.String()
}

func mustRecipient(t *testing.T, address string) domainmail.Recipient {
	t.Helper()
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	return recipient
}

func draftContent(t *testing.T, subject, body string, to []string, bcc ...string) domainmail.DraftContent {
	t.Helper()
	var toList, bccList []domainmail.Recipient
	for _, address := range to {
		toList = append(toList, mustRecipient(t, address))
	}
	for _, address := range bcc {
		bccList = append(bccList, mustRecipient(t, address))
	}
	content, err := domainmail.NewDraftContent(toList, nil, bccList, subject, domainmail.NewPlainOutgoingBody(body), domainshared.None[domainmail.Recipient]())
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func heldDraft(t *testing.T, accountID domainshared.AccountID, changeKey string) domainmail.VersionedServerDraft {
	t.Helper()
	version, err := domainmail.NewDraftVersion(changeKey)
	if err != nil {
		t.Fatal(err)
	}
	id, err := domainshared.NewMessageID("draft-1")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := domainmail.NewVersionedServerDraft(accountID, id, version, draftContent(t, "Synthetic subject", "Synthetic body", []string{"bob@example.test"}))
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func TestCapabilitiesForVersion_OffersSaveDraftFromTheBaseline(t *testing.T) {
	t.Parallel()
	if provider.CapabilitiesForVersion(wire.Exchange2007SP1 - 1).Mail().Supports(domainaccount.MailActionSaveDraft) {
		t.Error("a server older than Exchange 2007 SP1 must not offer SaveDraft")
	}
	for v := wire.Exchange2007SP1; v <= wire.MaxVersion; v++ {
		if !provider.CapabilitiesForVersion(v).Mail().Supports(domainaccount.MailActionSaveDraft) {
			t.Errorf("version %v must offer SaveDraft", v)
		}
	}
}

func TestCreateServerDraftSavesTaggedMIMEWithBccOutOfBandAndUnsentFlags(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"CreateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("CreateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-1"/></t:Message>`))
		},
	})
	srv = s
	content := draftContent(t, "Synthetic subject", "Synthetic body", []string{"bob@example.test"}, "hidden@example.test")

	draft, err := prov.CreateServerDraft(t.Context(), accountID, operationID, content, nil)
	if err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	if draft.MessageID().Value() != "draft-1" || draft.Version().Value() != "ck-1" || !draft.Content().Equal(content) {
		t.Errorf("draft = %v, want the server's id and change key with the written content", draft)
	}
	body := server.last("CreateItem")
	for _, want := range []string{
		`MessageDisposition="SaveOnly"`,
		`<DistinguishedFolderId Id="drafts"`,
		`PropertyTag="0xe07"`, `<Value>9</Value>`,
		`PropertySetId="4c2a2922-972e-54f9-bf4a-21e6b6d66d82"`, `PropertyName="EinfachMailDraftOperationId"`,
		`<Value>` + operationID.UUID().String() + `</Value>`,
		`<BccRecipients><Mailbox><EmailAddress>hidden@example.test</EmailAddress>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("CreateItem body lacks %s\n%s", want, body)
		}
	}
	mime, err := base64.StdEncoding.DecodeString(extractXMLText(body, "MimeContent"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(mime)), "bcc:") || strings.Contains(string(mime), "hidden@example.test") {
		t.Errorf("the MIME carries the Bcc recipient:\n%s", mime)
	}
	if !strings.Contains(string(mime), "To: bob@example.test") {
		t.Errorf("the MIME lacks the To header:\n%s", mime)
	}
	if server.count("CreateItem") != 1 {
		t.Errorf("CreateItem requests = %d, want 1", server.count("CreateItem"))
	}
}

func TestCreateServerDraftOutcomes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status int
		body   func(srv *syntheticEWS) string
		want   error
	}{
		"gateway error":      {http.StatusBadGateway, func(*syntheticEWS) string { return "bad gateway" }, appmail.ErrDraftSaveOutcomeUnknown},
		"unparseable answer": {http.StatusOK, func(*syntheticEWS) string { return "<not-soap" }, appmail.ErrDraftSaveOutcomeUnknown},
		"no item echoed":     {http.StatusOK, func(s *syntheticEWS) string { return s.envelope(itemMessage("CreateItem", ``)) }, appmail.ErrDraftSaveOutcomeUnknown},
		"no change key": {http.StatusOK, func(s *syntheticEWS) string {
			return s.envelope(itemMessage("CreateItem", `<t:Message><t:ItemId Id="d"/></t:Message>`))
		}, appmail.ErrDraftSaveOutcomeUnknown},
		"server refused":     {http.StatusOK, func(s *syntheticEWS) string { return s.envelope(errorMessage("CreateItem", "ErrorInvalidRecipients")) }, appmail.ErrDraftSaveRejected},
		"permission missing": {http.StatusOK, func(s *syntheticEWS) string { return s.envelope(errorMessage("CreateItem", "ErrorAccessDenied")) }, appshared.ErrAccessDenied},
		"mailbox full":       {http.StatusOK, func(s *syntheticEWS) string { return s.envelope(errorMessage("CreateItem", "ErrorQuotaExceeded")) }, appmail.ErrMailboxFull},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
				"CreateItem": func(string) (int, string) { return tc.status, tc.body(srv) },
			})
			srv = s
			_, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), draftContent(t, "s", "b", []string{"bob@example.test"}), nil)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if server.count("CreateItem") != 1 {
				t.Errorf("CreateItem requests = %d, want 1: an uncertain create is never retried", server.count("CreateItem"))
			}
		})
	}
}

func TestEWSDraftWritesRefuseAnAliasBeforeTheServer(t *testing.T) {
	t.Parallel()
	prov, accountID, server, _ := newDraftProvider(t, map[string]func(string) (int, string){})
	before := len(server.bodies)
	withAlias := func(content domainmail.DraftContent) domainmail.DraftContent {
		out, err := domainmail.NewDraftContent(content.To(), content.Cc(), content.Bcc(), content.Subject(), content.Body(), domainshared.Some(mustRecipient(t, "billing@example.test")))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	held := heldDraft(t, accountID, "ck-1")
	update, err := domainmail.NewDraftUpdate(held, withAlias(held.Content()))
	if err != nil {
		t.Fatal(err)
	}
	aliasDraft, err := domainmail.NewVersionedServerDraft(accountID, held.MessageID(), held.Version(), withAlias(held.Content()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), withAlias(held.Content()), nil); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("CreateServerDraft error = %v, want ErrUnsupportedOperation", err)
	}
	if _, err := prov.UpdateServerDraft(t.Context(), accountID, update); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("UpdateServerDraft error = %v, want ErrUnsupportedOperation", err)
	}
	if err := prov.SendSavedDraft(t.Context(), accountID, aliasDraft); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Errorf("SendSavedDraft error = %v, want ErrUnsupportedOperation", err)
	}
	if len(server.bodies) != before {
		t.Errorf("an alias draft write reached the server: %v", server.bodies)
	}
}

func TestLoadServerDraftEnforcesTheEditableRules(t *testing.T) {
	t.Parallel()
	mailbox := func(address, routing string) string {
		return `<t:Mailbox><t:EmailAddress>` + address + `</t:EmailAddress><t:RoutingType>` + routing + `</t:RoutingType></t:Mailbox>`
	}
	for name, tc := range map[string]struct {
		overrides map[string]string
		want      error
	}{
		"editable text draft": {nil, nil},
		"empty html body":     {map[string]string{"body": `<t:Body BodyType="HTML"> </t:Body>`}, nil},
		"html skeleton":       {map[string]string{"body": `<t:Body BodyType="HTML"><![CDATA[<html><body> </body></html>]]></t:Body>`}, nil},
		"truncated body":      {map[string]string{"body": `<t:Body BodyType="Text" IsTruncated="true">cut</t:Body>`}, appmail.ErrDraftNotEditable},
		"crlf body":           {map[string]string{"body": "<t:Body BodyType=\"Text\">line one\r\nline two</t:Body>"}, nil},
		"no subject":          {map[string]string{"subject": ``}, nil},
		"not a draft":         {map[string]string{"isdraft": `<t:IsDraft>false</t:IsDraft>`}, appmail.ErrDraftNotEditable},
		"draft flag missing":  {map[string]string{"isdraft": ``}, appmail.ErrDraftNotEditable},
		"draft flag invalid":  {map[string]string{"isdraft": `<t:IsDraft>maybe</t:IsDraft>`}, appmail.ErrDraftNotEditable},
		"has attachments":     {map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments>`}, appmail.ErrDraftNotEditable},
		"attachments unknown": {map[string]string{"attachments": ``}, appmail.ErrDraftNotEditable},
		"html body":           {map[string]string{"body": `<t:Body BodyType="HTML"><![CDATA[<p>Formatted</p>]]></t:Body>`}, nil},
		"meeting item":        {map[string]string{"class": `<t:ItemClass>IPM.Schedule.Meeting.Request</t:ItemClass>`}, appmail.ErrDraftNotEditable},
		"unresolved EX":       {map[string]string{"to": `<t:ToRecipients>` + mailbox("/O=EX/CN=USER1", "EX") + `</t:ToRecipients>`}, appmail.ErrDraftNotEditable},
		"EX routing with an SMTP-looking address": {map[string]string{"to": `<t:ToRecipients>` + mailbox("bob@example.test", "EX") + `</t:ToRecipients>`}, appmail.ErrDraftNotEditable},
		"unparsable address":                      {map[string]string{"cc": `<t:CcRecipients>` + mailbox("not an address", "SMTP") + `</t:CcRecipients>`}, appmail.ErrDraftNotEditable},
		"body missing":                            {map[string]string{"body": ``}, appshared.ErrInvalidResponse},
		"no change key":                           {map[string]string{"itemid": `<t:ItemId Id="draft-1"/>`}, appshared.ErrInvalidResponse},
		"another item":                            {map[string]string{"itemid": `<t:ItemId Id="other" ChangeKey="ck-1"/>`}, appshared.ErrInvalidResponse},
		"item not found":                          {nil, appmail.ErrDraftChanged},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
				"GetItem": func(string) (int, string) {
					if tc.want != nil && errors.Is(tc.want, appmail.ErrDraftChanged) {
						return http.StatusOK, srv.envelope(errorMessage("GetItem", "ErrorItemNotFound"))
					}
					return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(tc.overrides)))
				},
			})
			srv = s
			id, _ := domainshared.NewMessageID("draft-1")
			draft, err := prov.LoadServerDraft(t.Context(), accountID, id)
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v, want %v", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadServerDraft() error = %v", err)
			}
			if draft.Version().Value() != "ck-1" || draft.Content().From().IsSome() {
				t.Errorf("draft = %v", draft)
			}
			body := server.last("GetItem")
			if !strings.Contains(body, `<BodyType>Best</BodyType>`) || strings.Contains(body, `<BodyType>Text</BodyType>`) {
				t.Errorf("GetItem must ask for BodyType Best and never Text:\n%s", body)
			}
			if name == "crlf body" && draft.Content().Body().PlainText() != "line one\nline two" {
				t.Errorf("body = %q, want line endings normalized", draft.Content().Body().PlainText())
			}
			if name == "html body" && (!draft.Content().Body().IsHTML() || draft.Content().Body().HTML() != "<p>Formatted</p>") {
				t.Errorf("body = %q, want the server's HTML unchanged for the application to check", draft.Content().Body().HTML())
			}
		})
	}
}

func TestUpdateServerDraftReadsThenSavesUnderNeverOverwrite(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(nil)))
		},
		"UpdateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("UpdateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-2"/></t:Message>`))
		},
	})
	srv = s
	held := heldDraft(t, accountID, "ck-1")
	updated := draftContent(t, "New subject", "Synthetic body", nil, "hidden@example.test")
	update, err := domainmail.NewDraftUpdate(held, updated)
	if err != nil {
		t.Fatal(err)
	}

	draft, err := prov.UpdateServerDraft(t.Context(), accountID, update)
	if err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if draft.Version().Value() != "ck-2" || !draft.Content().Equal(updated) {
		t.Errorf("draft = %v, want the new change key with the written content", draft)
	}
	body := server.last("UpdateItem")
	for _, want := range []string{
		`ConflictResolution="NeverOverwrite"`, `MessageDisposition="SaveOnly"`,
		`<ItemId Id="draft-1" ChangeKey="ck-1"`,
		`<FieldURI FieldURI="item:Subject"`, `<Subject>New subject</Subject>`,
		`<DeleteItemField><FieldURI FieldURI="message:ToRecipients"`,
		`<FieldURI FieldURI="message:BccRecipients"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("UpdateItem body lacks %s\n%s", want, body)
		}
	}
	for _, absent := range []string{`item:Body`, `message:CcRecipients`} {
		if strings.Contains(body, absent) {
			t.Errorf("UpdateItem body names the unchanged field %s\n%s", absent, body)
		}
	}
}

func TestUpdateServerDraftOutcomes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		read        string
		update      func(srv *syntheticEWS) (int, string)
		want        error
		wantUpdates int
	}{
		"stale change key refuses before writing": {draftItemXML(map[string]string{"itemid": `<t:ItemId Id="draft-1" ChangeKey="ck-other"/>`}), nil, appmail.ErrDraftChanged, 0},
		"draft gained an attachment":              {draftItemXML(map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments>`}), nil, appmail.ErrDraftNotEditable, 0},
		"conflict at write time": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("UpdateItem", "ErrorIrresolvableConflict"))
		}, appmail.ErrDraftChanged, 1},
		"gone at write time": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("UpdateItem", "ErrorItemNotFound"))
		}, appmail.ErrDraftChanged, 1},
		"server refused": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("UpdateItem", "ErrorInvalidRecipients"))
		}, appmail.ErrDraftSaveRejected, 1},
		"gateway error": {"", func(*syntheticEWS) (int, string) { return http.StatusBadGateway, "bad gateway" }, appmail.ErrDraftSaveOutcomeUnknown, 1},
		"another item echoed": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(itemMessage("UpdateItem", `<t:Message><t:ItemId Id="other" ChangeKey="ck-2"/></t:Message>`))
		}, appmail.ErrDraftSaveOutcomeUnknown, 1},
		"no change key echoed": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(itemMessage("UpdateItem", `<t:Message><t:ItemId Id="draft-1"/></t:Message>`))
		}, appmail.ErrDraftSaveOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			read := tc.read
			if read == "" {
				read = draftItemXML(nil)
			}
			scripts := map[string]func(string) (int, string){
				"GetItem": func(string) (int, string) { return http.StatusOK, srv.envelope(itemMessage("GetItem", read)) },
			}
			if tc.update != nil {
				scripts["UpdateItem"] = func(string) (int, string) { return tc.update(srv) }
			}
			prov, accountID, server, s := newDraftProvider(t, scripts)
			srv = s
			held := heldDraft(t, accountID, "ck-1")
			update, err := domainmail.NewDraftUpdate(held, draftContent(t, "New subject", "Synthetic body", []string{"bob@example.test"}))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := prov.UpdateServerDraft(t.Context(), accountID, update); !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := server.count("UpdateItem"); got != tc.wantUpdates {
				t.Errorf("UpdateItem requests = %d, want %d: a draft write is never retried", got, tc.wantUpdates)
			}
		})
	}
}

func TestDiscardServerDraft(t *testing.T) {
	t.Parallel()
	version, err := domainmail.NewDraftVersion("ck-1")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := domainshared.NewMessageID("draft-1")
	for name, tc := range map[string]struct {
		read        string
		del         func(srv *syntheticEWS) (int, string)
		want        error
		wantDeletes int
	}{
		"moved to Deleted Items": {"", func(s *syntheticEWS) (int, string) { return http.StatusOK, s.envelope(simpleOK("DeleteItem")) }, nil, 1},
		"stale change key":       {draftItemXML(map[string]string{"itemid": `<t:ItemId Id="draft-1" ChangeKey="ck-other"/>`}), nil, appmail.ErrDraftChanged, 0},
		"conflict at delete": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("DeleteItem", "ErrorIrresolvableConflict"))
		}, appmail.ErrDraftChanged, 1},
		"already gone is a conflict, never a confirmed discard": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("DeleteItem", "ErrorItemNotFound"))
		}, appmail.ErrDraftChanged, 1},
		"server refused": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("DeleteItem", "ErrorCannotDeleteObject"))
		}, appmail.ErrDraftDiscardRejected, 1},
		"gateway error": {"", func(*syntheticEWS) (int, string) { return http.StatusBadGateway, "bad gateway" }, appmail.ErrDraftDiscardOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			read := tc.read
			if read == "" {
				read = draftItemXML(nil)
			}
			scripts := map[string]func(string) (int, string){
				"GetItem": func(string) (int, string) { return http.StatusOK, srv.envelope(itemMessage("GetItem", read)) },
			}
			if tc.del != nil {
				scripts["DeleteItem"] = func(string) (int, string) { return tc.del(srv) }
			}
			prov, accountID, server, s := newDraftProvider(t, scripts)
			srv = s
			err := prov.DiscardServerDraft(t.Context(), accountID, id, version)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := server.count("DeleteItem"); got != tc.wantDeletes {
				t.Fatalf("DeleteItem requests = %d, want %d", got, tc.wantDeletes)
			}
			if tc.wantDeletes == 1 {
				body := server.last("DeleteItem")
				if !strings.Contains(body, `DeleteType="MoveToDeletedItems"`) || !strings.Contains(body, `<ItemId Id="draft-1" ChangeKey="ck-1"`) {
					t.Errorf("DeleteItem body = %s", body)
				}
			}
		})
	}
}

func TestSendSavedDraft(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		read      string
		send      func(srv *syntheticEWS) (int, string)
		want      error
		wantSends int
	}{
		"sent":             {"", func(s *syntheticEWS) (int, string) { return http.StatusOK, s.envelope(simpleOK("SendItem")) }, nil, 1},
		"stale change key": {draftItemXML(map[string]string{"itemid": `<t:ItemId Id="draft-1" ChangeKey="ck-other"/>`}), nil, appmail.ErrDraftChanged, 0},
		"conflict at send": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorIrresolvableConflict"))
		}, appmail.ErrDraftChanged, 1},
		"server refused": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorInvalidRecipients"))
		}, appmail.ErrSendRejected, 1},
		"permission missing": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorAccessDenied"))
		}, appmail.ErrSendPermissionRequired, 1},
		"mailbox full": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorQuotaExceeded"))
		}, appmail.ErrMailboxFull, 1},
		"account blocked": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorSubmissionQuotaExceeded"))
		}, appmail.ErrSendBlocked, 1},
		"unknown refusal": {"", func(s *syntheticEWS) (int, string) {
			return http.StatusOK, s.envelope(errorMessage("SendItem", "ErrorSomethingNew"))
		}, appmail.ErrSendRefused, 1},
		"http forbidden": {"", func(*syntheticEWS) (int, string) { return http.StatusForbidden, "forbidden" }, appmail.ErrSendRefused, 1},
		"gateway error":  {"", func(*syntheticEWS) (int, string) { return http.StatusBadGateway, "bad gateway" }, appmail.ErrSendOutcomeUnknown, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			read := tc.read
			if read == "" {
				read = draftItemXML(nil)
			}
			scripts := map[string]func(string) (int, string){
				"GetItem": func(string) (int, string) { return http.StatusOK, srv.envelope(itemMessage("GetItem", read)) },
			}
			if tc.send != nil {
				scripts["SendItem"] = func(string) (int, string) { return tc.send(srv) }
			}
			prov, accountID, server, s := newDraftProvider(t, scripts)
			srv = s
			err := prov.SendSavedDraft(t.Context(), accountID, heldDraft(t, accountID, "ck-1"))
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if got := server.count("SendItem"); got != tc.wantSends {
				t.Fatalf("SendItem requests = %d, want %d: a send is never retried", got, tc.wantSends)
			}
			if tc.wantSends == 1 {
				body := server.last("SendItem")
				if !strings.Contains(body, `SaveItemToFolder="true"`) || !strings.Contains(body, `<DistinguishedFolderId Id="sentitems"`) ||
					!strings.Contains(body, `<ItemId Id="draft-1" ChangeKey="ck-1"`) {
					t.Errorf("SendItem body = %s", body)
				}
			}
		})
	}
}

func TestRecoverServerDraftCreation(t *testing.T) {
	t.Parallel()
	operationID := domainmail.NewDraftOperationID()
	tagged := func(id domainmail.DraftOperationID) string {
		return draftItemXML(map[string]string{"tag": strings.Replace(draftOpTagXML, "%s", id.UUID().String(), 1)})
	}
	findPage := func(items string, complete bool) string {
		last := "true"
		if !complete {
			last = "false"
		}
		return `<m:FindItemResponse><m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
			`<m:RootFolder IndexedPagingOffset="0" TotalItemsInView="1" IncludesLastItemInRange="` + last + `"><t:Items>` + items + `</t:Items></m:RootFolder>` +
			`</m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`
	}
	oneItem := `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-1"/></t:Message>`
	for name, tc := range map[string]struct {
		find string
		get  string
		want error
	}{
		"one match":          {findPage(oneItem, true), tagged(operationID), nil},
		"no match":           {findPage(``, true), "", appmail.ErrDraftCreationNotFound},
		"two matches":        {findPage(oneItem+oneItem, true), tagged(operationID), appmail.ErrDraftSaveOutcomeUnknown},
		"incomplete page":    {findPage(oneItem, false), tagged(operationID), appmail.ErrDraftSaveOutcomeUnknown},
		"filter was ignored": {findPage(oneItem, true), tagged(domainmail.NewDraftOperationID()), appmail.ErrDraftSaveOutcomeUnknown},
		"match has no tag":   {findPage(oneItem, true), draftItemXML(nil), appmail.ErrDraftSaveOutcomeUnknown},
		"match not editable": {findPage(oneItem, true), draftItemXML(map[string]string{"attachments": `<t:HasAttachments>true</t:HasAttachments>`, "tag": strings.Replace(draftOpTagXML, "%s", operationID.UUID().String(), 1)}), appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var srv *syntheticEWS
			prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
				"FindItem": func(string) (int, string) { return http.StatusOK, srv.envelope(tc.find) },
				"GetItem":  func(string) (int, string) { return http.StatusOK, srv.envelope(itemMessage("GetItem", tc.get)) },
			})
			srv = s
			draft, err := prov.RecoverServerDraftCreation(t.Context(), accountID, operationID)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && draft.MessageID().Value() != "draft-1" {
				t.Errorf("draft = %v", draft)
			}
			body := server.last("FindItem")
			for _, want := range []string{`<IsEqualTo>`, `PropertyName="EinfachMailDraftOperationId"`, operationID.UUID().String(), `MaxEntriesReturned="2"`, `<DistinguishedFolderId Id="drafts"`} {
				if !strings.Contains(body, want) {
					t.Errorf("FindItem body lacks %s\n%s", want, body)
				}
			}
		})
	}
}

func TestEWSDraftWritesClassifyPostDispatchUncertainThrottleAndConflictErrors(t *testing.T) {
	t.Parallel()

	type opCase struct {
		name     string
		action   string
		unknown  error
		rejected error
		run      func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error
	}
	ops := []opCase{
		{
			name:     "CreateServerDraft",
			action:   "CreateItem",
			unknown:  appmail.ErrDraftSaveOutcomeUnknown,
			rejected: appmail.ErrDraftSaveRejected,
			run: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				_, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), draftContent(t, "s", "b", []string{"bob@example.test"}), nil)
				return err
			},
		},
		{
			name:     "UpdateServerDraft",
			action:   "UpdateItem",
			unknown:  appmail.ErrDraftSaveOutcomeUnknown,
			rejected: appmail.ErrDraftSaveRejected,
			run: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, "ck-1"), draftContent(t, "New subject", "Synthetic body", []string{"bob@example.test"}))
				if err != nil {
					t.Fatal(err)
				}
				_, err = prov.UpdateServerDraft(t.Context(), accountID, update)
				return err
			},
		},
		{
			name:     "DiscardServerDraft",
			action:   "DeleteItem",
			unknown:  appmail.ErrDraftDiscardOutcomeUnknown,
			rejected: appmail.ErrDraftDiscardRejected,
			run: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				version, err := domainmail.NewDraftVersion("ck-1")
				if err != nil {
					t.Fatal(err)
				}
				id, err := domainshared.NewMessageID("draft-1")
				if err != nil {
					t.Fatal(err)
				}
				return prov.DiscardServerDraft(t.Context(), accountID, id, version)
			},
		},
		{
			name:     "SendSavedDraft",
			action:   "SendItem",
			unknown:  appmail.ErrSendOutcomeUnknown,
			rejected: appshared.ErrInvalidResponse,
			run: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				return prov.SendSavedDraft(t.Context(), accountID, heldDraft(t, accountID, "ck-1"))
			},
		},
	}

	type errCase struct {
		name    string
		respond func(s *syntheticEWS, action string) (int, string)
		check   func(t *testing.T, op opCase, err error)
	}
	checkUnknown := func(t *testing.T, op opCase, err error) {
		t.Helper()
		if !errors.Is(err, op.unknown) {
			t.Fatalf("%s error = %v, want %v", op.name, err, op.unknown)
		}
		var rateLimited *appshared.RateLimitedError
		if errors.As(err, &rateLimited) {
			t.Fatalf("%s uncertain error must not map to RateLimitedError: %v", op.name, err)
		}
	}
	checkRateLimited := func(t *testing.T, op opCase, err error) {
		t.Helper()
		var rateLimited *appshared.RateLimitedError
		if !errors.As(err, &rateLimited) {
			t.Fatalf("%s error = %v, want *appshared.RateLimitedError", op.name, err)
		}
		if errors.Is(err, op.unknown) {
			t.Fatalf("%s throttling error must not map to %v: %v", op.name, op.unknown, err)
		}
	}
	errCases := []errCase{
		{
			name:    "HTTP 503",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusServiceUnavailable, "unavailable" },
			check:   checkUnknown,
		},
		{
			name: "SOAP ErrorTimeoutExpired",
			respond: func(s *syntheticEWS, _ string) (int, string) {
				return http.StatusInternalServerError, s.soapFault(wire.CodeTimeoutExpired)
			},
			check: checkUnknown,
		},
		{
			name: "SOAP ErrorInternalServerError",
			respond: func(s *syntheticEWS, action string) (int, string) {
				return http.StatusOK, s.envelope(errorMessage(action, wire.CodeInternalServerError))
			},
			check: checkUnknown,
		},
		{
			name:    "HTTP 408",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusRequestTimeout, "timeout" },
			check:   checkUnknown,
		},
		{
			name:    "HTTP 409",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusConflict, "conflict" },
			check:   checkUnknown,
		},
		{
			name:    "HTTP 302 redirect",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusFound, "" },
			check:   checkUnknown,
		},
		{
			name:    "HTTP 429 stays RateLimitedError",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusTooManyRequests, "busy" },
			check:   checkRateLimited,
		},
		{
			name: "SOAP ErrorServerBusy stays RateLimitedError",
			respond: func(s *syntheticEWS, action string) (int, string) {
				return http.StatusOK, s.envelope(errorMessage(action, wire.CodeServerBusy))
			},
			check: checkRateLimited,
		},
		{
			name: "SOAP ErrorExceededConnectionCount stays RateLimitedError",
			respond: func(s *syntheticEWS, action string) (int, string) {
				return http.StatusOK, s.envelope(errorMessage(action, wire.CodeExceededConnectionCount))
			},
			check: checkRateLimited,
		},
		{
			name: "SOAP ErrorInvalidChangeKey is conflict",
			respond: func(s *syntheticEWS, action string) (int, string) {
				return http.StatusOK, s.envelope(errorMessage(action, "ErrorInvalidChangeKey"))
			},
			check: func(t *testing.T, op opCase, err error) {
				t.Helper()
				if !errors.Is(err, appmail.ErrDraftChanged) {
					t.Fatalf("%s error = %v, want ErrDraftChanged", op.name, err)
				}
			},
		},
		{
			name:    "HTTP 400 definite rejection",
			respond: func(*syntheticEWS, string) (int, string) { return http.StatusBadRequest, "bad request" },
			check: func(t *testing.T, op opCase, err error) {
				t.Helper()
				if !errors.Is(err, op.rejected) {
					t.Fatalf("%s error = %v, want %v", op.name, err, op.rejected)
				}
			},
		},
	}

	for _, op := range ops {
		for _, ec := range errCases {
			t.Run(op.name+"/"+ec.name, func(t *testing.T) {
				t.Parallel()
				var srv *syntheticEWS
				scripts := map[string]func(string) (int, string){
					"GetItem": func(string) (int, string) {
						return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(nil)))
					},
					op.action: func(string) (int, string) {
						return ec.respond(srv, op.action)
					},
				}
				prov, accountID, server, s := newDraftProvider(t, scripts)
				srv = s
				err := op.run(t, prov, accountID)
				ec.check(t, op, err)
				if got := server.count(op.action); got != 1 {
					t.Fatalf("%s sent %d %s requests, want 1: draft writes are never retried", op.name, got, op.action)
				}
			})
		}
	}
}

func TestEWSDraftWritesPreDispatchNetworkFailureMapsToServiceUnavailable(t *testing.T) {
	t.Parallel()

	for name, run := range map[string]struct {
		fn       func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error
		rejected error
		unknown  error
	}{
		"CreateServerDraft": {
			fn: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				_, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), draftContent(t, "s", "b", []string{"bob@example.test"}), nil)
				return err
			},
			rejected: appmail.ErrDraftSaveRejected,
			unknown:  appmail.ErrDraftSaveOutcomeUnknown,
		},
		"UpdateServerDraft": {
			fn: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, "ck-1"), draftContent(t, "New subject", "Synthetic body", []string{"bob@example.test"}))
				if err != nil {
					t.Fatal(err)
				}
				_, err = prov.UpdateServerDraft(t.Context(), accountID, update)
				return err
			},
			rejected: appmail.ErrDraftSaveRejected,
			unknown:  appmail.ErrDraftSaveOutcomeUnknown,
		},
		"DiscardServerDraft": {
			fn: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				version, err := domainmail.NewDraftVersion("ck-1")
				if err != nil {
					t.Fatal(err)
				}
				id, err := domainshared.NewMessageID("draft-1")
				if err != nil {
					t.Fatal(err)
				}
				return prov.DiscardServerDraft(t.Context(), accountID, id, version)
			},
			rejected: appmail.ErrDraftDiscardRejected,
			unknown:  appmail.ErrDraftDiscardOutcomeUnknown,
		},
		"SendSavedDraft": {
			fn: func(t *testing.T, prov *provider.Provider, accountID domainshared.AccountID) error {
				return prov.SendSavedDraft(t.Context(), accountID, heldDraft(t, accountID, "ck-1"))
			},
			rejected: appmail.ErrSendRejected,
			unknown:  appmail.ErrSendOutcomeUnknown,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prov, accountID, _, srv := newDraftProvider(t, map[string]func(string) (int, string){})
			// Close the listener and drain any idle keep-alive socket from ConnectAccount
			// with a read probe so the subsequent write fails cleanly at TCP dial before
			// transmitting any bytes.
			srv.tlsSrv.Close()
			probeID, _ := domainshared.NewMessageID("probe-draft")
			_, _ = prov.LoadServerDraft(t.Context(), accountID, probeID)

			err := run.fn(t, prov, accountID)
			if !errors.Is(err, appshared.ErrServiceUnavailable) {
				t.Fatalf("%s error = %v, want ErrServiceUnavailable", name, err)
			}
			if errors.Is(err, run.rejected) {
				t.Fatalf("%s pre-dispatch network failure must not wrap %v: %v", name, run.rejected, err)
			}
			if errors.Is(err, run.unknown) {
				t.Fatalf("%s pre-dispatch network failure must not wrap %v: %v", name, run.unknown, err)
			}
		})
	}
}

func TestHTMLDraftsWriteTheHTMLPartAndAnHTMLBody(t *testing.T) {
	t.Parallel()
	const fragment = "<p><b>Synthetic</b> body</p>"
	var srv *syntheticEWS
	prov, accountID, server, s := newDraftProvider(t, map[string]func(string) (int, string){
		"CreateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("CreateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-1"/></t:Message>`))
		},
		"GetItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("GetItem", draftItemXML(nil)))
		},
		"UpdateItem": func(string) (int, string) {
			return http.StatusOK, srv.envelope(itemMessage("UpdateItem", `<t:Message><t:ItemId Id="draft-1" ChangeKey="ck-2"/></t:Message>`))
		},
	})
	srv = s
	html, err := domainmail.NewHTMLOutgoingBody(fragment, "Synthetic body")
	if err != nil {
		t.Fatal(err)
	}
	content := draftContent(t, "Synthetic subject", "", []string{"bob@example.test"}).WithBody(html)

	if _, err := prov.CreateServerDraft(t.Context(), accountID, domainmail.NewDraftOperationID(), content, nil); err != nil {
		t.Fatalf("CreateServerDraft() error = %v", err)
	}
	mime, err := base64.StdEncoding.DecodeString(extractXMLText(server.last("CreateItem"), "MimeContent"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mime), "multipart/alternative") ||
		!strings.Contains(string(mime), base64.StdEncoding.EncodeToString([]byte("Synthetic body"))) {
		t.Errorf("the MIME lacks the plain part:\n%s", mime)
	}
	htmlPart := regexp.MustCompile(`text/html; charset=utf-8\r?\nContent-Transfer-Encoding: base64\r?\n\r?\n([A-Za-z0-9+/=\r\n]+)`).FindSubmatch(mime)
	if htmlPart == nil {
		t.Fatalf("the MIME lacks the HTML part:\n%s", mime)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(string(htmlPart[1])))
	if err != nil || !strings.Contains(string(decoded), "<body>"+fragment+"</body>") {
		t.Errorf("the HTML part = %q, want the fragment in a document", decoded)
	}

	update, err := domainmail.NewDraftUpdate(heldDraft(t, accountID, "ck-1"), content)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.UpdateServerDraft(t.Context(), accountID, update); err != nil {
		t.Fatalf("UpdateServerDraft() error = %v", err)
	}
	if body := server.last("UpdateItem"); !strings.Contains(body, `<Body BodyType="HTML">&lt;p&gt;&lt;b&gt;Synthetic&lt;/b&gt; body&lt;/p&gt;</Body>`) {
		t.Errorf("UpdateItem body lacks the HTML body\n%s", body)
	}
}
