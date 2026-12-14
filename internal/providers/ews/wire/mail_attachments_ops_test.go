package wire

import (
	"fmt"
	"strings"
	"testing"
)

func TestGetItemAttachmentsShapeAndMetadata(t *testing.T) {
	t.Parallel()
	op := GetItemAttachments{IDs: ItemIDs{ItemID{ID: "msg-1"}}}
	if !op.ReadOnly() || op.MinVersion() != Exchange2007SP1 || op.Action() != "GetItem" {
		t.Fatalf("unexpected GetItemAttachments metadata: readonly=%v min=%v action=%q", op.ReadOnly(), op.MinVersion(), op.Action())
	}
	xmlOut := encode(t, op, Exchange2007SP1)
	assertOrder(t, xmlOut, `>IdOnly</BaseShape>`, `FieldURI="item:Attachments"`, `Id="msg-1"`)
}

func TestAttachmentSizeOptionalInt64AndRedaction(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		sizeElem  string
		wantVal   int64
		wantKnown bool
	}{
		{"valid", `<t:Size>4096</t:Size>`, 4096, true},
		{"padded", `<t:Size> 128 </t:Size>`, 128, true},
		{"missing", ``, 0, false},
		{"empty", `<t:Size/>`, 0, false},
		{"malformed", `<t:Size>not-a-number</t:Size>`, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			resp := decode[ItemResponse](t, `<m:GetItemResponse><m:ResponseMessages>`+
				`<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>`+
				`<t:Message><t:ItemId Id="m1"/><t:Attachments>`+
				`<t:FileAttachment><t:AttachmentId Id="att-secret"/><t:Name>secret.pdf</t:Name><t:ContentType>application/pdf</t:ContentType>`+
				tc.sizeElem+`</t:FileAttachment></t:Attachments></t:Message>`+
				`</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
			msg, err := resp.Messages.Single()
			if err != nil {
				t.Fatalf("Single msg: %v", err)
			}
			it, err := msg.Items.Single()
			if err != nil {
				t.Fatalf("Single item: %v", err)
			}
			att, err := it.Attachments.Single()
			if err != nil {
				t.Fatalf("Single attachment: %v", err)
			}
			got, known := att.Size.Get()
			if got != tc.wantVal || known != tc.wantKnown {
				t.Fatalf("Size.Get() = (%d, %v), want (%d, %v)", got, known, tc.wantVal, tc.wantKnown)
			}

			for _, verb := range []string{"%s", "%v", "%+v", "%#v"} {
				for _, val := range []any{att, att.AttachmentID, FileAttachment{Name: "secret.pdf", Content: []byte("secret-bytes")}} {
					rendered := fmt.Sprintf(verb, val)
					if strings.Contains(rendered, "secret") || strings.Contains(rendered, "att-secret") {
						t.Errorf("%T %s leaked sensitive field in %q", val, verb, rendered)
					}
				}
			}
		})
	}
}
