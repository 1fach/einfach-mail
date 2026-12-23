package mail

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// openedHarness seeds two unread Inbox messages, shows the shell and opens
// the first.
func openedHarness(t *testing.T, caps domainaccount.Capabilities) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, caps)
	none := domainshared.None[domainmail.FollowUpFlagStatus]()
	for i, name := range []string{"First note", "Second note"} {
		id := []string{"m1", "m2"}[i]
		msg := makeTestMessage(h.inboxRef, id, "Alice", "alice@example.test", name, "Preview", h.now.Add(-time.Duration(i+1)*time.Hour), domainmail.ReadStateUnread, none)
		h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for "+id)))
	}
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. First note"); err != nil {
		t.Fatalf("open the first message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for m1") }, "the first message to open")
	return h, tt
}

// capsuleButton finds a reader strip control by name, whatever its role: the
// More control is a menu button. The rightmost wins, as the sidebar can share a
// name (Archive).
func capsuleButton(tt *ui.Tester, label string) (ui.AccessInfo, bool) {
	var found ui.AccessInfo
	ok := false
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleText || info.Role == ui.RoleGroup || info.Name != label || info.Offscreen || info.Bounds.W == 0 {
			continue
		}
		if !ok || info.Bounds.X > found.Bounds.X {
			found, ok = info, true
		}
	}
	return found, ok
}

const (
	rowFirst  = "Alice <alice@example.test>. First note"
	rowSecond = "Alice <alice@example.test>. Second note"
)

func TestReaderStripGroupsTheCommandsInOrderedGlassCapsules(t *testing.T) {
	_, tt := openedHarness(t, allMailCapabilities())

	groups := []struct {
		landmark string
		labels   []string
	}{
		{"Reply actions", []string{"Reply", "Reply all", "Forward"}},
		{"Triage actions", []string{"Archive", "Flag", "Mark as read"}},
		{"Dispose actions", []string{"Mark as junk", "Delete", "Move to…"}},
		{"More actions", []string{"More"}},
	}
	var lastX float32 = -1
	for _, g := range groups {
		if !tt.HasText(g.landmark) {
			t.Errorf("no capsule is named %q; texts=%q", g.landmark, tt.Texts())
		}
		for _, label := range g.labels {
			info, ok := capsuleButton(tt, label)
			if !ok {
				t.Errorf("%q is not in its capsule", label)
				continue
			}
			if info.Bounds.X <= lastX {
				t.Errorf("%q sits at x=%v, left of the command before it (x=%v)", label, info.Bounds.X, lastX)
			}
			lastX = info.Bounds.X
		}
	}
	// Secondary commands live in More, never as capsule buttons.
	for _, label := range []string{"Copy to…", markAllReadLabel} {
		if _, ok := capsuleButton(tt, label); ok {
			t.Errorf("%q is a capsule button; it belongs to the More menu", label)
		}
	}
}

func TestMessageRowRightClickOpensThatMessageThenOffersTheCommandMenuInOrder(t *testing.T) {
	h, tt := openedHarness(t, allMailCapabilities())

	if err := tt.RightClick(rowSecond); err != nil {
		t.Fatalf("right-click the second row: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.opened.Message().ID().Value() == "message-m2"
	}, "the right-clicked message to open")
	if !tt.HasText("Body for m2") {
		t.Fatalf("the reader still shows the other message; texts=%q", tt.Texts())
	}
	// The menu was opened by the click; the commands appear once the message is
	// open.
	menu := shownMenu(tt)
	want := []string{
		"Reply", "Reply all", "Forward", "-",
		"Mark as read", "Flag", "-",
		"Archive", "Move to…", "Copy to…", "Mark as junk", "-",
		"Delete",
	}
	if !slices.Equal(menu, want) {
		t.Fatalf("row menu = %q, want %q", menu, want)
	}
	closeMenu(tt)
}

func TestMessageRowMenuHasNoWritesOnAReadOnlyAccount(t *testing.T) {
	h := newMailTestHarness(t, domainaccount.ReadOnlyMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "m1", "Alice", "alice@example.test", "First note", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Body for m1")))
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click(rowFirst); err != nil {
		t.Fatalf("open: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Body for m1") }, "open")
	_ = tt.RightClick(rowFirst)
	for _, label := range shownMenu(tt) {
		switch label {
		case "Reply", "Reply all", "Forward", "Delete", "Archive", "Flag", "Mark as unread", "Move to…", "Copy to…":
			t.Errorf("a read-only account's row menu offers %q", label)
		}
	}
	closeMenu(tt)
	if tt.HasText("Reply actions") {
		t.Error("a read-only account shows the reply capsule")
	}
}

func TestFolderRowRightClickSelectsTheFolderAndOpensItsMenu(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	tt := newTester(t, h.renderShell, 1600, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)

	if err := tt.RightClick("Alpha"); err != nil {
		t.Fatalf("right-click the folder: %v", err)
	}
	want := []string{"Rename…", "Move…", markAllReadLabel, "-", emptyFolderMenuLabel, folderDeleteMenuLabel}
	if got := shownMenu(tt); !slices.Equal(got, want) {
		t.Fatalf("folder menu = %q, want %q", got, want)
	}
	closeMenu(tt)
	if h.view.selectedFolder == nil || *h.view.selectedFolder != h.nestedRef {
		t.Fatalf("right-click did not select the folder: %v", h.view.selectedFolder)
	}
}
