package mail

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/theme"
)

const testToggleLabel = "Toggle test sidebar"

// withSidebarToggle makes the view build a sidebar toggle in its list header,
// as the workspace's Mail pane does.
func withSidebarToggle(h *mailTestHarness) {
	h.view.opts.BuildSidebarToggle = func() {
		ui.Button("").Key("test-sidebar-toggle").Label(testToggleLabel)
	}
}

func TestListHeaderIsOneStripOfToggleSearchAndSync(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	withSidebarToggle(h)
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	toggle, okT := accessNamed(tt, testToggleLabel)
	search, okS := accessNamed(tt, searchLandmark)
	sync, okY := tt.AccessByRole(ui.RoleButton, syncLabel)
	if !okT || !okS || !okY {
		t.Fatalf("header controls missing: toggle=%v search=%v sync=%v; texts=%q", okT, okS, okY, tt.Texts())
	}
	if !(toggle.Bounds.X < search.Bounds.X && search.Bounds.X < sync.Bounds.X) {
		t.Errorf("header order is toggle %v, search %v, sync %v; want left to right", toggle.Bounds.X, search.Bounds.X, sync.Bounds.X)
	}
	for name, info := range map[string]ui.AccessInfo{"toggle": toggle, "search": search, "sync": sync} {
		mid := info.Bounds.Y + info.Bounds.H/2
		if mid < 0 || mid > theme.PaneHeaderHeight {
			t.Errorf("%s is centered at y=%v, outside the %v px header strip", name, mid, theme.PaneHeaderHeight)
		}
	}
	if !h.view.OwnsSidebarToggle() {
		t.Error("a pane that builds the toggle must say it owns it")
	}
}

func TestWithoutAToggleCallbackThePaneDoesNotOwnTheSidebarToggle(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	if h.view.OwnsSidebarToggle() {
		t.Error("a pane with no toggle builder claims the toggle")
	}
}

func TestListHeaderNamesNeitherTheFolderNorTheSyncAge(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Inbox"); err != nil {
		t.Fatalf("select the Inbox: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.selectedFolder != nil && *h.view.selectedFolder == h.inboxRef }, "the Inbox")
	named := 0
	for _, text := range tt.Texts() {
		if text == "Inbox" {
			named++
		}
		if strings.HasPrefix(text, "Synced") || strings.Contains(text, " ago") {
			t.Errorf("the list header repeats the sync age: %q", text)
		}
	}
	if named != 1 {
		t.Errorf("the folder name shows %d times, want once, in the sidebar; texts=%q", named, tt.Texts())
	}
}

func TestReadOnlyTagShowsOnlyForAReadOnlyAccount(t *testing.T) {
	for _, tc := range []struct {
		name string
		caps domainaccount.Capabilities
		want bool
	}{
		{"read-only", domainaccount.ReadOnlyMailCapabilities(), true},
		{"writable", allMailCapabilities(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			tt := newTester(t, h.renderShell, 1600, 900)
			t.Cleanup(h.view.Close)
			h.waitSynced(t, tt)
			if got := tt.HasText(readOnlyTag); got != tc.want {
				t.Errorf("Read-only tag shown = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSyncButtonIsIconOnlyAndSaysSyncingInItsTooltipWhileItRuns(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	info, ok := tt.AccessByRole(ui.RoleButton, syncLabel)
	if !ok {
		t.Fatalf("no Sync button; texts=%q", tt.Texts())
	}
	if info.Disabled {
		t.Error("Sync is disabled while idle")
	}
	if info.Bounds.W > 60 {
		t.Errorf("the Sync button is %v px wide, want an icon-only button", info.Bounds.W)
	}

	state := syncSyncing
	h.view.commit(func() { h.view.syncStatus = state })
	tt.Frame()
	info, _ = tt.AccessByRole(ui.RoleButton, syncLabel)
	if !info.Disabled {
		t.Error("Sync stays clickable while it runs")
	}
	tt.MoveTo(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	tt.Advance(2 * time.Second)
	if !tt.HasText(syncingTooltip) {
		t.Errorf("the tooltip does not say %q while syncing; texts=%q", syncingTooltip, tt.Texts())
	}
}

func TestInboxUnreadIsPublishedToTheWorkspaceOnlyWhenItChanges(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	var published []bool
	h.view.opts.SetUnread = func(has bool) { published = append(published, has) }
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if len(published) == 0 || !published[len(published)-1] {
		t.Fatalf("an Inbox with unread mail published %v, want true", published)
	}
	count := len(published)
	tt.Frame()
	h.view.publishUnread()
	if len(published) != count {
		t.Errorf("an unchanged Inbox published again: %v", published)
	}

	read := make([]domainmail.Folder, 0, len(h.view.folders))
	for _, f := range h.view.folders {
		if kind, ok := f.Kind().Get(); ok && kind == domainmail.FolderKindInbox {
			f = f.WithUnreadCount(domainshared.Some(domainmail.UnreadCount(0)))
		}
		read = append(read, f)
	}
	h.view.commit(func() { h.view.folders = read })
	h.view.publishUnread()
	if got := published[len(published)-1]; got || len(published) != count+1 {
		t.Errorf("an Inbox with nothing unread published %v, want one more call with false", published)
	}
}

func TestOnlyTheInboxSetsTheWorkspaceUnreadDot(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	var published []bool
	h.view.opts.SetUnread = func(has bool) { published = append(published, has) }
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	// Drafts and Junk Email hold unread mail; only the Inbox counts.
	folders := make([]domainmail.Folder, 0, len(h.view.folders))
	for _, f := range h.view.folders {
		if kind, ok := f.Kind().Get(); ok && kind == domainmail.FolderKindInbox {
			f = f.WithUnreadCount(domainshared.Some(domainmail.UnreadCount(0)))
		}
		folders = append(folders, f)
	}
	h.view.commit(func() { h.view.folders = folders })
	h.view.publishUnread()
	if got := published[len(published)-1]; got {
		t.Errorf("unread mail outside the Inbox lit the unread dot")
	}
}

func TestFolderTitleNamesTheSelectedFolderForTheWorkspaceTitleBar(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	if got := h.view.FolderTitle(); got != "" {
		t.Errorf("FolderTitle before a folder is chosen = %q, want empty", got)
	}
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if got := h.view.FolderTitle(); got != "Inbox" {
		t.Errorf("FolderTitle = %q, want Inbox", got)
	}
	if err := tt.Click("Projects"); err != nil {
		t.Fatalf("select Projects: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.FolderTitle() == "Projects" }, "the title to follow the selection")
}
