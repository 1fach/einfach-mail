package provider_test

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

var folderIDAttr = regexp.MustCompile(`<(?:t:)?(?:Distinguished)?FolderId [^>]*?Id="([^"]+)"`)

const rightsReadWrite = `<t:EffectiveRights><t:CreateContents>true</t:CreateContents><t:Delete>true</t:Delete><t:Modify>true</t:Modify><t:Read>true</t:Read></t:EffectiveRights>`
const rightsReadOnly = `<t:EffectiveRights><t:CreateContents>false</t:CreateContents><t:Delete>false</t:Delete><t:Modify>false</t:Modify><t:Read>true</t:Read></t:EffectiveRights>`

func calendarFolderXML(id, name, rights string) string {
	return `<t:CalendarFolder><t:FolderId Id="` + id + `"/><t:DisplayName>` + name + `</t:DisplayName>` + rights + `</t:CalendarFolder>`
}

func calendarHierarchy(srv **syntheticEWS) string {
	s := *srv
	create := func(inner string) string { return `<t:Create>` + inner + `</t:Create>` }
	calendar := func(id, parent, name, extra string) string {
		return create(`<t:CalendarFolder><t:FolderId Id="` + id + `"/><t:ParentFolderId Id="` + parent + `"/>` +
			`<t:FolderClass>IPF.Appointment</t:FolderClass><t:DisplayName>` + name + `</t:DisplayName>` + extra + `</t:CalendarFolder>`)
	}
	return s.envelope(`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
		`<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
		`<m:SyncState>fh-1</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange><m:Changes>` +
		create(`<t:Folder><t:FolderId Id="inbox-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Inbox</t:DisplayName></t:Folder>`) +
		create(`<t:Folder><t:FolderId Id="trash-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Deleted Items</t:DisplayName></t:Folder>`) +
		create(`<t:Folder><t:FolderId Id="junk-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Junk Email</t:DisplayName></t:Folder>`) +
		create(`<t:Folder><t:FolderId Id="trash-sub"/><t:ParentFolderId Id="trash-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Old</t:DisplayName></t:Folder>`) +
		calendar("cal-main", "root-id", "Calendar", "") +
		calendar("cal-team", "root-id", "Team Releases", "") +
		calendar("cal-holidays", "root-id", "Company Holidays", "") +
		calendar("cal-child", "cal-main", "Child", "") +
		calendar("cal-nameless", "root-id", "", "") +
		calendar("cal-denied", "root-id", "Denied", "") +
		calendar("cal-hidden", "root-id", "Hidden", `<t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x10f4" PropertyType="Boolean"/><t:Value>true</t:Value></t:ExtendedProperty>`) +
		calendar("cal-in-trash", "trash-id", "Trashed", "") +
		calendar("cal-in-trash-sub", "trash-sub", "Deeply Trashed", "") +
		calendar("cal-in-junk", "junk-id", "Spam", "") +
		`</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`)
}

func calendarDiscoveryHandler(srv **syntheticEWS, observed *[]string) func(action, reqVersion, body string) (int, string) {
	base := defaultBootstrapHandler(srv)
	return func(action, reqVersion, body string) (int, string) {
		s := *srv
		switch {
		case action == "SyncFolderHierarchy":
			return http.StatusOK, calendarHierarchy(srv)
		case action == "GetFolder" && strings.Contains(body, "folder:EffectiveRights"):
			var messages strings.Builder
			for _, match := range folderIDAttr.FindAllStringSubmatch(body, -1) {
				id := match[1]
				*observed = append(*observed, id)
				switch id {
				case "calendar":
					messages.WriteString(`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>` +
						calendarFolderXML("cal-main", "Calendar", rightsReadWrite) + `</m:Folders></m:GetFolderResponseMessage>`)
				case "cal-team":
					messages.WriteString(`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>` +
						calendarFolderXML(id, "Team Releases", rightsReadWrite) + `</m:Folders></m:GetFolderResponseMessage>`)
				case "cal-holidays", "cal-child":
					messages.WriteString(`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>` +
						calendarFolderXML(id, "x", rightsReadOnly) + `</m:Folders></m:GetFolderResponseMessage>`)
				case "cal-denied":
					messages.WriteString(`<m:GetFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorAccessDenied</m:ResponseCode></m:GetFolderResponseMessage>`)
				default:
					// No EffectiveRights element: the folder must read as read-only.
					messages.WriteString(`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>` +
						`<t:CalendarFolder><t:FolderId Id="` + id + `"/></t:CalendarFolder></m:Folders></m:GetFolderResponseMessage>`)
				}
			}
			return http.StatusOK, s.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + messages.String() + `</m:ResponseMessages></m:GetFolderResponse>`)
		default:
			return base(action, reqVersion, body)
		}
	}
}

func TestListCalendars_PrimaryFirstSecondariesFilteredAndFailClosedRights(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	var observed []string
	srv = newSyntheticEWS(t, profile2013SP1, true, calendarDiscoveryHandler(&srv, &observed))
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)

	cals, err := prov.ListCalendars(context.Background(), accountID)
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	type row struct {
		id      string
		name    string
		primary bool
		canEdit bool
		order   int
	}
	var got []row
	for _, c := range cals {
		if c.Color() != domaincalendar.CalendarColorAuto || !c.Visible() {
			t.Errorf("%s: color=%v visible=%v, want auto and visible", c.ID().Value(), c.Color(), c.Visible())
		}
		got = append(got, row{c.ID().Value(), c.Name(), c.IsPrimary(), c.CanEdit(), c.SortOrder()})
	}
	want := []row{
		{"cal-main", "Calendar", true, true, 0},
		{"cal-child", "Child", false, false, 1},
		{"cal-holidays", "Company Holidays", false, false, 2},
		{"cal-team", "Team Releases", false, true, 3},
	}
	if len(got) != len(want) {
		t.Fatalf("calendars = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("calendar %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// Hidden, trashed, junk, nameless, and denied folders never reach the rights request.
	for _, id := range observed {
		if id == "cal-hidden" || id == "cal-in-trash" || id == "cal-in-trash-sub" || id == "cal-in-junk" {
			t.Errorf("rights requested for excluded folder %s", id)
		}
	}
}

func TestListCalendars_EffectiveRightsMustAllowEveryWrite(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	var observed []string
	base := calendarDiscoveryHandler(&srv, &observed)
	srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		if action == "GetFolder" && strings.Contains(body, `Id="cal-team"`) && strings.Contains(body, "folder:EffectiveRights") {
			// Only Modify and Delete, no CreateContents.
			var b strings.Builder
			for _, match := range folderIDAttr.FindAllStringSubmatch(body, -1) {
				b.WriteString(`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders><t:CalendarFolder><t:FolderId Id="` +
					match[1] + `"/><t:DisplayName>n</t:DisplayName><t:EffectiveRights><t:CreateContents>false</t:CreateContents><t:Delete>true</t:Delete><t:Modify>true</t:Modify></t:EffectiveRights></t:CalendarFolder></m:Folders></m:GetFolderResponseMessage>`)
			}
			return http.StatusOK, srv.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + b.String() + `</m:ResponseMessages></m:GetFolderResponse>`)
		}
		return base(action, reqVersion, body)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
	cals, err := prov.ListCalendars(context.Background(), accountID)
	if err != nil {
		t.Fatalf("ListCalendars: %v", err)
	}
	for _, c := range cals {
		if !c.IsPrimary() && c.CanEdit() {
			t.Errorf("%s canEdit = true without CreateContents", c.ID().Value())
		}
	}
}

func TestCalendarViewSnapshot_SecondaryCalendarReadsItsOwnFolder(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	var findBodies []string
	var missing bool
	base := defaultBootstrapHandler(&srv)
	srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		if action != "FindItem" {
			return base(action, reqVersion, body)
		}
		findBodies = append(findBodies, body)
		if missing {
			return http.StatusOK, srv.envelope(`<m:FindItemResponse><m:ResponseMessages>` +
				`<m:FindItemResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorFolderNotFound</m:ResponseCode></m:FindItemResponseMessage>` +
				`</m:ResponseMessages></m:FindItemResponse>`)
		}
		return http.StatusOK, srv.envelope(`<m:FindItemResponse><m:ResponseMessages>` +
			`<m:FindItemResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
			`<m:RootFolder TotalItemsInView="1" IncludesLastItemInRange="true"><t:Items>` +
			`<t:CalendarItem><t:ItemId Id="team-ev"/><t:Subject>Release</t:Subject><t:Start>2026-05-05T09:00:00Z</t:Start><t:End>2026-05-05T10:00:00Z</t:End></t:CalendarItem>` +
			`</t:Items></m:RootFolder></m:FindItemResponseMessage></m:ResponseMessages></m:FindItemResponse>`)
	})
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
	calendarID, err := domaincalendar.NewCalendarID("cal-team")
	if err != nil {
		t.Fatal(err)
	}
	view := mustTestViewRef(t, accountID).ForCalendar(calendarID)

	snap, err := prov.CalendarViewSnapshot(context.Background(), view)
	if err != nil {
		t.Fatalf("CalendarViewSnapshot: %v", err)
	}
	if len(snap.Occurrences) != 1 || !snap.Occurrences[0].Reference().Equal(view) {
		t.Fatalf("occurrences = %v, want one in the secondary view", snap.Occurrences)
	}
	if len(findBodies) != 1 || !strings.Contains(findBodies[0], `Id="cal-team"`) || strings.Contains(findBodies[0], `Id="calendar"`) {
		t.Fatalf("FindItem folder = %q, want the secondary folder id only", findBodies)
	}

	primaryView := mustTestViewRef(t, accountID)
	if _, err := prov.CalendarViewSnapshot(context.Background(), primaryView); err != nil {
		t.Fatal(err)
	}
	if last := findBodies[len(findBodies)-1]; !strings.Contains(last, `Id="calendar"`) {
		t.Fatalf("primary FindItem = %q, want the well-known calendar", last)
	}

	missing = true
	if _, err := prov.CalendarViewSnapshot(context.Background(), view); !errors.Is(err, appcalendar.ErrCalendarNotFound) {
		t.Fatalf("missing secondary err = %v, want ErrCalendarNotFound", err)
	}
	if _, err := prov.CalendarViewSnapshot(context.Background(), primaryView); errors.Is(err, appcalendar.ErrCalendarNotFound) {
		t.Fatalf("primary err = %v, a missing primary folder is not a missing secondary", err)
	}
}

func TestEwsProviderRefusesSecondaryCalendarWritesWithoutTouchingTheServer(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	srv = newSyntheticEWS(t, profile2013SP1, true, defaultBootstrapHandler(&srv))
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
	calendarID, err := domaincalendar.NewCalendarID("cal-team")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	view := mustTestViewRef(t, accountID).ForCalendar(calendarID)
	creation := applicationtest.Creation(view, "Synthetic planning")
	event := applicationtest.CreatedOccurrence(creation, "occ-1")
	versioned := applicationtest.Versioned(event)
	update := applicationtest.Update(versioned, "Synthetic renamed")
	before := len(srv.recorded())

	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"CreateEvent", func() error { _, e := prov.CreateEvent(ctx, creation); return e }},
		{"RecoverEventCreation", func() error { _, e := prov.RecoverEventCreation(ctx, creation); return e }},
		{"CheckEventCreationStatus", func() error { _, e := prov.CheckEventCreationStatus(ctx, creation); return e }},
		{"LoadVersionedEvent", func() error { _, e := prov.LoadVersionedEvent(ctx, event); return e }},
		{"UpdateEvent", func() error { _, e := prov.UpdateEvent(ctx, update); return e }},
		{"DeleteEvent", func() error { return prov.DeleteEvent(ctx, versioned) }},
	} {
		if err := tc.fn(); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Errorf("%s err = %v, want ErrUnsupportedOperation", tc.name, err)
		}
	}
	if after := len(srv.recorded()); after != before {
		t.Fatalf("secondary writes sent %d requests, want 0", after-before)
	}
}
