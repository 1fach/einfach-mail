package wire

import (
	"errors"
	"testing"
)

func TestSyncFolderHierarchy_Encode(t *testing.T) {
	t.Parallel()
	got := encode(t, SyncFolderHierarchy{SyncState: "state-1"}, Exchange2007SP1)
	assertOrder(t, got,
		`<SyncFolderHierarchy xmlns="`+NSMessages+`">`,
		`<FolderShape>`, `IdOnly`, `FieldURI="folder:DisplayName"`, `PropertyTag="0x10f4"`, `</FolderShape>`,
		`<SyncFolderId>`, `Id="msgfolderroot"`, `</SyncFolderId>`,
		`<SyncState>state-1</SyncState>`)
	assertAbsent(t, encode(t, SyncFolderHierarchy{}, Exchange2007SP1), `<SyncState>`)
}

func TestSyncFolderHierarchy_Decode(t *testing.T) {
	t.Parallel()
	resp := decode[SyncFolderHierarchyResponse](t, `<m:SyncFolderHierarchyResponse><m:ResponseMessages>
<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>
<m:SyncState>next</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange>
<m:Changes>
 <t:Create><t:Folder><t:FolderId Id="f1" ChangeKey="k1"/><t:ParentFolderId Id="root"/><t:DisplayName>Projects</t:DisplayName><t:UnreadCount>3</t:UnreadCount></t:Folder></t:Create>
 <t:Update><t:Folder><t:FolderId Id="f2"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Hidden</t:DisplayName>
  <t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x10f4" PropertyType="Boolean"/><t:Value>true</t:Value></t:ExtendedProperty></t:Folder></t:Update>
 <t:Create><t:CalendarFolder><t:FolderId Id="cal"/><t:FolderClass>IPF.Appointment</t:FolderClass></t:CalendarFolder></t:Create>
 <t:Delete><t:FolderId Id="gone"/></t:Delete>
</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`)
	msg, err := resp.Messages.Single()
	if err != nil || msg.Err() != nil {
		t.Fatalf("message: %v, %v", err, msg.Err())
	}
	if msg.SyncState != "next" || !msg.IncludesLastFolderInRange || len(msg.Changes.Items) != 4 {
		t.Fatalf("message = %+v", msg)
	}
	changes := msg.Changes.Items

	created, ok := changes[0].Folder()
	if changes[0].Kind() != ChangeCreate || !ok || created.FolderID.ID != "f1" || created.ParentFolderID.ID != "root" ||
		created.UnreadCount != 3 || created.Hidden() || !created.IsMail() {
		t.Fatalf("create = %+v", created)
	}
	updated, _ := changes[1].Folder()
	if changes[1].Kind() != ChangeUpdate || !updated.Hidden() {
		t.Fatalf("hidden update = %+v", updated)
	}
	calendar, _ := changes[2].Folder()
	if calendar.IsMail() {
		t.Fatal("CalendarFolder must not count as a mail folder")
	}
	if _, ok := changes[3].Folder(); changes[3].Kind() != ChangeDelete || ok || changes[3].FolderID.ID != "gone" {
		t.Fatalf("delete = %+v", changes[3])
	}
}

func TestFolder_IsMailClasses(t *testing.T) {
	t.Parallel()
	for class, want := range map[string]bool{"": true, "IPF.Note": true, "IPF.Note.Custom": true, "IPF.Notes": false, "IPF.Contact": false} {
		f := Folder{FolderClass: class}
		f.XMLName.Local = "Folder"
		if f.IsMail() != want {
			t.Errorf("IsMail(%q) = %v", class, !want)
		}
	}
}

func TestGetFolder_PartialFailure(t *testing.T) {
	t.Parallel()
	resp := decode[FolderResponse](t, `<m:GetFolderResponse><m:ResponseMessages>
<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:Folder><t:FolderId Id="inbox-id"/></t:Folder></m:Folders></m:GetFolderResponseMessage>
<m:GetFolderResponseMessage ResponseClass="Error"><m:MessageText>not found</m:MessageText><m:ResponseCode>ErrorFolderNotFound</m:ResponseCode><m:DescriptiveLinkKey>0</m:DescriptiveLinkKey></m:GetFolderResponseMessage>
</m:ResponseMessages></m:GetFolderResponse>`)
	if len(resp.Messages.Items) != 2 {
		t.Fatalf("messages = %d", len(resp.Messages.Items))
	}
	first := resp.Messages.Items[0]
	if first.Err() != nil || first.Folders.Items[0].FolderID.ID != "inbox-id" {
		t.Fatalf("first = %+v", first)
	}
	err := resp.Messages.Items[1].Err()
	if !IsFolderUnavailable(err) || !HasCode(err, CodeFolderNotFound) {
		t.Fatalf("second err = %v", err)
	}
}

func TestArchiveFolderProbe_IsIsolated(t *testing.T) {
	t.Parallel()
	got := encode(t, ArchiveFolderProbe(), Exchange2010SP1)
	assertOrder(t, got, `<FolderIds>`, `Id="archive"`, `</FolderIds>`)
	assertAbsent(t, got, `Id="inbox"`)
}

func TestFolderWrites_Encode(t *testing.T) {
	t.Parallel()
	create := encode(t, CreateFolder{Parent: FolderID{ID: "p", ChangeKey: "pk"}, DisplayName: "Reports"}, Exchange2007SP1)
	assertOrder(t, create, `<ParentFolderId>`, `Id="p"`, `<Folders>`, `<FolderClass>IPF.Note</FolderClass>`, `<DisplayName>Reports</DisplayName>`)
	assertAbsent(t, create, `ChangeKey="pk"`)

	update := encode(t, UpdateFolder{Folder: FolderID{ID: "f", ChangeKey: "ck"}, DisplayName: "New"}, Exchange2007SP1)
	assertOrder(t, update, `<FolderChange`, `Id="f" ChangeKey="ck"`, `<SetFolderField>`, `FieldURI="folder:DisplayName"`, `<DisplayName>New</DisplayName>`)

	move := encode(t, MoveFolder{Destination: FolderID{ID: "d", ChangeKey: "dck"}, Folders: FolderIDs{FolderID{ID: "f", ChangeKey: "fck"}}}, Exchange2007SP1)
	assertOrder(t, move, `<ToFolderId>`, `Id="d"></FolderId>`, `<FolderIds>`, `Id="f" ChangeKey="fck"`)
	assertAbsent(t, move, `dck`)

	del := encode(t, DeleteFolder{Type: DeleteMoveToDeletedItems, Folders: FolderIDs{FolderID{ID: "f"}}}, Exchange2007SP1)
	assertOrder(t, del, `<DeleteFolder xmlns="`+NSMessages+`" DeleteType="MoveToDeletedItems">`, `Id="f"`)

	empty := encode(t, EmptyFolder{Type: DeleteSoft, DeleteSubFolders: true, Folders: FolderIDs{FolderID{ID: "f"}}}, Exchange2010)
	assertOrder(t, empty, `DeleteType="SoftDelete" DeleteSubFolders="true"`)
}

func TestFolderWrites_Validation(t *testing.T) {
	t.Parallel()
	if _, err := EncodeRequest(UpdateFolder{Folder: FolderID{ID: "f"}, DisplayName: "x"}, Exchange2010); !errors.Is(err, ErrMissingChangeKey) {
		t.Fatalf("UpdateFolder without ChangeKey err = %v", err)
	}
	if _, err := EncodeRequest(EmptyFolder{Type: DeleteSoft, Folders: FolderIDs{FolderID{ID: "f"}}}, Exchange2007SP1); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("EmptyFolder on 2007 err = %v", err)
	}
	for name, op := range map[string]Operation{
		"create without name":  CreateFolder{Parent: FolderID{ID: "p"}, DisplayName: " "},
		"move without folders": MoveFolder{Destination: FolderID{ID: "d"}},
		"delete without type":  DeleteFolder{Folders: FolderIDs{FolderID{ID: "f"}}},
		"get without ids":      GetFolder{},
	} {
		if _, err := EncodeRequest(op, Exchange2013SP1); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
