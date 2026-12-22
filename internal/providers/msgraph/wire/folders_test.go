package wire_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func TestAPI_ListFoldersAndRejectSpoofedNextLink(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")

	t.Run("paginates roots and children, skips hidden, tolerates malformed unread count", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/v1.0/me/mailFolders" && r.URL.Query().Get("page") == "":
				_, _ = w.Write([]byte(`{"value":[{"id":"inbox-id","displayName":"Inbox","isHidden":false,"unreadItemCount":3},{"id":"hidden-id","displayName":"Hidden","isHidden":true,"unreadItemCount":1}],"@odata.nextLink":"https://` + r.Host + `/v1.0/me/mailFolders?page=2"}`))
			case r.URL.Path == "/v1.0/me/mailFolders" && r.URL.Query().Get("page") == "2":
				_, _ = w.Write([]byte(`{"value":[{"id":"work-id","displayName":"Work","isHidden":false,"unreadItemCount":"not-a-number"}]}`))
			case r.URL.Path == "/v1.0/me/mailFolders/inbox-id/childFolders":
				_, _ = w.Write([]byte(`{"value":[{"id":"sub-id","displayName":"Sub","isHidden":false,"unreadItemCount":0}]}`))
			default:
				_, _ = w.Write([]byte(`{"value":[]}`))
			}
		}))

		folders, err := api.ListFolders(context.Background(), accID, syntheticToken(t))
		if err != nil {
			t.Fatalf("ListFolders: %v", err)
		}
		if len(folders) != 3 {
			t.Fatalf("got %d folders, want 3 (hidden excluded)", len(folders))
		}
		if cnt, ok := folders[0].UnreadCount().Get(); !ok || cnt != 3 {
			t.Fatalf("Inbox unread count = (%v, %v), want (3, true)", cnt, ok)
		}
		if folders[1].UnreadCount().IsSome() {
			t.Fatalf("malformed unreadItemCount should decode as unknown (None)")
		}
		parent, hasParent := folders[2].Parent().Get()
		if !hasParent || parent.FolderID().Value() != "inbox-id" {
			t.Fatalf("child folder missing parent inbox-id")
		}
	})

	t.Run("rejects spoofed-authority @odata.nextLink", func(t *testing.T) {
		t.Parallel()

		_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"value":[{"id":"f1","displayName":"Inbox","isHidden":false}],"@odata.nextLink":"https://evil.example/v1.0/me/mailFolders?page=2"}`))
		}))

		if _, err := api.ListFolders(context.Background(), accID, syntheticToken(t)); !errors.Is(err, transport.ErrUnsafeLink) {
			t.Fatalf("spoofed nextLink err = %v, want ErrUnsafeLink", err)
		}
	})
}

func TestAPI_FreshFolderHierarchyAndWellKnownKinds(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")

	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/me/mailFolders":
			_, _ = w.Write([]byte(`{"value":[
				{"id":"f-inbox","parentFolderId":"msg-root","isHidden":false,"@odata.type":"#microsoft.graph.mailFolder"},
				{"id":"f-search","parentFolderId":"msg-root","isHidden":true,"@odata.type":"#microsoft.graph.mailSearchFolder"}
			]}`))
		case "/v1.0/me/mailFolders/f-inbox/childFolders":
			_, _ = w.Write([]byte(`{"value":[
				{"id":"f-child","parentFolderId":"f-inbox","isHidden":false,"@odata.type":"#microsoft.graph.customFolder"}
			]}`))
		case "/v1.0/me/mailFolders/inbox":
			_, _ = w.Write([]byte(`{"id":"f-inbox"}`))
		case "/v1.0/me/mailFolders/archive":
			// Same folder as Inbox; Inbox precedence must win so Archive becomes absent.
			_, _ = w.Write([]byte(`{"id":"f-inbox"}`))
		case "/v1.0/me/mailFolders/drafts":
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write([]byte(`{"value":[]}`))
		}
	}))

	snap, err := api.FreshFolderHierarchy(context.Background(), accID, syntheticToken(t))
	if err != nil {
		t.Fatalf("FreshFolderHierarchy: %v", err)
	}
	if snap.MailboxRoot.FolderID().Value() != "msg-root" || len(snap.Entries) != 3 {
		t.Fatalf("unexpected snapshot: root=%q entries=%d", snap.MailboxRoot.FolderID().Value(), len(snap.Entries))
	}
	if snap.Entries[0].Kind != wire.FolderHierarchyOrdinary ||
		snap.Entries[1].Kind != wire.FolderHierarchySearch ||
		snap.Entries[2].Kind != wire.FolderHierarchyUnsupported {
		t.Fatalf("unexpected entry kinds: %+v", snap.Entries)
	}

	kinds, err := api.ResolveFolderKinds(context.Background(), syntheticToken(t))
	if err != nil {
		t.Fatalf("ResolveFolderKinds: %v", err)
	}
	inboxID, ok := kinds.Status(mail.FolderKindInbox).Assigned()
	if !ok || inboxID.Value() != "f-inbox" {
		t.Fatalf("expected inbox assigned to f-inbox")
	}
	if !kinds.Status(mail.FolderKindArchive).IsAbsent() {
		t.Fatalf("duplicate archive alias should become absent under Inbox precedence")
	}
	if !kinds.Status(mail.FolderKindDrafts).IsAbsent() {
		t.Fatalf("404 drafts alias should be confirmed absent")
	}
}

func TestAPI_FolderCreateRenameMove(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	parentID, _ := shared.NewFolderID("parent-1")
	destID, _ := shared.NewFolderID("dest-1")
	name, _ := mail.NewFolderDisplayName("Projects")

	_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["displayName"] != "Projects" {
				t.Errorf("unexpected create body: %v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"created-1","displayName":"Projects","parentFolderId":"root"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/mailFolders/created-1":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders/created-1/move":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"created-1","parentFolderId":"dest-1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	tok := syntheticToken(t)
	created, err := api.CreateFolder(context.Background(), accID, wire.FolderCreateRequest{
		Parent:      shared.None[mail.FolderReference](),
		DisplayName: name,
	}, tok)
	if err != nil || created.Err != nil || created.Folder.FolderID().Value() != "created-1" {
		t.Fatalf("CreateFolder = (%+v, %v)", created, err)
	}

	// Rename receiving 401 returns FolderWriteOutcomeUnknown + InvalidateAccessToken=true.
	renamed, err := api.RenameFolder(
		context.Background(),
		accID,
		wire.FolderRenameRequest{
			Folder:         created.Folder,
			DisplayName:    name,
			ExpectedParent: mail.NewFolderReference(accID, parentID),
		},
		tok,
	)
	if err != nil || !errors.Is(renamed.Err, transport.ErrFolderWriteOutcomeUnknown) || !renamed.InvalidateAccessToken {
		t.Fatalf("RenameFolder 401 = (%+v, %v), want unknown + invalidate", renamed, err)
	}

	moved, err := api.MoveFolder(context.Background(), accID, wire.FolderMoveRequest{
		Folder:      created.Folder,
		Destination: mail.NewFolderReference(accID, destID),
	}, tok)
	if err != nil || moved.Err != nil || moved.Folder.FolderID().Value() != "created-1" {
		t.Fatalf("MoveFolder = (%+v, %v)", moved, err)
	}
}

func TestAPI_MoveFolderConfirmsDestinationAndMapsAuthFailures(t *testing.T) {
	t.Parallel()

	accID, _ := shared.NewAccountID("acc-1")
	folderID, _ := shared.NewFolderID("folder-1")
	destID, _ := shared.NewFolderID("dest-1")
	folder := mail.NewFolderReference(accID, folderID)
	destination := mail.NewFolderReference(accID, destID)

	tests := []struct {
		name           string
		status         int
		body           string
		wantFolder     bool
		wantErr        error
		wantInvalidate bool
	}{
		{"200 OK confirms", http.StatusOK, `{"id":"folder-1","parentFolderId":"dest-1"}`, true, nil, false},
		{"201 Created confirms", http.StatusCreated, `{"id":"folder-1","parentFolderId":"dest-1"}`, true, nil, false},
		{"missing parentFolderId", http.StatusCreated, `{"id":"folder-1"}`, false, transport.ErrFolderWriteOutcomeUnknown, false},
		{"missing id", http.StatusCreated, `{"parentFolderId":"dest-1"}`, false, transport.ErrFolderWriteOutcomeUnknown, false},
		{"mismatched parentFolderId", http.StatusCreated, `{"id":"folder-1","parentFolderId":"elsewhere"}`, false, transport.ErrFolderWriteOutcomeUnknown, false},
		{"empty id", http.StatusCreated, `{"id":"","parentFolderId":"dest-1"}`, false, transport.ErrFolderWriteOutcomeUnknown, false},
		{"malformed JSON", http.StatusCreated, `{`, false, transport.ErrFolderWriteOutcomeUnknown, false},
		{"401 invalidates the token", http.StatusUnauthorized, ``, false, transport.ErrFolderWriteOutcomeUnknown, true},
		{"403 invalidates the token", http.StatusForbidden, ``, false, transport.ErrFolderWriteOutcomeUnknown, true},
		{"204 is unknown", http.StatusNoContent, ``, false, transport.ErrFolderWriteOutcomeUnknown, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, api := newWireTLSFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1.0/me/mailFolders/folder-1/move" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body["destinationId"] != "dest-1" {
					t.Errorf("destinationId = %q, want dest-1", body["destinationId"])
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))

			moved, err := api.MoveFolder(context.Background(), accID, wire.FolderMoveRequest{
				Folder:      folder,
				Destination: destination,
			}, syntheticToken(t))
			if err != nil {
				t.Fatalf("MoveFolder err = %v, want the outcome in the result", err)
			}
			if test.wantErr == nil {
				if moved.Err != nil || moved.Folder.FolderID().Value() != "folder-1" || moved.InvalidateAccessToken {
					t.Fatalf("MoveFolder = %+v, want a confirmed folder-1", moved)
				}
				return
			}
			if !errors.Is(moved.Err, test.wantErr) || moved.InvalidateAccessToken != test.wantInvalidate {
				t.Fatalf("MoveFolder = %+v, want %v invalidate=%v", moved, test.wantErr, test.wantInvalidate)
			}
		})
	}
}
