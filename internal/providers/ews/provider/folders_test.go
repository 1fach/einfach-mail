package provider_test

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestFolders_IncrementalHierarchyResetAndIsolatedArchiveProbe(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	syncCalls := 0
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2010RTM, false, func(action, reqVersion, body string) (int, string) {
		if action == "SyncFolderHierarchy" {
			mu.Lock()
			syncCalls++
			call := syncCalls
			mu.Unlock()
			switch call {
			case 1:
				// Initial warm-up during ConnectAccount.
				return base(action, reqVersion, body)
			case 2:
				// Incremental page adding an empty-FolderClass folder, hidden folder, and CalendarFolder.
				return http.StatusOK, srv.envelope(
					`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
						`<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:SyncState>fh-2</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange>` +
						`<m:Changes>` +
						`<t:Create><t:Folder><t:FolderId Id="plain-id" ChangeKey="ck-p"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Projects</t:DisplayName><t:UnreadCount>5</t:UnreadCount></t:Folder></t:Create>` +
						`<t:Create><t:Folder><t:FolderId Id="hidden-id" ChangeKey="ck-h"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Hidden</t:DisplayName><t:ExtendedProperty><t:ExtendedFieldURI PropertyTag="0x10f4" PropertyType="Boolean"/><t:Value>true</t:Value></t:ExtendedProperty></t:Folder></t:Create>` +
						`<t:Create><t:CalendarFolder><t:FolderId Id="cal-id" ChangeKey="ck-c"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Appointment</t:FolderClass><t:DisplayName>Calendar</t:DisplayName></t:CalendarFolder></t:Create>` +
						`</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`,
				)
			case 3:
				// Simulate ErrorInvalidSyncStateData forcing a clean reset.
				return http.StatusOK, srv.envelope(
					`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
						`<m:SyncFolderHierarchyResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorInvalidSyncStateData</m:ResponseCode></m:SyncFolderHierarchyResponseMessage>` +
						`</m:ResponseMessages></m:SyncFolderHierarchyResponse>`,
				)
			default:
				return http.StatusOK, srv.envelope(
					`<m:SyncFolderHierarchyResponse><m:ResponseMessages>` +
						`<m:SyncFolderHierarchyResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:SyncState>fh-reset-1</m:SyncState><m:IncludesLastFolderInRange>true</m:IncludesLastFolderInRange>` +
						`<m:Changes>` +
						`<t:Create><t:Folder><t:FolderId Id="inbox-id" ChangeKey="ck-in"/><t:ParentFolderId Id="root-id"/><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Inbox</t:DisplayName></t:Folder></t:Create>` +
						`</m:Changes></m:SyncFolderHierarchyResponseMessage></m:ResponseMessages></m:SyncFolderHierarchyResponse>`,
				)
			}
		}
		if action == "GetFolder" && strings.Contains(body, `Id="archive"`) {
			// Exchange 2010 returns ErrorSchemaValidation on isolated "archive" probe; Batch 1 must survive.
			return http.StatusOK, srv.envelope(
				`<m:GetFolderResponse><m:ResponseMessages>` +
					`<m:GetFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorSchemaValidation</m:ResponseCode></m:GetFolderResponseMessage>` +
					`</m:ResponseMessages></m:GetFolderResponse>`,
			)
		}
		return base(action, reqVersion, body)
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)

	folders, err := prov.ListFolders(t.Context(), accountID)
	if err != nil {
		t.Fatalf("ListFolders err = %v", err)
	}
	names := map[string]bool{}
	for _, f := range folders {
		names[f.DisplayName()] = true
	}
	if !names["Inbox"] || !names["Projects"] || names["Hidden"] || names["Calendar"] {
		t.Fatalf("unexpected visible mail folders: %+v", names)
	}

	// FolderKinds: Batch 1 resolves 5 core folders; Batch 2 confirms Archive absent without breaking Batch 1.
	kinds, err := prov.FolderKinds(t.Context(), accountID)
	if err != nil {
		t.Fatalf("FolderKinds err = %v", err)
	}
	if kinds.HasUnresolved() {
		t.Fatalf("expected all kinds resolved, got %v", kinds)
	}
	if !kinds.Status(domainmail.FolderKindArchive).IsAbsent() {
		t.Fatalf("expected Archive absent on 2010, got %v", kinds.Status(domainmail.FolderKindArchive))
	}
	if id, ok := kinds.Status(domainmail.FolderKindInbox).Assigned(); !ok || id.Value() != "inbox-id" {
		t.Fatalf("Inbox = %q, %v", id.Value(), ok)
	}

	// FreshFolderHierarchy triggers ErrorInvalidSyncStateData -> reset -> succeeds cleanly.
	snap, err := prov.FreshFolderHierarchy(t.Context(), accountID)
	if err != nil {
		t.Fatalf("FreshFolderHierarchy after reset err = %v", err)
	}
	if len(snap.Entries()) != 1 || snap.Entries()[0].Reference().FolderID().Value() != "inbox-id" {
		t.Fatalf("unexpected reset snapshot: %+v", snap.Entries())
	}
}

func TestFolders_CreateRenameStaleRetryAndMove(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var sawStaleRetry, sawMoveNoDestCK bool
	updateAttempts := 0
	var srv *syntheticEWS
	base := defaultBootstrapHandler(&srv)

	srv = newSyntheticEWS(t, profile2013SP1, true, func(action, reqVersion, body string) (int, string) {
		switch action {
		case "CreateFolder":
			return http.StatusOK, srv.envelope(
				`<m:CreateFolderResponse><m:ResponseMessages>` +
					`<m:CreateFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:Folders><t:Folder><t:FolderId Id="new-f" ChangeKey="ck-new"/><t:DisplayName>Receipts</t:DisplayName></t:Folder></m:Folders>` +
					`</m:CreateFolderResponseMessage></m:ResponseMessages></m:CreateFolderResponse>`,
			)
		case "UpdateFolder":
			mu.Lock()
			updateAttempts++
			attempt := updateAttempts
			mu.Unlock()
			if attempt == 1 {
				if !strings.Contains(body, `ChangeKey="ck-new"`) {
					t.Errorf("expected initial ChangeKey ck-new in UpdateFolder: %s", body)
				}
				return http.StatusOK, srv.envelope(
					`<m:UpdateFolderResponse><m:ResponseMessages>` +
						`<m:UpdateFolderResponseMessage ResponseClass="Error"><m:ResponseCode>ErrorInvalidChangeKey</m:ResponseCode></m:UpdateFolderResponseMessage>` +
						`</m:ResponseMessages></m:UpdateFolderResponse>`,
				)
			}
			if !strings.Contains(body, `ChangeKey="ck-refreshed"`) {
				t.Errorf("expected refreshed ChangeKey in retry: %s", body)
			}
			mu.Lock()
			sawStaleRetry = true
			mu.Unlock()
			return http.StatusOK, srv.envelope(
				`<m:UpdateFolderResponse><m:ResponseMessages>` +
					`<m:UpdateFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:Folders><t:Folder><t:FolderId Id="new-f" ChangeKey="ck-final"/><t:DisplayName>Tax</t:DisplayName></t:Folder></m:Folders>` +
					`</m:UpdateFolderResponseMessage></m:ResponseMessages></m:UpdateFolderResponse>`,
			)
		case "GetFolder":
			if strings.Contains(body, `Id="new-f"`) {
				return http.StatusOK, srv.envelope(
					`<m:GetFolderResponse><m:ResponseMessages>` +
						`<m:GetFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
						`<m:Folders><t:Folder><t:FolderId Id="new-f" ChangeKey="ck-refreshed"/><t:ParentFolderId Id="root-id"/><t:DisplayName>Receipts</t:DisplayName></t:Folder></m:Folders>` +
						`</m:GetFolderResponseMessage></m:ResponseMessages></m:GetFolderResponse>`,
				)
			}
			return base(action, reqVersion, body)
		case "MoveFolder":
			// ToFolderId must NOT carry ChangeKey.
			if strings.Contains(body, `ck-in`) {
				t.Errorf("MoveFolder must omit destination ChangeKey: %s", body)
			}
			mu.Lock()
			sawMoveNoDestCK = true
			mu.Unlock()
			return http.StatusOK, srv.envelope(
				`<m:MoveFolderResponse><m:ResponseMessages>` +
					`<m:MoveFolderResponseMessage ResponseClass="Success"><m:ResponseCode>NoError</m:ResponseCode>` +
					`<m:Folders><t:Folder><t:FolderId Id="new-f" ChangeKey="ck-moved"/><t:ParentFolderId Id="inbox-id"/></t:Folder></m:Folders>` +
					`</m:MoveFolderResponseMessage></m:ResponseMessages></m:MoveFolderResponse>`,
			)
		default:
			return base(action, reqVersion, body)
		}
	})

	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthNTLM)
	name1, _ := domainmail.NewFolderDisplayName("Receipts")
	created, err := prov.CreateFolder(t.Context(), accountID, appmail.FolderCreateRequest{
		DisplayName: name1,
	})
	if err != nil || created.FolderID().Value() != "new-f" {
		t.Fatalf("CreateFolder = %v, %v", created, err)
	}

	rootFID, _ := domainshared.NewFolderID("root-id")
	rootRef := domainmail.NewFolderReference(accountID, rootFID)
	name2, _ := domainmail.NewFolderDisplayName("Tax")
	renamed, err := prov.RenameFolder(t.Context(), accountID, appmail.FolderRenameRequest{
		Folder:      created,
		DisplayName: name2,
	}, rootRef)
	if err != nil || renamed.FolderID().Value() != "new-f" {
		t.Fatalf("RenameFolder = %v, %v", renamed, err)
	}

	inboxFID, _ := domainshared.NewFolderID("inbox-id")
	inboxRef := domainmail.NewFolderReference(accountID, inboxFID)
	moved, err := prov.MoveFolder(t.Context(), accountID, appmail.FolderMoveRequest{
		Folder:      renamed,
		Destination: inboxRef,
	})
	if err != nil || moved.FolderID().Value() != "new-f" {
		t.Fatalf("MoveFolder = %v, %v", moved, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !sawStaleRetry || !sawMoveNoDestCK {
		t.Fatalf("sawStaleRetry=%v sawMoveNoDestCK=%v", sawStaleRetry, sawMoveNoDestCK)
	}
}

func TestFolders_NoFolderDeltaSoEverySyncListsTheFolders(t *testing.T) {
	t.Parallel()
	var srv *syntheticEWS
	srv = newSyntheticEWS(t, profile2013SP1, false, defaultBootstrapHandler(&srv))
	prov, _, _, accountID := connectSyntheticProvider(t, srv, appaccount.EwsAuthBasic)

	if _, err := prov.FolderDelta(t.Context(), accountID, domainshared.None[domainmail.FolderDeltaCursor]()); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("FolderDelta err = %v, want ErrUnsupportedOperation", err)
	}
	folder := domainmail.NewFolderReference(accountID, applicationtestFolderID(t, "inbox-id"))
	if _, err := prov.FolderUnreadCount(t.Context(), folder); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("FolderUnreadCount err = %v, want ErrUnsupportedOperation", err)
	}
}

func applicationtestFolderID(t *testing.T, value string) domainshared.FolderID {
	t.Helper()
	id, err := domainshared.NewFolderID(value)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
