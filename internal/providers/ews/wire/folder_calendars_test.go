package wire

import "testing"

func TestGetCalendarFolders_Encode(t *testing.T) {
	t.Parallel()
	got := encode(t, GetCalendarFolders{IDs: FolderIDs{Distinguished("calendar"), FolderID{ID: "cal-2"}}}, Exchange2007SP1)
	assertOrder(t, got,
		`<GetFolder xmlns="`+NSMessages+`">`,
		`<FolderShape>`, `IdOnly`,
		`FieldURI="folder:ParentFolderId"`, `FieldURI="folder:FolderClass"`, `FieldURI="folder:DisplayName"`,
		`FieldURI="folder:EffectiveRights"`, `PropertyTag="0x10f4"`,
		`</FolderShape>`, `<FolderIds>`, `Id="calendar"`, `Id="cal-2"`, `</FolderIds>`)
	assertAbsent(t, got, `folder:TotalCount`, `folder:UnreadCount`)
	if op := (GetCalendarFolders{}); op.Action() != "GetFolder" || op.MinVersion() != Exchange2007SP1 || !op.ReadOnly() {
		t.Fatalf("operation metadata = %s %v %v", op.Action(), op.MinVersion(), op.ReadOnly())
	}
	if _, err := (GetCalendarFolders{}).Body(Exchange2007SP1); err == nil {
		t.Fatal("GetCalendarFolders without ids encoded")
	}
}

func TestFolder_EffectiveRightsAndIsCalendar(t *testing.T) {
	t.Parallel()
	resp := decode[FolderResponse](t, `<m:GetFolderResponse><m:ResponseMessages>
<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>
<t:CalendarFolder><t:FolderId Id="rw"/><t:DisplayName>Team</t:DisplayName>
 <t:EffectiveRights><t:CreateContents>true</t:CreateContents><t:Delete>true</t:Delete><t:Modify>true</t:Modify><t:Read>true</t:Read></t:EffectiveRights></t:CalendarFolder>
</m:Folders></m:GetFolderResponseMessage>
<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>
<t:CalendarFolder><t:FolderId Id="ro"/><t:EffectiveRights><t:CreateContents>false</t:CreateContents><t:Delete>true</t:Delete><t:Modify>true</t:Modify></t:EffectiveRights></t:CalendarFolder>
</m:Folders></m:GetFolderResponseMessage>
<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>
<t:CalendarFolder><t:FolderId Id="none"/></t:CalendarFolder>
</m:Folders></m:GetFolderResponseMessage>
</m:ResponseMessages></m:GetFolderResponse>`)
	var rights []bool
	for _, msg := range resp.Messages.Items {
		folder, err := msg.Folders.Single()
		if err != nil || !folder.IsCalendar() {
			t.Fatalf("folder = %+v, %v", folder, err)
		}
		rights = append(rights, folder.EffectiveRights.CanEdit())
	}
	if len(rights) != 3 || !rights[0] || rights[1] || rights[2] {
		t.Fatalf("CanEdit = %v, want [true false false]", rights)
	}
	for name, edit := range map[string]EffectiveRights{
		"no modify": {CreateContents: true, Delete: true},
		"no delete": {CreateContents: true, Modify: true},
	} {
		if edit.CanEdit() {
			t.Errorf("%s: CanEdit = true", name)
		}
	}
}

func TestFolder_IsCalendarClasses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		xml  string
		want bool
	}{
		{"calendar element", `<t:CalendarFolder><t:FolderId Id="a"/></t:CalendarFolder>`, true},
		{"appointment class", `<t:Folder><t:FolderId Id="a"/><t:FolderClass>IPF.Appointment</t:FolderClass></t:Folder>`, true},
		{"appointment subclass", `<t:Folder><t:FolderId Id="a"/><t:FolderClass>IPF.Appointment.Birthday</t:FolderClass></t:Folder>`, true},
		{"lookalike class", `<t:Folder><t:FolderId Id="a"/><t:FolderClass>IPF.Appointments</t:FolderClass></t:Folder>`, false},
		{"mail folder", `<t:Folder><t:FolderId Id="a"/><t:FolderClass>IPF.Note</t:FolderClass></t:Folder>`, false},
		{"contacts folder", `<t:ContactsFolder><t:FolderId Id="a"/></t:ContactsFolder>`, false},
	} {
		resp := decode[FolderResponse](t, `<m:GetFolderResponse><m:ResponseMessages><m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>`+
			tc.xml+`</m:Folders></m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`)
		msg, _ := resp.Messages.Single()
		folder, err := msg.Folders.Single()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := folder.IsCalendar(); got != tc.want {
			t.Errorf("%s: IsCalendar = %v, want %v", tc.name, got, tc.want)
		}
	}
}
