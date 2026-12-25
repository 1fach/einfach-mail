package wire

import (
	"strings"
	"testing"
)

func TestUpdateDraftMessage_SetsChangedFieldsAndClearsEmptiedLists(t *testing.T) {
	t.Parallel()
	subject, body := "New subject", Body{Type: "Text", Content: "New body"}
	to := []Mailbox{{EmailAddress: "bob@example.test", RoutingType: "SMTP"}}
	empty := []Mailbox{}
	op, err := UpdateDraftMessage(ItemID{ID: "draft-1", ChangeKey: "ck-1"}, DraftPatch{Subject: &subject, Body: &body, To: &to, Cc: &empty})
	if err != nil {
		t.Fatalf("UpdateDraftMessage() error = %v", err)
	}
	got := plain(encode(t, op, Exchange2013SP1))
	assertOrder(t, got,
		`MessageDisposition="SaveOnly"`, `ConflictResolution="NeverOverwrite"`,
		`<ItemId Id="draft-1" ChangeKey="ck-1">`,
		`<FieldURI FieldURI="item:Subject">`, `<Subject>New subject</Subject>`,
		`<FieldURI FieldURI="item:Body">`, `<Body BodyType="Text">New body</Body>`,
		`<FieldURI FieldURI="message:ToRecipients">`, `<ToRecipients><Mailbox><EmailAddress>bob@example.test</EmailAddress>`,
		`<DeleteItemField><FieldURI FieldURI="message:CcRecipients">`,
	)
	if strings.Contains(got, "BccRecipients") {
		t.Errorf("an unchanged list was sent:\n%s", got)
	}
}

func TestUpdateDraftMessage_RefusesAnEmptyPatch(t *testing.T) {
	t.Parallel()
	if _, err := UpdateDraftMessage(ItemID{ID: "draft-1", ChangeKey: "ck-1"}, DraftPatch{}); err == nil {
		t.Fatal("an empty patch built an UpdateItem")
	}
}

func TestGetDraftForEdit_AsksForBestBodyAndTheOperationTag(t *testing.T) {
	t.Parallel()
	got := plain(encode(t, GetDraftForEdit{IDs: ItemIDs{ItemID{ID: "draft-1"}}}, Exchange2013SP1))
	for _, want := range []string{
		`<BodyType>Best</BodyType>`, `FieldURI="item:Body"`, `FieldURI="item:IsDraft"`, `FieldURI="item:HasAttachments"`,
		`FieldURI="message:BccRecipients"`, `PropertyName="EinfachMailDraftOperationId"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("GetItem lacks %s\n%s", want, got)
		}
	}
	if strings.Contains(got, `<BodyType>Text</BodyType>`) {
		t.Errorf("GetItem asks for Text, which flattens an HTML body:\n%s", got)
	}
}

func TestFindDraftByOperation_FiltersOnTheTagAndAsksForTwo(t *testing.T) {
	t.Parallel()
	got := plain(encode(t, FindDraftByOperation{Folder: Distinguished("drafts"), OperationID: "0b8a7a54-0000-4000-8000-000000000001"}, Exchange2013SP1))
	assertOrder(t, got,
		`MaxEntriesReturned="2"`, `<IsEqualTo>`, `PropertyName="EinfachMailDraftOperationId"`,
		`<Constant Value="0b8a7a54-0000-4000-8000-000000000001">`, `<DistinguishedFolderId Id="drafts">`)
	if _, err := (FindDraftByOperation{Folder: Distinguished("drafts")}).Body(Exchange2013SP1); err == nil {
		t.Error("a lookup without an operation ID was built")
	}
}

func TestCreateMimeMessage_ExtraPropertiesFollowTheMessageFlags(t *testing.T) {
	t.Parallel()
	op := CreateMimeMessage{
		Disposition: SaveOnly, SavedFolder: Distinguished("drafts"), MIME: []byte("Subject: x\r\n\r\nbody"),
		ExtraProperties: []ExtendedProperty{{FieldURI: DraftOperationProperty, Value: "op-1"}},
	}
	got := plain(encode(t, op, Exchange2013SP1))
	assertOrder(t, got, `PropertyTag="0xe07"`, `<Value>9</Value>`, `PropertyName="EinfachMailDraftOperationId"`, `<Value>op-1</Value>`)
}

func TestItem_IsDraftIsAnOptionalBoolean(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		xml        string
		value, set bool
	}{
		"true":    {`<t:IsDraft>true</t:IsDraft>`, true, true},
		"false":   {`<t:IsDraft>false</t:IsDraft>`, false, true},
		"one":     {`<t:IsDraft>1</t:IsDraft>`, true, true},
		"absent":  {``, false, false},
		"garbled": {`<t:IsDraft>yes</t:IsDraft>`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			resp := decode[ItemResponse](t, `<m:GetItemResponse><m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message><t:ItemId Id="a"/>`+tc.xml+`</t:Message></m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
			item := resp.Messages.Items[0].Items.Items[0]
			value, known := item.IsDraft.Get()
			if value != tc.value || known != tc.set {
				t.Errorf("IsDraft = (%v, %v), want (%v, %v)", value, known, tc.value, tc.set)
			}
		})
	}
}

// plain drops namespace declarations so assertions read as element names.
func plain(body string) string {
	for {
		start := strings.Index(body, ` xmlns="`)
		if start < 0 {
			return body
		}
		end := strings.Index(body[start+8:], `"`)
		body = body[:start] + body[start+8+end+1:]
	}
}
