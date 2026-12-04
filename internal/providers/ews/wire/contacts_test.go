package wire

import (
	"errors"
	"testing"
)

func TestResolveNames_Encode(t *testing.T) {
	t.Parallel()
	modern := encode(t, ResolveNames{Entry: "alex"}, Exchange2010SP2)
	assertOrder(t, modern, `ReturnFullContactData="true" SearchScope="ActiveDirectory" ContactDataShape="AllProperties"`,
		`<UnresolvedEntry>alex</UnresolvedEntry>`)
	assertAbsent(t, encode(t, ResolveNames{Entry: "alex"}, Exchange2010SP1), `ContactDataShape`)
	if _, err := EncodeRequest(ResolveNames{Entry: " "}, Exchange2010); err == nil {
		t.Fatal("blank entry must fail")
	}
}

func TestResolveNames_Decode(t *testing.T) {
	t.Parallel()
	resp := decode[ResolveNamesResponse](t, `<m:ResolveNamesResponse><m:ResponseMessages>
<m:ResolveNamesResponseMessage ResponseClass="Warning"><m:MessageText>Multiple results were found.</m:MessageText>
<m:ResponseCode>ErrorNameResolutionMultipleResults</m:ResponseCode><m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>
<m:ResolutionSet TotalItemsInView="2" IncludesLastItemInRange="true">
 <t:Resolution><t:Mailbox><t:Name>Alex</t:Name><t:EmailAddress>alex@example.test</t:EmailAddress><t:RoutingType>SMTP</t:RoutingType></t:Mailbox></t:Resolution>
 <t:Resolution><t:Mailbox><t:Name>Alex Legacy</t:Name><t:EmailAddress>/o=Example/cn=Recipients/cn=alexl</t:EmailAddress><t:RoutingType>EX</t:RoutingType></t:Mailbox>
  <t:Contact><t:DisplayName>Alex Legacy</t:DisplayName><t:EmailAddresses>
   <t:Entry Key="EmailAddress1">X500:/o=Example/cn=alexl</t:Entry><t:Entry Key="EmailAddress2">SMTP:alex.legacy@example.test</t:Entry>
  </t:EmailAddresses></t:Contact></t:Resolution>
</m:ResolutionSet></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`)
	msg, _ := resp.Messages.Single()
	results, err := msg.Results()
	if err != nil || len(results) != 2 {
		t.Fatalf("Results = %d, %v", len(results), err)
	}
	want := []string{"alex@example.test", "alex.legacy@example.test"}
	for i, r := range results {
		if got, ok := r.SMTPAddress(); !ok || got != want[i] {
			t.Errorf("result %d SMTP = %q, %v", i, got, ok)
		}
	}

	none := decode[ResolveNamesResponse](t, `<m:ResolveNamesResponse><m:ResponseMessages>
<m:ResolveNamesResponseMessage ResponseClass="Error"><m:MessageText>No results were found.</m:MessageText>
<m:ResponseCode>ErrorNameResolutionNoResults</m:ResponseCode></m:ResolveNamesResponseMessage></m:ResponseMessages></m:ResolveNamesResponse>`)
	msg, _ = none.Messages.Single()
	if results, err := msg.Results(); err != nil || results == nil || len(results) != 0 {
		t.Fatalf("no results = %v, %v", results, err)
	}

	failed := ResolveNamesMessage{ResponseMessage: ResponseMessage{Class: ClassError, Code: CodeServerBusy}}
	if _, err := failed.Results(); !HasCode(err, CodeServerBusy) {
		t.Fatalf("error = %v", err)
	}
}

func TestExpandDL(t *testing.T) {
	t.Parallel()
	assertOrder(t, encode(t, ExpandDL{EmailAddress: "team@example.test"}, Exchange2007SP1),
		`<ExpandDL xmlns="`+NSMessages+`"><Mailbox><EmailAddress xmlns="`+NSTypes+`">team@example.test</EmailAddress></Mailbox>`)
	resp := decode[ExpandDLResponse](t, `<m:ExpandDLResponse><m:ResponseMessages><m:ExpandDLResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:DLExpansion TotalItemsInView="2" IncludesLastItemInRange="true">
<t:Mailbox><t:EmailAddress>one@example.test</t:EmailAddress><t:MailboxType>Mailbox</t:MailboxType></t:Mailbox>
<t:Mailbox><t:EmailAddress>nested@example.test</t:EmailAddress><t:MailboxType>PublicDL</t:MailboxType></t:Mailbox>
</m:DLExpansion></m:ExpandDLResponseMessage></m:ResponseMessages></m:ExpandDLResponse>`)
	msg, _ := resp.Messages.Single()
	if len(msg.Members) != 2 || msg.Members[1].MailboxType != "PublicDL" {
		t.Fatalf("members = %+v", msg.Members)
	}
}

func TestGetUserPhoto(t *testing.T) {
	t.Parallel()
	op := GetUserPhoto{Email: "alex@example.test"}
	if _, err := EncodeRequest(op, Exchange2010SP2); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("GetUserPhoto on 2010 err = %v", err)
	}
	assertOrder(t, encode(t, op, Exchange2013), `<Email>alex@example.test</Email>`, `<SizeRequested>HR96x96</SizeRequested>`)

	resp := decode[GetUserPhotoResponse](t, `<m:GetUserPhotoResponse ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>
<m:HasChanged>true</m:HasChanged><m:PictureData>iVBO
Rw==</m:PictureData></m:GetUserPhotoResponse>`)
	pic, err := resp.Picture()
	if err != nil || string(pic) != "\x89PNG" {
		t.Fatalf("Picture = %q, %v", pic, err)
	}
}

func TestAttachments(t *testing.T) {
	t.Parallel()
	assertOrder(t, encode(t, GetAttachment{IDs: []string{"a1", "a2"}}, Exchange2007SP1),
		`<AttachmentIds>`, `<AttachmentId xmlns="`+NSTypes+`" Id="a1">`, `Id="a2"`)

	create := CreateAttachment{Parent: ItemID{ID: "draft", ChangeKey: "k"}, Files: []FileAttachment{{Name: "a.txt", ContentType: "text/plain", Content: []byte("hi")}}}
	assertOrder(t, encode(t, create, Exchange2007SP1), `<ParentItemId Id="draft" ChangeKey="k">`,
		`<FileAttachment`, `<Name>a.txt</Name>`, `<ContentType>text/plain</ContentType>`, `<Content>aGk=</Content>`)
	create.Files[0].IsContactPhoto = true
	if _, err := EncodeRequest(create, Exchange2007SP1); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("contact photo on 2007 err = %v", err)
	}

	resp := decode[AttachmentResponse](t, `<m:GetAttachmentResponse><m:ResponseMessages><m:GetAttachmentResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:Attachments><t:FileAttachment><t:AttachmentId Id="a1"/><t:Name>a.txt</t:Name>
<t:Content>aG
k=</t:Content></t:FileAttachment></m:Attachments></m:GetAttachmentResponseMessage></m:ResponseMessages></m:GetAttachmentResponse>`)
	msg, _ := resp.Messages.Single()
	att, _ := msg.Attachments.Single()
	if data, err := att.Decode(); err != nil || string(data) != "hi" || att.XMLName.Local != "FileAttachment" {
		t.Fatalf("attachment = %q, %v", data, err)
	}

	del := decode[DeleteAttachmentResponse](t, `<m:DeleteAttachmentResponse><m:ResponseMessages><m:DeleteAttachmentResponseMessage ResponseClass="Success">
<m:ResponseCode>NoError</m:ResponseCode><m:RootItemId RootItemId="draft" RootItemChangeKey="k2"/></m:DeleteAttachmentResponseMessage></m:ResponseMessages></m:DeleteAttachmentResponse>`)
	dmsg, _ := del.Messages.Single()
	if dmsg.RootItemID == nil || dmsg.RootItemID.RootItemChangeKey != "k2" {
		t.Fatalf("root = %+v", dmsg.RootItemID)
	}
}
