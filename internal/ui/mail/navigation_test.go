package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/icons"
)

func newConnectedTestAccount(profile domainaccount.Profile) appaccount.ConnectedAccount {
	return appaccount.ConnectedAccount{
		Profile:      profile,
		ProviderKind: appaccount.ProviderMicrosoftGraph,
	}
}

func TestFolderOrderingAndReadOnlyPermissionGating(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	// Verify system folder vertical order: Inbox, Drafts, Sent Items, Archive, Junk Email, Deleted Items, Projects, Alpha.
	wantOrder := []string{"Inbox", "Drafts", "Sent Items", "Archive", "Junk Email", "Deleted Items", "Projects", "Alpha"}
	var prevY float32 = -1
	for _, name := range wantOrder {
		info, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			var found bool
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton && len(a.Name) >= len(name) && a.Name[:len(name)] == name {
					info = a
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("missing folder button %q in %v", name, tt.Texts())
			}
		}
		if info.Bounds.Y <= prevY {
			t.Fatalf("folder %q at Y=%v is not below previous Y=%v", name, info.Bounds.Y, prevY)
		}
		prevY = info.Bounds.Y
	}

	// Read-only account with permission review capability shows Read-only tag, hides write actions,
	// and offers Review mail permissions... calling RequestPermission(PermissionMailReadWrite).
	roCaps := domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.CalendarCapabilities{}).
		WithWritePermissionReview()
	ro := newMailTestHarness(t, roCaps)
	roTT := newTester(t, ro.renderShell, 1280, 800)
	defer ro.view.Close()
	ro.waitSynced(t, roTT)

	if !roTT.HasText("Read-only") {
		t.Fatalf("expected Read-only tag in header, texts=%q", roTT.Texts())
	}
	if _, ok := roTT.AccessByRole(ui.RoleButton, "New mail"); ok {
		t.Fatal("New mail must be hidden on read-only account")
	}
	if _, ok := roTT.AccessByRole(ui.RoleButton, "New folder…"); ok {
		t.Fatal("New folder must be hidden on read-only account")
	}
	if _, ok := roTT.AccessByRole(ui.RoleButton, "Mark all as read"); ok {
		t.Fatal("Mark all as read must be hidden on read-only account")
	}
	if err := roTT.Click("Review mail permissions…"); err != nil {
		t.Fatalf("click review mail permissions: %v", err)
	}
	reqs := ro.permissionRequests()
	if len(reqs) != 1 || reqs[0] != appaccount.PermissionMailReadWrite {
		t.Fatalf("permission requests = %v, want [PermissionMailReadWrite]", reqs)
	}
}

func TestFolderCreateRenameMoveAndMarkAllRead(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	createdRef := applicationtest.FolderRef(h.accountID, "work")
	workFolder := makeTestFolder(createdRef, nil, "Work", domainshared.None[domainmail.FolderKind](), 0)

	step := 0
	h.provider.FolderWriteFn = func(_ domainshared.AccountID) (domainmail.FolderReference, error) {
		step++
		switch step {
		case 1:
			h.provider.Folders = append(h.provider.Folders, workFolder)
			return createdRef, nil
		case 2:
			for i, f := range h.provider.Folders {
				if f.Reference() == h.nestedRef {
					h.provider.Folders[i] = makeTestFolder(h.nestedRef, &h.customRef, "Beta", domainshared.None[domainmail.FolderKind](), 0)
				}
			}
			return h.nestedRef, nil
		default:
			for i, f := range h.provider.Folders {
				if f.Reference() == h.nestedRef {
					h.provider.Folders[i] = makeTestFolder(h.nestedRef, &h.inboxRef, "Beta", domainshared.None[domainmail.FolderKind](), 0)
				}
			}
			return h.nestedRef, nil
		}
	}
	h.provider.MarkFolderFn = func() (appmail.MarkFolderReadReport, error) {
		return appmail.FolderLevelReport(appmail.MarkFolderReadConfirmed), nil
	}

	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	// 1. Create folder validation + submission.
	if err := tt.Click("New folder…"); err != nil {
		t.Fatalf("click New folder: %v", err)
	}
	if err := tt.Click("Create"); err != nil {
		t.Fatalf("submit empty folder name: %v", err)
	}
	if !tt.HasText("Enter a folder name.") {
		t.Fatalf("expected empty folder name validation; texts=%q", tt.Texts())
	}
	if err := tt.Click("Folder name"); err != nil {
		t.Fatalf("focus Folder name: %v", err)
	}
	tt.Type("Work")
	if err := tt.Click("Create"); err != nil {
		t.Fatalf("submit folder create: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return !h.view.folderCreate.open && tt.HasText("Folder created.") && tt.HasText("Work")
	}, "folder created")

	// 2. Rename folder Alpha -> Beta.
	if err := tt.Click("Options for Alpha"); err != nil {
		t.Fatalf("open options for Alpha: %v", err)
	}
	if err := chooseMenuItem(tt, "Rename…"); err != nil {
		t.Fatalf("choose Rename: %v", err)
	}
	if !tt.HasText("Rename folder") {
		t.Fatalf("expected Rename folder dialog; texts=%q", tt.Texts())
	}
	h.view.commit(func() { h.view.folderRename.name = "Beta" })
	tt.Frame()
	if err := tt.Click("Rename"); err != nil {
		t.Fatalf("submit rename: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return !h.view.folderRename.open && tt.HasText("Folder renamed.") && tt.HasText("Beta")
	}, "folder renamed")

	// 3. Move folder Beta under Inbox.
	if err := tt.Click("Options for Beta"); err != nil {
		t.Fatalf("open options for Beta: %v", err)
	}
	if err := chooseMenuItem(tt, "Move…"); err != nil {
		t.Fatalf("choose Move: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.folderMove.status == folderMutReady && tt.HasText("Move folder")
	}, "folder move candidates loaded")
	if err := tt.Click("Move"); err != nil {
		t.Fatalf("submit folder move: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return !h.view.folderMove.open && tt.HasText("Folder moved.")
	}, "folder moved")

	// 4. Mark all as read confirmation & execution.
	chooseFolderMenuItem(t, tt, "Inbox", markAllReadLabel)
	if !tt.HasText("All currently unread messages in this folder will be marked as read.") {
		t.Fatalf("expected Mark all as read confirmation dialog; texts=%q", tt.Texts())
	}
	// Click the dialog's confirm button.
	if err := tt.Click("Mark all as read"); err != nil {
		t.Fatalf("confirm Mark all as read: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("The server confirmed the request for Inbox.")
	}, "mark folder read confirmation feedback")
	if !h.view.folderWriteSyncReq {
		t.Fatal("expected FolderWriteSyncRequired after confirmed folder-level mark-read until sync")
	}

	// Sync reconciles folderWriteSyncReq.
	if err := tt.Click("Sync"); err != nil {
		t.Fatalf("click Sync: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.syncStatus == syncUpToDate && !h.view.folderWriteSyncReq
	}, "sync reconciles folderWriteSyncReq")
}

func TestFolderCreateAccessDeniedOffersPermissionReview(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.provider.FolderWriteFn = func(_ domainshared.AccountID) (domainmail.FolderReference, error) {
		return domainmail.FolderReference{}, appshared.ErrAccessDenied
	}
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("New folder…"); err != nil {
		t.Fatalf("click New folder: %v", err)
	}
	tt.Type("Blocked")
	if err := tt.Click("Create"); err != nil {
		t.Fatalf("submit folder create: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Review permissions…")
	}, "permission review prompt on folder access denied")

	if err := tt.Click("Review permissions…"); err != nil {
		t.Fatalf("click Review permissions: %v", err)
	}
	reqs := h.permissionRequests()
	if len(reqs) != 1 || reqs[0] != appaccount.PermissionMailReadWrite {
		t.Fatalf("permission requests = %v, want [PermissionMailReadWrite]", reqs)
	}
}

func TestIconForFolderPicksTheIconOfTheFolderKind(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind domainshared.Option[domainmail.FolderKind]
		want *ui.SVG
	}{
		{"inbox", domainshared.Some(domainmail.FolderKindInbox), icons.Inbox},
		{"drafts", domainshared.Some(domainmail.FolderKindDrafts), icons.Drafts},
		{"sent", domainshared.Some(domainmail.FolderKindSentItems), icons.Send},
		{"archive", domainshared.Some(domainmail.FolderKindArchive), icons.Archive},
		{"junk", domainshared.Some(domainmail.FolderKindJunkEmail), icons.ShieldWarning},
		{"deleted", domainshared.Some(domainmail.FolderKindDeletedItems), icons.Trash},
		{"ordinary", domainshared.None[domainmail.FolderKind](), icons.Folder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := iconForFolder(tc.kind); got != tc.want {
				t.Error("folder shows the wrong icon")
			}
		})
	}
}

func TestRightClickingAFolderWithNoActionsDoesNothing(t *testing.T) {
	h := newMailTestHarness(t, domainaccount.NewCapabilities(domainaccount.MailCapabilities{}, domainaccount.CalendarCapabilities{}))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.RightClick("Drafts"); err != nil {
		t.Fatalf("right-click Drafts: %v", err)
	}
	tt.Frame()

	if menu := shownMenu(tt); len(menu) != 0 {
		t.Errorf("menu = %q, want none", menu)
	}
	if h.view.selectedFolder == nil || *h.view.selectedFolder != h.inboxRef {
		t.Errorf("selected folder = %v, want the Inbox still", h.view.selectedFolder)
	}
}
