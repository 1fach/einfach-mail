package wire

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGetMessageMetadata_PreviewGatedTo2013(t *testing.T) {
	t.Parallel()
	ids := ItemIDs{ItemID{ID: "i1"}}
	old := encode(t, GetMessageMetadata{IDs: ids}, Exchange2010SP2)
	assertOrder(t, old, `FieldURI="message:InternetMessageId"`, `PropertyTag="0x1090"`, `PropertyTag="0xe07"`)
	assertAbsent(t, old, `item:Preview`, `item:Flag"`)
	assertOrder(t, encode(t, GetMessageMetadata{IDs: ids}, Exchange2013), `FieldURI="item:Preview"`, `FieldURI="item:Flag"`)
}

func TestGetItem_BatchBounds(t *testing.T) {
	t.Parallel()
	ids := make(ItemIDs, MaxGetItemBatch+1)
	for i := range ids {
		ids[i] = ItemID{ID: "i"}
	}
	if _, err := EncodeRequest(GetMimeContent{IDs: ids}, Exchange2010); err == nil {
		t.Fatal("oversized batch must fail")
	}
	if _, err := EncodeRequest(GetItemBody{}, Exchange2010); err == nil {
		t.Fatal("empty batch must fail")
	}
	chunks := ChunkItemIDs(ids, 200)
	if len(chunks) != 2 || len(chunks[0]) != MaxGetItemBatch || len(chunks[1]) != 1 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	assertOrder(t, encode(t, GetMimeContent{IDs: ids[:1]}, Exchange2010), `<IncludeMimeContent`, `>true</IncludeMimeContent>`)
	assertOrder(t, encode(t, GetItemBody{IDs: ids[:1]}, Exchange2010), `>Best</BodyType>`, `FieldURI="item:Body"`, `FieldURI="item:Attachments"`)
}

func TestGetItem_RecipientPathsAreOptIn(t *testing.T) {
	t.Parallel()
	ids := ItemIDs{ItemID{ID: "i"}}
	for _, v := range []Version{Exchange2007SP1, Exchange2013SP1} {
		mime := encode(t, GetMimeContent{IDs: ids, Recipients: true}, v)
		assertOrder(t, mime, `>true</IncludeMimeContent>`, `<AdditionalProperties `, `FieldURI="message:ToRecipients"`, `FieldURI="message:CcRecipients"`, `FieldURI="message:BccRecipients"`)
		body := encode(t, GetItemBody{IDs: ids, Recipients: true}, v)
		assertOrder(t, body, `>Best</BodyType>`, `FieldURI="item:Body"`, `FieldURI="item:Attachments"`, `FieldURI="message:ToRecipients"`, `FieldURI="message:CcRecipients"`, `FieldURI="message:BccRecipients"`)
		for _, request := range []string{
			encode(t, GetMimeContent{IDs: ids}, v),
			encode(t, GetItemBody{IDs: ids}, v),
		} {
			assertAbsent(t, request, `message:ToRecipients`, `message:CcRecipients`, `message:BccRecipients`)
		}
	}
}

func TestItem_DecodeMessageVariants(t *testing.T) {
	t.Parallel()
	resp := decode[ItemResponse](t, `<m:GetItemResponse><m:ResponseMessages>
<m:GetItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Items>
 <t:Message><t:ItemId Id="m1" ChangeKey="k1"/><t:ItemClass>IPM.Note</t:ItemClass><t:Subject>Hello</t:Subject><t:Body BodyType="HTML"/>
  <t:DateTimeReceived>2026-01-02T03:04:05Z</t:DateTimeReceived>
  <t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x1090" PropertyType="Integer"/><t:Value>2</t:Value></t:ExtendedProperty>
  <t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x0e07" PropertyType="Integer"/><t:Value>257</t:Value></t:ExtendedProperty>
  <t:Sender><t:Mailbox><t:Name>Legacy</t:Name><t:EmailAddress>/O=EXAMPLE/CN=RECIPIENTS/CN=LEGACY</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox></t:Sender>
  <t:ToRecipients><t:Mailbox><t:EmailAddress>SMTP:to@example.test</t:EmailAddress></t:Mailbox></t:ToRecipients>
  <t:IsRead>false</t:IsRead></t:Message>
 <t:Message><t:ItemId Id="draft"/><t:ItemClass>IPM.Note</t:ItemClass><t:IsDraft>true</t:IsDraft><t:DateTimeCreated>2026-02-03T04:05:06Z</t:DateTimeCreated></t:Message>
 <t:MeetingRequest><t:ItemId Id="mr"/><t:ItemClass>IPM.Schedule.Meeting.Request</t:ItemClass><t:Flag><t:FlagStatus>Complete</t:FlagStatus></t:Flag></t:MeetingRequest>
 <t:Message><t:ItemId Id="ndr"/><t:ItemClass>REPORT.IPM.Note.NDR</t:ItemClass></t:Message>
</m:Items></m:GetItemResponseMessage></m:ResponseMessages></m:GetItemResponse>`)
	msg, err := resp.Messages.Single()
	if err != nil || len(msg.Items.Items) != 4 {
		t.Fatalf("message = %+v, %v", msg, err)
	}
	items := msg.Items.Items

	m := items[0]
	if m.Kind() != "Message" || m.Subject != "Hello" || m.BodyText() != "" || m.FlagStatus() != Flagged || !m.ReadReceiptPending() {
		t.Fatalf("message = %+v", m)
	}
	if at, ok := m.ReceivedAt(); !ok || !at.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("ReceivedAt = %v, %v", at, ok)
	}
	if _, ok := m.Sender.Mailbox.SMTPAddress(); ok {
		t.Fatal("EX sender must not resolve to SMTP without a lookup")
	}
	if addr, ok := m.ToRecipients[0].SMTPAddress(); !ok || addr != "to@example.test" {
		t.Fatalf("to = %q, %v", addr, ok)
	}

	if at, ok := items[1].ReceivedAt(); !ok || at.Month() != time.February {
		t.Fatalf("draft ReceivedAt fallback = %v, %v", at, ok)
	}
	if items[2].Kind() != "MeetingRequest" || items[2].FlagStatus() != FlagComplete {
		t.Fatalf("meeting = %+v", items[2])
	}
	for _, it := range items {
		if !IsMailClass(it.ItemClass) {
			t.Errorf("IsMailClass(%q) = false", it.ItemClass)
		}
	}
	if IsMailClass("IPM.Appointment") || IsMailClass("IPM.Notebook") {
		t.Fatal("non-mail classes accepted")
	}
}

func TestSyncFolderItems(t *testing.T) {
	t.Parallel()
	op := SyncFolderItems{Folder: FolderID{ID: "inbox-id"}, SyncState: "s"}
	assertOrder(t, encode(t, op, Exchange2010), `IdOnly`, `<SyncFolderId>`, `<SyncState>s</SyncState>`,
		`<MaxChangesReturned>200</MaxChangesReturned>`, `<SyncScope>NormalItems</SyncScope>`)
	assertAbsent(t, encode(t, op, Exchange2007SP1), `SyncScope`)
	if _, err := EncodeRequest(SyncFolderItems{Folder: FolderID{ID: "f"}, MaxChanges: 513}, Exchange2010); err == nil {
		t.Fatal("MaxChanges above 512 must fail")
	}

	resp := decode[SyncFolderItemsResponse](t, `<m:SyncFolderItemsResponse><m:ResponseMessages>
<m:SyncFolderItemsResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:SyncState>s2</m:SyncState>
<m:IncludesLastItemInRange>false</m:IncludesLastItemInRange><m:Changes>
 <t:Create><t:Message><t:ItemId Id="new"/></t:Message></t:Create>
 <t:ReadFlagChange><t:ItemId Id="read"/><t:IsRead>true</t:IsRead></t:ReadFlagChange>
 <t:Delete><t:ItemId Id="gone"/></t:Delete>
</m:Changes></m:SyncFolderItemsResponseMessage></m:ResponseMessages></m:SyncFolderItemsResponse>`)
	msg, _ := resp.Messages.Single()
	changes := msg.Changes.Items
	if msg.SyncState != "s2" || msg.IncludesLastItemInRange || len(changes) != 3 {
		t.Fatalf("message = %+v", msg)
	}
	want := []struct {
		kind ChangeKind
		id   string
	}{{ChangeCreate, "new"}, {ChangeReadFlagChange, "read"}, {ChangeDelete, "gone"}}
	for i, w := range want {
		id, ok := changes[i].ID()
		if changes[i].Kind() != w.kind || !ok || id.ID != w.id {
			t.Errorf("change %d = %s %q", i, changes[i].Kind(), id.ID)
		}
	}
	if !changes[1].IsRead {
		t.Fatal("ReadFlagChange lost IsRead")
	}
}

func TestMarkRead_SuppressReadReceiptsGate(t *testing.T) {
	t.Parallel()
	ids := []BaseItemID{ItemID{ID: "i", ChangeKey: "c"}}
	modern := MarkRead(ids, true, Exchange2013SP1)
	assertOrder(t, encode(t, modern, Exchange2013SP1),
		`MessageDisposition="SaveOnly" ConflictResolution="AlwaysOverwrite" SuppressReadReceipts="true"`,
		`Id="i" ChangeKey="c"`, `FieldURI="message:IsRead"`, `<IsRead>true</IsRead>`)
	if _, err := EncodeRequest(modern, Exchange2013); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("SuppressReadReceipts below 2013 SP1 err = %v", err)
	}
	assertAbsent(t, encode(t, MarkRead(ids, true, Exchange2013), Exchange2013), `SuppressReadReceipts`)
	assertAbsent(t, encode(t, MarkRead(ids, false, Exchange2013SP1), Exchange2013SP1), `SuppressReadReceipts`)

	receipts := encode(t, SuppressReadReceipts{IDs: []ItemID{{ID: "i", ChangeKey: "c"}}}, Exchange2007SP1)
	assertOrder(t, receipts, `<CreateItem`, `MessageDisposition="SaveOnly"`, `<SuppressReadReceipt`, `<ReferenceItemId Id="i" ChangeKey="c">`)
}

func TestSetFollowUpFlag(t *testing.T) {
	t.Parallel()
	ids := []BaseItemID{ItemID{ID: "i"}}
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	flagged, err := SetFollowUpFlag(ids, Flagged, now)
	if err != nil {
		t.Fatal(err)
	}
	assertOrder(t, encode(t, flagged, Exchange2007SP1),
		`<SetItemField`, `PropertyTag="0x1090"`, `<Value>2</Value>`,
		`PropertyTag="0xe2b"`, `<Value>1</Value>`,
		`PropertyId="34096"`, `<Value>Follow up</Value>`,
		`<DeleteItemField`, `PropertyTag="0x1091"`)

	complete, _ := SetFollowUpFlag(ids, FlagComplete, now)
	assertOrder(t, encode(t, complete, Exchange2007SP1), `<Value>1</Value>`, `<Value>2026-03-04T05:06:07Z</Value>`, `PropertyId="33052"`, `<Value>true</Value>`)

	cleared, _ := SetFollowUpFlag(ids, NotFlagged, now)
	got := encode(t, cleared, Exchange2007SP1)
	assertAbsent(t, got, `<SetItemField`)
	if strings.Count(got, "<DeleteItemField") != 4 {
		t.Fatalf("clear must delete four properties:\n%s", got)
	}
	if _, err := SetFollowUpFlag(ids, 0, now); err == nil {
		t.Fatal("unknown status must fail")
	}
}

func TestMoveItem_ReturnNewItemIDsGate(t *testing.T) {
	t.Parallel()
	op := MoveItem{Destination: FolderID{ID: "d", ChangeKey: "dk"}, IDs: ItemIDs{ItemID{ID: "i", ChangeKey: "c"}}}
	assertOrder(t, encode(t, op, Exchange2010SP1), `<MoveItem`, `<ToFolderId>`, `Id="d"></FolderId>`, `Id="i" ChangeKey="c"`, `<ReturnNewItemIds>true</ReturnNewItemIds>`)
	assertAbsent(t, encode(t, op, Exchange2010), `ReturnNewItemIds`, `dk`)
	assertOrder(t, encode(t, CopyItem(op), Exchange2013), `<CopyItem`, `<ReturnNewItemIds>true`)
}

func TestDeleteItem(t *testing.T) {
	t.Parallel()
	op := DeleteItem{Type: DeleteHard, IDs: ItemIDs{ItemID{ID: "i"}}}
	assertOrder(t, encode(t, op, Exchange2013),
		`DeleteType="HardDelete" SendMeetingCancellations="SendToNone" AffectedTaskOccurrences="AllOccurrences" SuppressReadReceipts="true"`)
	assertAbsent(t, encode(t, op, Exchange2010SP2), `SuppressReadReceipts`)

	if DeleteOutcome(ResponseMessage{Class: ClassError, Code: CodeItemNotFound}) != nil {
		t.Fatal("ErrorItemNotFound is an idempotent delete")
	}
	if err := DeleteOutcome(ResponseMessage{Class: ClassError, Code: CodeSchemaValidation}); !HasCode(err, CodeSchemaValidation) {
		t.Fatalf("access denied err = %v", err)
	}
}

func TestMarkAsJunk(t *testing.T) {
	t.Parallel()
	op := MarkAsJunk{IsJunk: true, Move: true, IDs: ItemIDs{ItemID{ID: "i"}}}
	if _, err := EncodeRequest(op, Exchange2010SP2); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("MarkAsJunk on 2010 err = %v", err)
	}
	assertOrder(t, encode(t, op, Exchange2013), `<MarkAsJunk xmlns="`+NSMessages+`" IsJunk="true" MoveItem="true">`)

	resp := decode[MarkAsJunkResponse](t, `<m:MarkAsJunkResponse><m:ResponseMessages><m:MarkAsJunkResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:MovedItemId Id="moved" ChangeKey="mk"/></m:MarkAsJunkResponseMessage></m:ResponseMessages></m:MarkAsJunkResponse>`)
	msg, _ := resp.Messages.Single()
	if msg.MovedItemID == nil || msg.MovedItemID.ID != "moved" {
		t.Fatalf("moved = %+v", msg.MovedItemID)
	}
	if _, err := EncodeRequest(MarkAllItemsAsRead{Read: true, Folders: FolderIDs{FolderID{ID: "f"}}}, Exchange2010SP2); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("MarkAllItemsAsRead on 2010 err = %v", err)
	}
}

func TestCreateMimeMessage(t *testing.T) {
	t.Parallel()
	mime := "From: a@example.test\r\nBcc: hidden@example.test,\r\n other@example.test\r\nSubject: s\r\n\r\nBcc: body text stays\r\n"
	op := CreateMimeMessage{
		Disposition: SendAndSaveCopy,
		SavedFolder: DistinguishedFolderID{ID: "sentitems", ChangeKey: "stale"},
		MIME:        []byte(mime),
		Bcc:         []Mailbox{{EmailAddress: "hidden@example.test"}},
	}
	got := encode(t, op, Exchange2010)
	assertOrder(t, got, `MessageDisposition="SendAndSaveCopy"`, `<SavedItemFolderId>`, `Id="sentitems"`,
		`<MimeContent CharacterSet="UTF-8">`, `PropertyTag="0xe07"`, `<Value>1</Value>`,
		`<BccRecipients><Mailbox><EmailAddress>hidden@example.test</EmailAddress>`)
	assertAbsent(t, got, `stale`, `<Values>`)

	start := strings.Index(got, `CharacterSet="UTF-8">`) + len(`CharacterSet="UTF-8">`)
	raw, err := base64.StdEncoding.DecodeString(got[start : start+strings.Index(got[start:], "<")])
	if err != nil {
		t.Fatal(err)
	}
	if want := "From: a@example.test\r\nSubject: s\r\n\r\nBcc: body text stays\r\n"; string(raw) != want {
		t.Fatalf("MIME = %q, want %q", raw, want)
	}

	draft := encode(t, CreateMimeMessage{Disposition: SaveOnly, SavedFolder: Distinguished("drafts"), MIME: []byte("Subject: d\n\n")}, Exchange2010)
	assertOrder(t, draft, `MessageDisposition="SaveOnly"`, `<Value>9</Value>`)

	sendOnly := encode(t, CreateMimeMessage{Disposition: SendOnly, MIME: []byte("Subject: d\n\n")}, Exchange2010)
	assertAbsent(t, sendOnly, `SavedItemFolderId`, `ExtendedProperty`)

	for name, bad := range map[string]CreateMimeMessage{
		"send only with folder": {Disposition: SendOnly, SavedFolder: Distinguished("sentitems"), MIME: []byte("x")},
		"save without folder":   {Disposition: SaveOnly, MIME: []byte("x")},
		"empty mime":            {Disposition: SendOnly},
		"unknown disposition":   {Disposition: "Later", SavedFolder: Distinguished("drafts"), MIME: []byte("x")},
	} {
		if _, err := EncodeRequest(bad, Exchange2010); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestSendItem(t *testing.T) {
	t.Parallel()
	op := SendItem{
		IDs:              ItemIDs{ItemID{ID: "draft-1", ChangeKey: "ck-1"}},
		SaveItemToFolder: true,
		SavedFolder:      DistinguishedFolderID{ID: "sentitems", ChangeKey: "stale"},
	}
	got := encode(t, op, Exchange2010)
	assertOrder(t, got,
		`<SendItem xmlns="`+NSMessages+`" SaveItemToFolder="true">`,
		`<ItemIds>`, `Id="draft-1" ChangeKey="ck-1"`,
		`<SavedItemFolderId>`, `Id="sentitems"`,
	)
	assertAbsent(t, got, `stale`)
	if _, err := EncodeRequest(SendItem{}, Exchange2010); err == nil {
		t.Fatal("SendItem without IDs must fail")
	}
	if _, err := EncodeRequest(SendItem{IDs: ItemIDs{ItemID{ID: "d"}}, SaveItemToFolder: true}, Exchange2010); err == nil {
		t.Fatal("SendItem SaveItemToFolder without SavedFolder must fail")
	}
}
