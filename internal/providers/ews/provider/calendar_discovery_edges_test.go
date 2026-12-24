package provider_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
)

type discoveryFolder struct {
	id, parent, name string
}

// discoveryServer serves a hierarchy of calendar folders plus the standard
// Deleted Items and Junk Email folders. The rights request is answered by
// rights, which receives the requested folder ids and returns the response
// messages. The primary calendar's request is answered by primary.
type discoveryServer struct {
	folders []discoveryFolder
	primary func() string
	rights  func(ids []string) (int, string)
	// batches records the number of folders of every rights request.
	batches []int
	srv     *syntheticEWS
}

const okRights = `<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode><m:Folders>%s</m:Folders></m:GetFolderResponseMessage>`

func rightsMessage(id, name string) string {
	return fmt.Sprintf(okRights, calendarFolderXML(id, name, rightsReadWrite))
}

func primaryMessage(name string) string {
	return fmt.Sprintf(okRights, `<t:CalendarFolder><t:FolderId Id="cal-main"/>`+name+rightsReadWrite+`</t:CalendarFolder>`)
}

func (d *discoveryServer) list(t *testing.T) ([]domaincalendar.Calendar, error) {
	t.Helper()
	cals, err := d.listWith(t, context.Background())
	return cals, err
}

func (d *discoveryServer) listWith(t *testing.T, ctx context.Context) ([]domaincalendar.Calendar, error) {
	t.Helper()
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)
	if d.primary == nil {
		d.primary = func() string { return primaryMessage(`<t:DisplayName>Calendar</t:DisplayName>`) }
	}
	srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		switch {
		case action == "SyncFolderHierarchy":
			var changes strings.Builder
			create := func(inner string) { changes.WriteString(`<t:Create>` + inner + `</t:Create>`) }
			create(`<t:Folder><t:FolderId Id="trash-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Deleted Items</t:DisplayName></t:Folder>`)
			create(`<t:Folder><t:FolderId Id="junk-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Junk Email</t:DisplayName></t:Folder>`)
			create(`<t:Folder><t:FolderId Id="inbox-id"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Inbox</t:DisplayName></t:Folder>`)
			for _, f := range d.folders {
				parent := ""
				if f.parent != "" {
					parent = `<t:ParentFolderId Id="` + f.parent + `"/>`
				}
				element, class := "CalendarFolder", "IPF.Appointment"
				if strings.HasPrefix(f.name, "~") {
					element, class = "Folder", "IPF.Note"
				}
				create(`<t:` + element + `><t:FolderId Id="` + f.id + `"/>` + parent + `<t:FolderClass>` + class + `</t:FolderClass><t:DisplayName>` +
					strings.TrimPrefix(f.name, "~") + `</t:DisplayName></t:` + element + `>`)
			}
			return http.StatusOK, srv.envelope(`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
				`<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
				`<m:SyncState>fh-1</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange><m:Changes>` +
				changes.String() + `</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`)
		case action == "GetFolder" && strings.Contains(body, "folder:EffectiveRights"):
			ids := folderIDAttr.FindAllStringSubmatch(body, -1)
			if len(ids) == 1 && ids[0][1] == "calendar" {
				return http.StatusOK, srv.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + d.primary() + `</m:ResponseMessages></m:GetFolderResponse>`)
			}
			var requested []string
			for _, match := range ids {
				requested = append(requested, match[1])
			}
			d.batches = append(d.batches, len(requested))
			if d.rights == nil {
				var b strings.Builder
				for _, id := range requested {
					b.WriteString(rightsMessage(id, "n"))
				}
				return http.StatusOK, srv.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + b.String() + `</m:ResponseMessages></m:GetFolderResponse>`)
			}
			return d.rights(requested)
		}
		return base(action, reqVersion, body)
	})
	d.srv = srv
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
	return prov.ListCalendars(ctx, accountID)
}

func manyCalendars(n int) []discoveryFolder {
	folders := make([]discoveryFolder, 0, n)
	for i := range n {
		folders = append(folders, discoveryFolder{id: fmt.Sprintf("cal-%03d", i), parent: "root-id", name: fmt.Sprintf("Calendar %03d", i)})
	}
	return folders
}

func TestListCalendars_ReadsRightsInBatchesAndBoundsTheCalendarCount(t *testing.T) {
	t.Parallel()
	t.Run("batches of fifty", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: manyCalendars(120)}
		cals, err := d.list(t)
		if err != nil || len(cals) != 121 {
			t.Fatalf("ListCalendars = (%d, %v), want 121 calendars", len(cals), err)
		}
		if fmt.Sprint(d.batches) != "[50 50 20]" {
			t.Fatalf("rights batches = %v, want [50 50 20]", d.batches)
		}
	})
	t.Run("the largest list", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: manyCalendars(domaincalendar.MaxCalendars - 1)}
		if cals, err := d.list(t); err != nil || len(cals) != domaincalendar.MaxCalendars {
			t.Fatalf("ListCalendars = (%d, %v), want %d calendars", len(cals), err, domaincalendar.MaxCalendars)
		}
	})
	t.Run("one calendar too many", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: manyCalendars(domaincalendar.MaxCalendars)}
		if _, err := d.list(t); !errors.Is(err, appshared.ErrResourceLimitExceeded) {
			t.Fatalf("ListCalendars() = %v, want ErrResourceLimitExceeded", err)
		}
		if len(d.batches) != 0 {
			t.Fatalf("rights requested %v for an oversized list", d.batches)
		}
	})
}

func TestListCalendars_ParentChainsAreBoundedAndCycleSafe(t *testing.T) {
	t.Parallel()
	chain := func(depth int) []discoveryFolder {
		var folders []discoveryFolder
		parent := "root-id"
		for i := range depth {
			id := fmt.Sprintf("dir-%02d", i)
			folders = append(folders, discoveryFolder{id: id, parent: parent, name: "~" + id})
			parent = id
		}
		return append(folders, discoveryFolder{id: "leaf", parent: parent, name: "Leaf"})
	}
	ids := func(cals []domaincalendar.Calendar) string {
		var out []string
		for _, c := range cals {
			out = append(out, c.ID().Value())
		}
		return strings.Join(out, ",")
	}
	for name, tc := range map[string]struct {
		folders []discoveryFolder
		want    string
	}{
		"63 folders above the calendar":   {chain(63), "cal-main,leaf"},
		"64 folders above the calendar":   {chain(64), "cal-main"},
		"no parent at all":                {[]discoveryFolder{{id: "orphan", name: "Orphan"}}, "cal-main,orphan"},
		"a parent that is not synced":     {[]discoveryFolder{{id: "lost", parent: "nowhere", name: "Lost"}}, "cal-main,lost"},
		"a cycle outside the excluded":    {[]discoveryFolder{{id: "a", parent: "b", name: "A"}, {id: "b", parent: "a", name: "B"}}, "cal-main,a,b"},
		"same names order by folder id":   {[]discoveryFolder{{id: "z", parent: "root-id", name: "Same"}, {id: "y", parent: "root-id", name: "Same"}}, "cal-main,y,z"},
		"names order before folder ids":   {[]discoveryFolder{{id: "a", parent: "root-id", name: "Zed"}, {id: "z", parent: "root-id", name: "Alpha"}}, "cal-main,z,a"},
		"a folder under deleted items":    {[]discoveryFolder{{id: "gone", parent: "trash-id", name: "Gone"}}, "cal-main"},
		"a non calendar folder":           {[]discoveryFolder{{id: "mail", parent: "root-id", name: "~Mail"}}, "cal-main"},
		"a folder without an id":          {[]discoveryFolder{{id: "", parent: "root-id", name: "Unnamed id"}, {id: "a", parent: "root-id", name: "A"}}, "cal-main,a"},
		"a cycle through deleted items":   {[]discoveryFolder{{id: "a", parent: "b", name: "A"}, {id: "b", parent: "trash-id", name: "~B"}}, "cal-main"},
		"a calendar named like a primary": {[]discoveryFolder{{id: "cal-main", parent: "root-id", name: "Calendar"}}, "cal-main"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := &discoveryServer{folders: tc.folders}
			cals, err := d.list(t)
			if err != nil {
				t.Fatalf("ListCalendars: %v", err)
			}
			if got := ids(cals); got != tc.want {
				t.Fatalf("calendars = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestListCalendars_PrimaryAnswerIsValidated(t *testing.T) {
	t.Parallel()
	t.Run("an unnamed primary folder is called Calendar", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{primary: func() string { return primaryMessage("") }}
		cals, err := d.list(t)
		if err != nil || len(cals) != 1 || cals[0].Name() != "Calendar" || !cals[0].IsPrimary() {
			t.Fatalf("ListCalendars = (%v, %v), want the primary named Calendar", cals, err)
		}
	})
	t.Run("a primary access error is mapped", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{primary: func() string {
			return `<m:GetFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorAccessDenied</m:ResponseCode></m:GetFolderResponseMessage>`
		}}
		if _, err := d.list(t); !errors.Is(err, appshared.ErrAccessDenied) {
			t.Fatalf("ListCalendars() = %v, want ErrAccessDenied", err)
		}
	})
	t.Run("a surplus response message is refused", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{primary: func() string {
			return primaryMessage(`<t:DisplayName>Calendar</t:DisplayName>`) + primaryMessage(`<t:DisplayName>Extra</t:DisplayName>`)
		}}
		if _, err := d.list(t); !errors.Is(err, appshared.ErrInvalidResponse) {
			t.Fatalf("ListCalendars() = %v, want ErrInvalidResponse", err)
		}
	})
}

func TestListCalendars_RightsAnswersAreCheckedAndFailuresAreScoped(t *testing.T) {
	t.Parallel()
	folders := []discoveryFolder{{id: "a", parent: "root-id", name: "A"}, {id: "b", parent: "root-id", name: "B"}}
	ids := func(cals []domaincalendar.Calendar) string {
		var out []string
		for _, c := range cals {
			out = append(out, c.ID().Value())
		}
		return strings.Join(out, ",")
	}
	respond := func(srv *syntheticEWS, messages ...string) (int, string) {
		return http.StatusOK, srv.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + strings.Join(messages, "") + `</m:ResponseMessages></m:GetFolderResponse>`)
	}
	t.Run("an answer for another folder is dropped", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) {
			return respond(d.srv, rightsMessage("a", "A"), rightsMessage("not-b", "B"))
		}
		cals, err := d.list(t)
		if err != nil || ids(cals) != "cal-main,a" {
			t.Fatalf("ListCalendars = (%s, %v), want cal-main,a", ids(cals), err)
		}
	})
	t.Run("an answer in the wrong position cannot replace another folder's rights", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) {
			readOnly := fmt.Sprintf(okRights, calendarFolderXML("a", "A", rightsReadOnly))
			return respond(d.srv, rightsMessage("a", "A"), readOnly)
		}
		cals, err := d.list(t)
		if err != nil || ids(cals) != "cal-main,a" || !cals[1].CanEdit() {
			t.Fatalf("ListCalendars = (%s, %v), want an editable a", ids(cals), err)
		}
	})
	t.Run("a failed answer drops only its folder", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) {
			return respond(d.srv, rightsMessage("a", "A"),
				`<m:GetFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorAccessDenied</m:ResponseCode></m:GetFolderResponseMessage>`)
		}
		cals, err := d.list(t)
		if err != nil || ids(cals) != "cal-main,a" {
			t.Fatalf("ListCalendars = (%s, %v), want cal-main,a", ids(cals), err)
		}
	})
	t.Run("a failed rights request fails the discovery", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) { return http.StatusInternalServerError, "" }
		cals, err := d.list(t)
		if err == nil || len(cals) != 0 {
			t.Fatalf("ListCalendars = (%s, %v), want no calendars and an error", ids(cals), err)
		}
	})
	t.Run("a failed later rights batch fails the whole discovery", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: manyCalendars(120)}
		d.rights = func(requested []string) (int, string) {
			if len(d.batches) == 2 {
				return http.StatusInternalServerError, ""
			}
			var b strings.Builder
			for _, id := range requested {
				b.WriteString(rightsMessage(id, "n"))
			}
			return http.StatusOK, d.srv.envelope(`<m:GetFolderResponse><m:ResponseMessages>` + b.String() + `</m:ResponseMessages></m:GetFolderResponse>`)
		}
		cals, err := d.list(t)
		if err == nil || len(cals) != 0 {
			t.Fatalf("ListCalendars = (%d calendars, %v), want none and an error", len(cals), err)
		}
		if fmt.Sprint(d.batches) != "[50 50]" {
			t.Fatalf("rights batches = %v, want [50 50] (the failure stops later batches)", d.batches)
		}
	})
	t.Run("a rejected sign-in stops the discovery", func(t *testing.T) {
		t.Parallel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) { return http.StatusUnauthorized, "" }
		if _, err := d.list(t); !errors.Is(err, appshared.ErrSignInRequired) {
			t.Fatalf("ListCalendars() = %v, want ErrSignInRequired", err)
		}
	})
	t.Run("a canceled request stops the discovery", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d := &discoveryServer{folders: folders}
		// The answer waits for the call to return, so the client can only have
		// seen the cancellation. The wait is cut short if the client never
		// returns, and then the answer makes the call fail the check below.
		returned := make(chan struct{})
		d.rights = func([]string) (int, string) {
			cancel()
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
			}
			return http.StatusInternalServerError, ""
		}
		_, err := d.listWith(t, ctx)
		close(returned)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ListCalendars() = %v, want context.Canceled", err)
		}
	})
	t.Run("an expired deadline stops the discovery", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		d := &discoveryServer{folders: folders}
		d.rights = func([]string) (int, string) {
			time.Sleep(1500 * time.Millisecond)
			return http.StatusInternalServerError, ""
		}
		if _, err := d.listWith(t, ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ListCalendars() = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestCalendarViewSnapshot_InvalidCalendarFolderMeansTheCalendarIsGone(t *testing.T) {
	t.Parallel()
	for _, code := range []string{"ErrorFolderNotFound", "ErrorCalendarFolderIsInvalidForCalendarView"} {
		var srv *syntheticEWS
		base := defaultBootstrapHandler(&srv)
		srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
			if action != "FindItem" {
				return base(action, reqVersion, body)
			}
			return http.StatusOK, srv.envelope(`<m:FindItemResponse><m:ResponseMessages>` +
				`<m:FindItemResponseMessage ResponseClass="Error"><m:ResponseCode>` + code + `</m:ResponseCode></m:FindItemResponseMessage>` +
				`</m:ResponseMessages></m:FindItemResponse>`)
		})
		prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
		id, err := domaincalendar.NewCalendarID("cal-team")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := prov.CalendarViewSnapshot(context.Background(), mustTestViewRef(t, accountID).ForCalendar(id)); !errors.Is(err, appcalendar.ErrCalendarNotFound) {
			t.Errorf("%s on a secondary view = %v, want ErrCalendarNotFound", code, err)
		}
		if _, err := prov.CalendarViewSnapshot(context.Background(), mustTestViewRef(t, accountID)); errors.Is(err, appcalendar.ErrCalendarNotFound) {
			t.Errorf("%s on the primary view mapped to ErrCalendarNotFound", code)
		}
	}
}

func TestListCalendars_SameNamedCalendarsComeOutInIDOrder(t *testing.T) {
	t.Parallel()
	var folders []discoveryFolder
	for i := 40; i > 0; i-- {
		folders = append(folders, discoveryFolder{id: fmt.Sprintf("cal-%02d", i), parent: "root-id", name: "Same"})
	}
	cals, err := (&discoveryServer{folders: folders}).list(t)
	if err != nil || len(cals) != 41 {
		t.Fatalf("ListCalendars = (%d, %v)", len(cals), err)
	}
	for i, c := range cals[1:] {
		if want := fmt.Sprintf("cal-%02d", i+1); c.ID().Value() != want {
			t.Fatalf("calendar %d = %s, want %s", i+1, c.ID().Value(), want)
		}
	}
}
