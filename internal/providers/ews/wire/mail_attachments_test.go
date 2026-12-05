package wire

import "testing"

func TestGetMessageMetadata_RequestsHasAttachmentsOnEveryVersion(t *testing.T) {
	t.Parallel()
	ids := ItemIDs{ItemID{ID: "i1"}}
	for _, v := range []Version{Exchange2007SP1, Exchange2010SP2, Exchange2013} {
		assertOrder(t, encode(t, GetMessageMetadata{IDs: ids}, v), `FieldURI="item:HasAttachments"`)
	}
}

func TestItem_HasAttachmentsAcceptsOnlyBooleanForms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		element   string
		wantValue bool
		wantKnown bool
	}{
		{"true", `<t:HasAttachments>true</t:HasAttachments>`, true, true},
		{"false", `<t:HasAttachments>false</t:HasAttachments>`, false, true},
		{"one", `<t:HasAttachments>1</t:HasAttachments>`, true, true},
		{"zero", `<t:HasAttachments>0</t:HasAttachments>`, false, true},
		{"padded", "<t:HasAttachments>\n true \n</t:HasAttachments>", true, true},
		{"upper case is not xs:boolean", `<t:HasAttachments>TRUE</t:HasAttachments>`, false, false},
		{"garbled", `<t:HasAttachments>maybe</t:HasAttachments>`, false, false},
		{"empty", `<t:HasAttachments></t:HasAttachments>`, false, false},
		{"self closed", `<t:HasAttachments/>`, false, false},
		{"absent", ``, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp := decode[ItemResponse](t, `<m:GetItemResponse><m:ResponseMessages>`+
				`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+
				`<t:Message><t:ItemId Id="m1"/><t:ItemClass>IPM.Note</t:ItemClass>`+tc.element+`</t:Message>`+
				`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
			msg, err := resp.Messages.Single()
			if err != nil || len(msg.Items.Items) != 1 {
				t.Fatalf("an invalid HasAttachments must not fail decoding: %+v, %v", msg, err)
			}
			value, known := msg.Items.Items[0].HasAttachments.Get()
			if value != tc.wantValue || known != tc.wantKnown {
				t.Fatalf("HasAttachments.Get() = (%v, %v), want (%v, %v)", value, known, tc.wantValue, tc.wantKnown)
			}
		})
	}
}
